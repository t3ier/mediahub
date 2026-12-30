package jobs

import (
	"context"
	"strings"
	"testing"
	"time"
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
	r.searchMu.Lock() // laisse finir la boucle lancée par RunTask
	r.searchMu.Unlock()
	r.searches(ctx)
	if waiting() != "1" || !r.force["upgrades-recent"] {
		t.Fatal("la demande doit rester en attente")
	}
	r.upgradeMu.Unlock()
	r.searches(ctx)
	if waiting() != "" {
		t.Fatal("la demande doit être prise en compte")
	}
	js, _ := r.Store.Jobs()
	for _, j := range js { // téléchargement non actif dans ce test : la raison est dite
		if j.Name == "upgrades-recent" && !j.OK && strings.Contains(j.Detail, "pas actif") {
			return
		}
	}
	t.Fatalf("raison absente : %+v", js)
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
