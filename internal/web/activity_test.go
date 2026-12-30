package web

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"mediahub/internal/grab"
	"mediahub/internal/qbit"
)

func (e *env) csrf(t *testing.T, path string) string {
	t.Helper()
	resp, _ := e.cli.Get(e.srv.URL + path)
	m := csrfRe.FindStringSubmatch(e.body(t, resp))
	if m == nil {
		t.Fatal("jeton CSRF absent de " + path)
	}
	return m[1]
}

func TestActivityPages(t *testing.T) {
	e := setup(t)
	past := time.Now().AddDate(0, 0, -3).Format("2006-01-02")
	future := time.Now().AddDate(0, 0, 30).Format("2006-01-02")
	_, err := e.st.DB.Exec(`
		INSERT INTO media(id,kind,src_id,title,sort_title,path,monitored,raw) VALUES (1,'series',10,'Ma Série','ma serie','/s',1,'{}'),(2,'movie',20,'Mon Film','mon film','/f',1,'{}');
		INSERT INTO episode(media_id,src_id,season,number,title,air_date,monitored) VALUES (1,1,1,1,'Passé','` + past + `',1),(1,2,1,2,'Futur','` + future + `',1);
		INSERT INTO download(id,kind,media_src_id,season,episodes,title,indexer,info_hash,category,state,detail,grabbed_at) VALUES
		 (1,'series',10,1,'[1,2]','Ma.Serie.S01.1080p-GRP','Idx','aa','mh-series','quarantine','épisode non identifié','2026-12-13T10:00:00Z');
		INSERT INTO history(at,kind,media_src_id,event,title,detail) VALUES ('2026-12-13T10:00:00Z','series',10,'grabbed','Ma.Serie.S01.1080p-GRP','indexeur=Idx');
		INSERT INTO blocklist(kind,media_src_id,indexer,title,info_hash,reason,created_at) VALUES ('movie',20,'Idx','Mauvais.Film.2024','bb','torrent illisible','2026-12-13T10:00:00Z');`)
	if err != nil {
		t.Fatal(err)
	}
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	for path, wants := range map[string][]string{
		"/activite":                   {"Ma.Serie.S01.1080p-GRP", "quarantaine", "S01E01–E02", "Ma Série"},
		"/activite?onglet=historique": {"Téléchargement lancé", "13/12/2026 à 11:00"},
		"/activite?onglet=blocklist":  {"Mauvais.Film.2024", "torrent illisible", "Mon Film"},
		"/activite?onglet=manquants":  {"Passé", "Mon Film", "2 élément"},
	} {
		resp, _ := e.cli.Get(e.srv.URL + path)
		b := e.body(t, resp)
		if resp.StatusCode != 200 {
			t.Fatalf("%s: %d", path, resp.StatusCode)
		}
		for _, w := range wants {
			if !strings.Contains(b, w) {
				t.Errorf("%s : manque %q", path, w)
			}
		}
	}
	resp, _ := e.cli.Get(e.srv.URL + "/activite?onglet=manquants")
	if strings.Contains(e.body(t, resp), "Futur") {
		t.Error("un épisode pas encore diffusé n'est pas « manquant »")
	}
	// bloquer la quarantaine : blocklist + état échec + historique
	tok := e.csrf(t, "/activite")
	resp, _ = e.cli.PostForm(e.srv.URL+"/activite/blocklister", url.Values{"csrf": {tok}, "id": {"1"}})
	e.body(t, resp)
	var state string
	var n int
	e.st.DB.QueryRow(`SELECT state FROM download WHERE id=1`).Scan(&state)
	e.st.DB.QueryRow(`SELECT COUNT(*) FROM blocklist WHERE title='Ma.Serie.S01.1080p-GRP'`).Scan(&n)
	if state != "failed" || n != 1 {
		t.Fatalf("blocage: état=%s blocklist=%d", state, n)
	}
	// débloquer
	resp, _ = e.cli.PostForm(e.srv.URL+"/blocklist/supprimer", url.Values{"csrf": {tok}, "id": {"1"}})
	e.body(t, resp)
	e.st.DB.QueryRow(`SELECT COUNT(*) FROM blocklist WHERE id=1`).Scan(&n)
	if n != 0 {
		t.Fatal("entrée non supprimée")
	}
	// retrait groupé : les téléchargements cochés quittent la file
	resp, _ = e.cli.PostForm(e.srv.URL+"/activite/retirer-lot", url.Values{"csrf": {tok}, "id": {"1", "999"}})
	e.body(t, resp)
	e.st.DB.QueryRow(`SELECT state FROM download WHERE id=1`).Scan(&state)
	if state != "removed" {
		t.Fatalf("retrait groupé : état=%s", state)
	}
	// sans jeton CSRF : refusé
	resp, _ = e.cli.PostForm(e.srv.URL+"/activite/retirer", url.Values{"id": {"1"}})
	if resp.StatusCode != 403 {
		t.Fatalf("CSRF absent : %d", resp.StatusCode)
	}
}

// clientTorrent retient les torrents supprimés.
type clientTorrent struct{ supprimes []string }

func (c *clientTorrent) Add(context.Context, qbit.AddOptions) error { return nil }
func (c *clientTorrent) List(context.Context, string) ([]qbit.Torrent, error) {
	return nil, nil
}
func (c *clientTorrent) SetSeedLimit(context.Context, string, int) error { return nil }
func (c *clientTorrent) Delete(_ context.Context, h string, files bool) error {
	if files {
		h += "+fichiers"
	}
	c.supprimes = append(c.supprimes, h)
	return nil
}

// Retirer un téléchargement ne touche à qBittorrent que si la case est cochée.
func TestRetirerGardeLeTorrent(t *testing.T) {
	q := &clientTorrent{}
	e := setup(t, func(d *Deps) { d.Auto = func() *grab.Service { return &grab.Service{Q: q} } })
	for i, h := range []string{"aa", "bb", "cc", "dd"} {
		if _, err := e.st.DB.Exec(`INSERT INTO download(id,kind,media_src_id,title,indexer,info_hash,category,state,grabbed_at) VALUES(?,'movie',1,?,'Idx',?,'mh','downloading','x')`, i+1, h, h); err != nil {
			t.Fatal(err)
		}
	}
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	tok := e.csrf(t, "/activite")
	e.body(t, mustPost(e, "/activite/retirer", url.Values{"csrf": {tok}, "id": {"1"}, "fichiers": {""}}))
	e.body(t, mustPost(e, "/activite/retirer-lot", url.Values{"csrf": {tok}, "id": {"2"}}))
	if len(q.supprimes) != 0 {
		t.Fatalf("case décochée : %v supprimés de qBittorrent", q.supprimes)
	}
	var n int
	e.st.DB.QueryRow(`SELECT COUNT(*) FROM download WHERE state='removed' AND detail=?`, grab.KeptInClient).Scan(&n)
	if n != 2 {
		t.Fatalf("%d téléchargements retirés sur 2", n)
	}
	e.body(t, mustPost(e, "/activite/retirer", url.Values{"csrf": {tok}, "id": {"3"}, "fichiers": {"1"}}))
	e.body(t, mustPost(e, "/activite/blocklister", url.Values{"csrf": {tok}, "id": {"4"}}))
	if strings.Join(q.supprimes, " ") != "cc+fichiers dd+fichiers" {
		t.Fatalf("suppressions : %v", q.supprimes)
	}
}

// Manquants : filtre « en file / manquant » et tri par titre ou par état. Fiche : la pastille d'une saison est verte quand
// tout ce qui est suivi et diffusé est là.
func TestManquantsEtPastilles(t *testing.T) {
	e := setup(t)
	if _, err := e.st.DB.Exec(`
		INSERT INTO media(id,kind,src_id,title,sort_title,path,monitored,raw) VALUES (1,'movie',1,'Zèbre','z','/z',1,'{}'),(2,'movie',2,'Abeille','a','/a',1,'{}'),(3,'series',3,'Suite','s','/s',1,'{}');
		INSERT INTO download(kind,media_src_id,title,indexer,info_hash,category,state,grabbed_at) VALUES('movie',1,'Z','Idx','aa','mh','downloading','x');
		INSERT INTO media_file(media_id,src_id,relative_path,raw) VALUES (3,10,'a.mkv','{}');
		INSERT INTO episode(media_id,src_id,season,number,title,air_date,monitored,file_src_id) VALUES
		 (3,1,1,1,'là','2020-01-01',1,10),(3,2,1,2,'annoncé','2999-01-01',1,0),(3,3,1,3,'sans date','',1,0),(3,4,1,4,'pas suivi','2020-01-01',0,0),
		 (3,5,2,1,'là','2020-01-01',1,10),(3,6,2,2,'manque','2020-01-01',1,0),
		 (3,7,3,1,'manque','2020-01-01',1,0),(3,8,4,1,'annoncé','2999-01-01',1,0)`); err != nil {
		t.Fatal(err)
	}
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	page := func(p string) string { resp, _ := e.cli.Get(e.srv.URL + p); return e.body(t, resp) }
	b := page("/activite?onglet=manquants&tri=titre")
	if i, j := strings.Index(b, "Abeille"), strings.Index(b, "Zèbre"); i < 0 || j < i {
		t.Error("tri par titre")
	}
	b = page("/activite?onglet=manquants&tri=etat")
	if i, j := strings.Index(b, "Zèbre"), strings.Index(b, "Abeille"); i < 0 || j < i {
		t.Error("tri par état : en file d'abord")
	}
	if b = page("/activite?onglet=manquants&etat=file"); strings.Contains(b, "Abeille") || !strings.Contains(b, "Zèbre") {
		t.Error("filtre « en file »")
	}
	if b = page("/activite?onglet=manquants&etat=manquant"); !strings.Contains(b, "Abeille") || strings.Contains(b, "Zèbre") {
		t.Error("filtre « manquant »")
	}
	b = page("/media/3")
	for saison, veut := range map[string]string{"1": `badge ok" title="Épisodes présents sur épisodes connus" data-suivi-compte data-total="4"`, "2": `badge warn"`, "3": `badge err"`, "4": `badge "`} {
		i := strings.Index(b, "Saison "+saison+"<")
		if i < 0 || !strings.Contains(b[i:i+250], veut) {
			t.Errorf("saison %s : %q attendu", saison, veut)
		}
	}
	if b = page("/bibliotheque"); !strings.Contains(b, "2 / 5") && !strings.Contains(b, "Suite") {
		t.Error("bibliothèque")
	}
}

// Historique : 50 lignes, puis 50 de plus à chaque suite, filtre compris.
func TestHistoriqueParCinquante(t *testing.T) {
	e := setup(t)
	for i := 0; i < 120; i++ {
		if _, err := e.st.DB.Exec(`INSERT INTO history(at,kind,media_src_id,event,title,detail) VALUES('2026-12-13T10:00:00Z','system',0,'task_run',?,'')`, fmt.Sprintf("tache-%03d", i)); err != nil {
			t.Fatal(err)
		}
	}
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	for _, c := range []struct {
		page string
		want int
		next string
	}{{"", 50, "page=2"}, {"&page=2", 100, "page=3"}, {"&page=3", 120, ""}, {"&page=9999", 120, ""}} {
		resp, _ := e.cli.Get(e.srv.URL + "/activite?onglet=historique&evenement=task_run" + c.page)
		b := e.body(t, resp)
		if n := strings.Count(b, `title="Tache-`) + strings.Count(b, `title="tache-`); n != c.want {
			t.Errorf("page %q : %d lignes, attendu %d", c.page, n, c.want)
		}
		if strings.Contains(b, "data-suite") != (c.next != "") || !strings.Contains(b, c.next) {
			t.Errorf("page %q : lien vers la suite", c.page)
		}
	}
}
