package grab

import (
	"context"
	"testing"
	"time"

	"mediahub/internal/observe"
	"mediahub/internal/qbit"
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

// Un pack favorisé garde aussi son avance face aux épisodes isolés.
func TestBonusPack(t *testing.T) {
	e := newEnv(t, 1)
	e.svc.MinGain = func(observe.Candidate) int { return 300 }
	a, b := e.cand("/a.torrent", "public", 1000, 5, 5, ""), e.cand("/b.torrent", "favori", 600, 5, 5, "")
	if !e.svc.improves(a, b) {
		t.Fatal("sans bonus, +400 suffit")
	}
	b.Result.Bonus = 300
	if e.svc.improves(a, b) {
		t.Error("l'avance du bonus doit compter dans l'écart minimal")
	}
	a.Result.Score, a.Result.Bonus, b.Result.Bonus = 700, 300, 0
	if e.svc.improves(a, b) {
		t.Error("un bonus seul ne doit pas lancer un second téléchargement")
	}
}

// Un torrent resté sans source 24 h ne bloque plus une autre release, mais n'est pas redemandé lui-même.
func TestSansSource(t *testing.T) {
	e := newEnv(t, 1)
	ctx := context.Background()
	un := e.cand("/a.torrent", "public", 1000, 5, 1, "")
	autre := e.cand("/b.torrent", "prive", 700, 5, 9, "")
	if n, errs := e.svc.Process(ctx, []observe.Candidate{un}, e.now); n != 1 || len(errs) != 0 {
		t.Fatal(n, errs)
	}
	var hash string
	_ = e.st.DB.QueryRow(`SELECT info_hash FROM download`).Scan(&hash)
	etat := func(state string, progress float64, h int) {
		e.q.list["mh-films"] = []qbit.Torrent{{Hash: hash, State: state, Progress: progress}}
		if err := e.svc.Track(ctx, e.now.Add(time.Duration(h)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		state string
		h     int
	}{{"stalledDL", 23}, {"queuedDL", 48}} {
		if etat(c.state, 0, c.h); e.svc.overlap(autre) == "" {
			t.Fatalf("%+v : doit encore bloquer", c)
		}
	}
	etat("stalledDL", 0, 25)
	if why := e.svc.overlap(autre); why != "" {
		t.Error("sans source depuis 24 h :", why)
	}
	if e.svc.overlap(un) == "" {
		t.Error("la release bloquée ne doit pas être redemandée")
	}
	if etat("downloading", 0.1, 26); e.svc.overlap(autre) == "" || e.count(`SELECT COUNT(*) FROM download WHERE detail<>''`) != 0 {
		t.Error("le téléchargement a repris : il compte de nouveau")
	}
	etat("stalledDL", 0, 27)
}
