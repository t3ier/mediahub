package web

import (
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"mediahub/internal/jobs"
	"mediahub/internal/update"
)

func TestMiseAJour(t *testing.T) {
	ancien := update.StatusFile
	update.StatusFile = filepath.Join(t.TempDir(), "status.json")
	defer func() { update.StatusFile = ancien }()
	e := setup(t, func(d *Deps) { d.Cfg.Update.Repo, d.Cfg.DataDir, d.Version = "moi/depot", t.TempDir(), "v1.0.0" })
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	page := func() string {
		resp, err := e.cli.Get(e.srv.URL + "/reglages")
		if err != nil {
			t.Fatal(err)
		}
		return e.body(t, resp)
	}
	if b := page(); !strings.Contains(b, "À jour") || strings.Contains(b, "Installer v") {
		t.Fatal("réglages : aucune version plus récente, pas de bouton")
	}
	if err := e.st.SetSetting(jobs.UpdateLatestKey, "v1.1.0"); err != nil {
		t.Fatal(err)
	}
	if b := page(); !strings.Contains(b, "Installer v1.1.0") {
		t.Fatal("réglages : bouton d'installation absent")
	}
	e.body(t, mustPost(e, "/reglages/mise-a-jour", url.Values{"csrf": {e.csrf(t, "/reglages")}}))
	if b := page(); !strings.Contains(b, "data-maj-en-cours") || strings.Contains(b, "Installer v1.1.0") {
		t.Fatal("réglages : la demande d'installation devrait être en cours")
	}
}
