package jobs

import (
	"context"
	"strings"
	"testing"
	"time"

	"mediahub/internal/store"
)

// Lancée à la main pendant l'autre recherche, une tâche reste « en attente », puis passe quand la place est libre.
func TestLancementEnAttente(t *testing.T) {
	r := newRunner(t, h(28, 12, 0), "")
	r.Now = func() time.Time { return h(28, 12, 0) }
	ctx := context.Background()
	waiting := func() string { v, _, _ := r.Store.Setting(WaitingKey("upgrades-recent")); return v }
	r.upgradeMu.Lock()
	if err := r.RunTask(ctx, "upgrades-recent"); err != nil {
		t.Fatal(err)
	}
	r.searches(ctx)
	r.forceMu.Lock()
	forced := r.force["upgrades-recent"]
	r.forceMu.Unlock()
	if waiting() != "1" || !forced {
		t.Fatal("la demande doit rester en attente")
	}
	r.upgradeMu.Unlock()
	// La boucle lancée par RunTask peut démarrer tard et tenir la place : comme en vrai, un passage suivant prend la demande.
	var js []store.JobRun
	for fin := time.Now().Add(10 * time.Second); time.Now().Before(fin); time.Sleep(5 * time.Millisecond) {
		r.searches(ctx)
		js, _ = r.Store.Jobs()
		for _, j := range js { // téléchargement non actif dans ce test : la raison est dite
			if waiting() == "" && j.Name == "upgrades-recent" && !j.OK && strings.Contains(j.Detail, "pas actif") {
				return
			}
		}
	}
	t.Fatalf("demande non prise en compte, ou raison absente : en attente=%q %+v", waiting(), js)
}

// Une tâche impossible ici le dit aussitôt ; une tâche déjà en cours n'est pas relancée.
func TestLancementRefuse(t *testing.T) {
	r := newRunner(t, h(28, 12, 0), "")
	if err := r.RunTask(context.Background(), "update"); err == nil {
		t.Error("sans dépôt : une raison est attendue")
	}
	r.progress("missing", 3, 40)
	if err := r.RunTask(context.Background(), "missing"); err != nil || r.force["missing"] {
		t.Errorf("déjà en cours : %v", err)
	}
}
