package grab

import (
	"context"
	"testing"

	"mediahub/internal/observe"
)

// Le bonus d'indexeur départage les releases d'une recherche ; il n'est pas enregistré et ne relance rien.
func TestBonusIndexeur(t *testing.T) {
	e := newEnv(t, 1)
	e.svc.Bonus = map[string]int{"favori": 500}
	bonus := func(c observe.Candidate) observe.Candidate { c.Result.Bonus = e.svc.Bonus[c.Item.Indexer]; return c }
	n, errs := e.svc.Process(context.Background(), []observe.Candidate{
		bonus(e.cand("/a.torrent", "public", 1000, 5, 50, "")), bonus(e.cand("/b.torrent", "favori", 700, 5, 3, ""))}, e.now)
	if n != 1 || len(errs) != 0 || e.count(`SELECT COUNT(*) FROM download WHERE indexer='favori' AND score=700`) != 1 {
		t.Fatalf("la release favorisée doit être prise, son score enregistré sans le bonus (n=%d %v)", n, errs)
	}
	// la release écartée ne revient pas pendant le téléchargement ; une release nettement meilleure passe
	if e.svc.overlap(bonus(e.cand("/a.torrent", "public", 1000, 5, 50, ""))) == "" {
		t.Error("l'avance de l'indexeur favorisé doit tenir")
	}
	if why := e.svc.overlap(bonus(e.cand("/c.torrent", "public", 1300, 5, 50, ""))); why != "" {
		t.Errorf("release nettement meilleure refusée : %s", why)
	}
	// un bonus seul ne lance pas un second téléchargement
	if e.svc.overlap(bonus(e.cand("/b.torrent", "favori", 700, 5, 3, ""))) == "" {
		t.Error("à score égal, le bonus ne doit rien relancer")
	}
}
