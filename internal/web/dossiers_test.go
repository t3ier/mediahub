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
