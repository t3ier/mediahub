package web

import (
	"net/url"
	"strings"
	"testing"
	"time"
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
