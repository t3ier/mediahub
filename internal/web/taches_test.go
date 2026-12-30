package web

import (
	"strings"
	"testing"

	"mediahub/internal/jobs"
)

// La page des tâches dit : en cours avec faites/total, en cours sans total, en attente.
func TestSuiviDesTaches(t *testing.T) {
	e := setup(t)
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	for k, v := range map[string]string{"upgrades-old.progress": "3/40/1", "episodes.progress": "0/0/1", jobs.WaitingKey("upgrades-recent"): "1"} {
		if err := e.st.SetSetting(k, v); err != nil {
			t.Fatal(err)
		}
	}
	resp, err := e.cli.Get(e.srv.URL + "/reglages/taches")
	if err != nil {
		t.Fatal(err)
	}
	b := e.body(t, resp)
	for _, want := range []string{"3 / 40", `<progress max="40" value="3"`, `<progress aria-label="Actualisation des épisodes`, "En attente"} {
		if !strings.Contains(b, want) {
			t.Errorf("absent : %s", want)
		}
	}
}
