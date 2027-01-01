package web

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mediahub/internal/renumber"
)

func TestFormatDossierRacine(t *testing.T) {
	var ran string
	e := setup(t, func(d *Deps) { d.Tasks = func(_ context.Context, k string) error { ran = k; return nil } })
	racine := filepath.ToSlash(t.TempDir())
	animes, series := racine+"/Animes", racine+"/Series"
	os.Mkdir(animes, 0o755)
	os.Mkdir(series, 0o755)
	e.st.DB.Exec(`INSERT INTO arr_config(app,name,json) VALUES('sonarr','rootfolder',?),('radarr','rootfolder','[]')`, `[{"id":1,"path":"`+animes+`"},{"id":2,"path":"`+series+`"}]`)
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	page := func() string {
		resp, _ := e.cli.Get(e.srv.URL + "/dossiers")
		return e.body(t, resp)
	}
	b := page()
	if dst := os.Getenv("APERCU"); dst != "" {
		os.WriteFile(dst, []byte(b), 0o644)
	}
	if strings.Count(b, "conseillé pour les animes") != 3 || strings.Count(b, `value="tvdb" selected`) != 0 {
		t.Fatal("choix du format absent d'une fenêtre")
	}
	csrf := csrfRe.FindStringSubmatch(b)[1]
	post := func(format string) {
		resp, err := e.cli.PostForm(e.srv.URL+"/dossiers/modifier", url.Values{"csrf": {csrf}, "ancien": {animes}, "chemin": {animes}, "numerotation": {format}})
		if err != nil || resp.StatusCode != 303 {
			t.Fatalf("%v %v", resp, err)
		}
		e.body(t, resp)
	}
	post(renumber.TVDB)
	if renumber.Mode(e.st.DB, animes) != renumber.TVDB || renumber.Mode(e.st.DB, series) != renumber.TMDB || ran != "episodes" {
		t.Errorf("format non enregistré, ou conversion non lancée (%q)", ran)
	}
	if b = page(); strings.Count(b, `value="tvdb" selected`) != 1 || !strings.Contains(b, `<span class="badge">TheTVDB</span>`) {
		t.Error("format absent de la page")
	}
	post("autre")
	if renumber.Mode(e.st.DB, animes) != renumber.TVDB {
		t.Error("format inconnu enregistré")
	}
	ran = ""
	if post(renumber.TMDB); renumber.Mode(e.st.DB, animes) != renumber.TMDB || ran != "episodes" {
		t.Error("retour à TMDB")
	}
}

func TestNumerotationDUneSerie(t *testing.T) {
	ran := 0
	e := setup(t, func(d *Deps) { d.Tasks = func(context.Context, string) error { ran++; return nil } })
	e.st.DB.Exec(`INSERT INTO quality_profile(app,src_id,name,raw) VALUES('sonarr',7,'VF','{}')`)
	if _, err := e.st.DB.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,path,raw,series_type,monitored,quality_profile_id) VALUES(1,'series',1,'S','s','/d/S','{}','anime',1,7)`); err != nil {
		t.Fatal(err)
	}
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	resp, _ := e.cli.Get(e.srv.URL + "/media/1")
	csrf := csrfRe.FindStringSubmatch(e.body(t, resp))[1]
	for _, c := range []struct {
		envoi, garde string
		taches       int
	}{{"", "", 0}, {"tmdb", "tmdb", 1}, {"tmdb", "tmdb", 1}, {"autre", "tmdb", 1}, {"", "", 2}} {
		resp, _ := e.cli.PostForm(e.srv.URL+"/media/1/reglages", url.Values{"csrf": {csrf}, "profil": {"7"}, "numerotation": {c.envoi}})
		e.body(t, resp)
		if got := renumber.Choice(e.st.DB, 1); got != c.garde || ran != c.taches {
			t.Errorf("envoi %q : choix %q, tâches %d (%s)", c.envoi, got, ran, resp.Header.Get("Location"))
		}
	}
}
