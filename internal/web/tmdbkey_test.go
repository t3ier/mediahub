package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mediahub/internal/tmdb"
)

func TestCleTMDB(t *testing.T) {
	bonne, mauvaise := strings.Repeat("ab", 16), strings.Repeat("cd", 16)
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.URL.RawQuery, bonne) {
			w.WriteHeader(401)
		}
		w.Write([]byte("{}"))
	}))
	defer api.Close()
	avant := tmdb.BaseURL
	tmdb.BaseURL = api.URL
	defer func() { tmdb.BaseURL = avant }()
	e := setup(t)
	e.cfg.TMDBSaved = func() string { k, _, _ := e.st.Setting(TMDBKeySetting); return k }
	e.cfg.TMDB.APIKeyFile = filepath.Join(t.TempDir(), "cle")
	os.WriteFile(e.cfg.TMDB.APIKeyFile, []byte("du-fichier\n"), 0o600)
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	csrf := e.csrf(t, "/reglages/tmdb")
	for _, c := range []struct{ cle, retirer, active, dit string }{
		{"", "", "du-fichier", "32 caractères"}, {"trop-court", "", "du-fichier", "32 caractères"}, {mauvaise, "", "du-fichier", "refuse cette clé"},
		{" " + bonne + " ", "", bonne, "enregistrée"}, {mauvaise, "", bonne, "refuse cette clé"}, {"", "1", "du-fichier", ""},
	} {
		resp, err := e.cli.PostForm(e.srv.URL+"/reglages/tmdb", url.Values{"csrf": {csrf}, "cle": {c.cle}, "retirer": {c.retirer}})
		if err != nil {
			t.Fatal(err)
		}
		e.body(t, resp)
		loc, _ := url.QueryUnescape(resp.Header.Get("Location"))
		if k, _ := e.cfg.TMDBKey(); k != c.active || !strings.Contains(loc, c.dit) {
			t.Errorf("%q : clé %q, réponse %q", c.cle, k, loc)
		}
		for _, p := range []string{"/reglages/tmdb", "/reglages", "/activite?onglet=historique"} {
			resp, _ := e.cli.Get(e.srv.URL + p)
			if b := e.body(t, resp); resp.StatusCode != 200 || strings.Contains(b, bonne) || strings.Contains(b, "du-fichier") || strings.Contains(loc, bonne) {
				t.Errorf("%s : %d, ou clé affichée", p, resp.StatusCode)
			}
		}
	}
}
