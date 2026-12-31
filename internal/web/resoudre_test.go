package web

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"mediahub/internal/grab"
	"mediahub/internal/observe"
	"mediahub/internal/qbit"
)

type torrentsRecus struct{ list []qbit.Torrent }

func (q torrentsRecus) Add(context.Context, qbit.AddOptions) error           { return nil }
func (q torrentsRecus) List(context.Context, string) ([]qbit.Torrent, error) { return q.list, nil }
func (q torrentsRecus) Delete(context.Context, string, bool) error           { return nil }
func (q torrentsRecus) SetSeedLimit(context.Context, string, int) error      { return nil }

// « Résoudre » : pastilles et coches selon le fichier en place de chaque épisode.
func TestResoudrePastilles(t *testing.T) {
	dl, lib := t.TempDir(), t.TempDir()
	var svc *grab.Service
	e := setup(t, func(d *Deps) { d.Auto = func() *grab.Service { return svc } })
	svc = &grab.Service{DB: e.st.DB, Categories: map[string]string{"series": "mh"}, Q: torrentsRecus{[]qbit.Torrent{{Hash: "abc", ContentPath: dl}}}}
	// comme en vrai : comparer deux qualités relit les règles en base, qui n'a qu'une connexion
	rules := func(observe.Candidate) (n int) {
		_ = e.st.DB.QueryRow(`SELECT COUNT(*) FROM quality_profile`).Scan(&n)
		return n
	}
	svc.QualityIndex, svc.Source = rules, rules
	e.cli.Timeout = 10 * time.Second
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	exec := func(q string, a ...any) {
		t.Helper()
		if _, err := e.st.DB.Exec(q, a...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO media(id,kind,src_id,title,sort_title,path,monitored,series_type,raw) VALUES(1,'series',10,'Ma Série','ma serie',?,1,'standard','{}')`, lib)
	exec(`INSERT INTO download(id,kind,media_src_id,season,episodes,seasons,title,indexer,info_hash,category,quality,quality_id,score,state,grabbed_at) VALUES(5,'series',10,1,'[]','','Ma.Serie.S01.1080p','x','abc','mh','WEBDL-1080p',5,300,'quarantine','x')`)
	// épisodes 1 à 5 : moins bon, meilleur, égal, sans fichier, fichier disparu du disque
	for n, score := range map[int]int{1: 100, 2: 500, 3: 300, 4: 0, 5: 900} {
		os.WriteFile(filepath.Join(dl, fmt.Sprintf("Ma.Serie.S01E%02d.1080p.mkv", n)), []byte("x"), 0o644)
		exec(`INSERT INTO episode(media_id,src_id,season,number,title,file_src_id) VALUES(1,?,1,?,'',?)`, n, n, map[bool]int{true: n}[score > 0])
		if score > 0 {
			exec(`INSERT INTO media_file(media_id,src_id,relative_path,quality,custom_format_score,raw) VALUES(1,?,?,'WEBDL-1080p',?,'{"quality":{"quality":{"id":5}}}')`, n, fmt.Sprint(n, ".mkv"), score)
		}
		if n != 5 {
			os.WriteFile(filepath.Join(lib, fmt.Sprint(n, ".mkv")), nil, 0o644)
		}
	}
	resp, err := e.cli.Get(e.srv.URL + "/activite/resoudre?id=5")
	if err != nil {
		os.Exit(3) // la base est bloquée : la fermeture du test attendrait sans fin
	}
	page := e.body(t, resp)
	rows := regexp.MustCompile(`(?s)<li>\s*<input type="checkbox".*?</li>`).FindAllString(page, -1)
	if len(rows) != 5 {
		t.Fatalf("%d lignes", len(rows))
	}
	hidden := regexp.MustCompile(`<span class="[^"]*"[^>]* hidden>[^<]*</span>`)
	for i, w := range []struct {
		badge   string
		checked bool
	}{{`badge ok" data-scores`, true}, {`badge err" data-scores`, false}, {`badge " data-scores`, false}, {`data-aucun`, true}, {`data-aucun`, true}} {
		seen := hidden.ReplaceAllString(rows[i], "")
		if !strings.Contains(seen, w.badge) || strings.Contains(seen, " checked") != w.checked || strings.Contains(seen, "data-mieux") != w.checked ||
			strings.Contains(seen, "data-deja") == strings.Contains(seen, "data-aucun") {
			t.Errorf("épisode %d : %s", i+1, seen)
		}
	}
	if !strings.Contains(rows[0], "100 → 300") {
		t.Error("score en place puis nouveau score attendus")
	}
}

// Un pack importé en partie : les épisodes laissés de côté se forcent depuis « Résoudre », ouvert depuis l'historique.
func TestResoudrePackImporteEnPartie(t *testing.T) {
	dl, lib := t.TempDir(), t.TempDir()
	var svc *grab.Service
	e := setup(t, func(d *Deps) { d.Auto = func() *grab.Service { return svc } })
	svc = &grab.Service{DB: e.st.DB, Categories: map[string]string{"series": "mh"}, Q: torrentsRecus{[]qbit.Torrent{{Hash: "abc", ContentPath: dl}}}}
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	exec := func(q string, a ...any) {
		t.Helper()
		if _, err := e.st.DB.Exec(q, a...); err != nil {
			t.Fatal(err)
		}
	}
	const laisse = "1 fichier(s); 0 remplacé(s) supprimé(s); 0 ignoré(s); 1 épisode(s) laissé(s) : fichier en place au moins aussi bon"
	exec(`INSERT INTO media(id,kind,src_id,title,sort_title,path,monitored,series_type,raw) VALUES(1,'series',10,'Ma Série','ma serie',?,1,'standard','{}')`, lib)
	for id, detail := range map[int]string{5: laisse, 6: "2 fichier(s); 0 remplacé(s) supprimé(s); 0 ignoré(s)"} {
		exec(`INSERT INTO download(id,kind,media_src_id,season,episodes,seasons,title,indexer,info_hash,category,quality,quality_id,score,state,detail,grabbed_at) VALUES(?,'series',10,1,'[]','',?,'x',?,'mh','WEBDL-1080p',5,300,'imported',?,'x')`,
			id, fmt.Sprint("Ma.Serie.S01.1080p.", id), map[int]string{5: "abc", 6: "def"}[id], detail)
		exec(`INSERT INTO history(at,kind,media_src_id,event,title,detail) VALUES('2026-01-01T00:00:00Z','series',10,'imported',?,?)`, fmt.Sprint("Ma.Serie.S01.1080p.", id), detail)
	}
	for n := 1; n <= 2; n++ {
		os.WriteFile(filepath.Join(dl, fmt.Sprintf("Ma.Serie.S01E%02d.1080p.mkv", n)), []byte("x"), 0o644)
		exec(`INSERT INTO episode(media_id,src_id,season,number,title,file_src_id) VALUES(1,?,1,?,'',0)`, n, n)
	}
	resp, _ := e.cli.Get(e.srv.URL + "/activite?onglet=historique")
	if b := e.body(t, resp); !strings.Contains(b, `href="/activite/resoudre?id=5"`) || strings.Contains(b, `href="/activite/resoudre?id=6"`) {
		t.Error("historique : seul l'import avec des épisodes laissés propose « Résoudre »")
	}
	resp, _ = e.cli.Get(e.srv.URL + "/activite/resoudre?id=6")
	if e.body(t, resp); resp.Header.Get("Location") == "" {
		t.Error("un import complet n'a rien à résoudre")
	}
	resp, _ = e.cli.Get(e.srv.URL + "/activite/resoudre?id=5")
	page := e.body(t, resp)
	if n := strings.Count(page, `type="checkbox" name="importer_`); n != 2 {
		t.Fatalf("fichiers proposés : %d\n%s", n, page)
	}
	if strings.Contains(page, `value="autre"`) || strings.Contains(page, `action="/activite/retirer"`) {
		t.Error("import déjà fait : ni « autre version » ni « retirer »")
	}
	tok := e.csrf(t, "/activite")
	resp, _ = e.cli.PostForm(e.srv.URL+"/activite/resoudre", map[string][]string{"csrf": {tok}, "id": {"5"}, "action": {"associer"},
		"fichier": {"Ma.Serie.S01E01.1080p.mkv", "Ma.Serie.S01E02.1080p.mkv"}, "code_0": {"S01E01"}, "code_1": {"S01E02"}, "importer_1": {"1"}})
	e.body(t, resp)
	var state, manual string
	_ = e.st.DB.QueryRow(`SELECT state FROM download WHERE id=5`).Scan(&state)
	_ = e.st.DB.QueryRow(`SELECT value FROM setting WHERE key LIKE '%:5' OR key LIKE '%.5'`).Scan(&manual)
	if state != "completed" || !strings.Contains(manual, "S01E02") || strings.Contains(manual, "S01E01") {
		t.Errorf("état %q, choix %q : l'épisode coché doit repartir à l'import", state, manual)
	}
}
