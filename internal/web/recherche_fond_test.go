package web

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mediahub/internal/search"
)

// lentSearcher : des indexeurs qui mettent du temps ; note les recherches interrompues ou menées en même temps.
type lentSearcher struct {
	fakeSearcher
	duree                          time.Duration
	finies, coupees, actives, maxi atomic.Int32
}

func (l *lentSearcher) AutoSearch(ctx context.Context, t search.Target) (int, int, []error) {
	if n := l.actives.Add(1); n > l.maxi.Load() {
		l.maxi.Store(n)
	}
	defer l.actives.Add(-1)
	select {
	case <-ctx.Done():
		l.coupees.Add(1)
	case <-time.After(l.duree):
		l.finies.Add(1)
	}
	return 1, 1, nil
}

// Deux épisodes cherchés d'affilée : la seconde recherche n'interrompt pas la première, même si le téléphone abandonne sa
// requête, et la réponse n'attend pas plus que searchReply.
func TestDeuxRecherchesDAffilee(t *testing.T) {
	avant := searchReply
	t.Cleanup(func() { searchReply = avant })
	l := &lentSearcher{duree: 300 * time.Millisecond}
	e := setup(t, func(d *Deps) { d.Search = l })
	if _, err := e.st.DB.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,path,raw,monitored) VALUES(5,'series',50,'S','s','/d/S','{}',1)`); err != nil {
		t.Fatal(err)
	}
	e.st.DB.Exec(`INSERT INTO episode(media_id,src_id,season,number,title,air_date,monitored) VALUES(5,-1,4,29,'A','2023-01-01',1),(5,-2,4,30,'B','2023-01-02',1)`)
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	tok := e.csrf(t, "/media/5")
	cherche := func(ctx context.Context, ep string) (string, error) {
		r, _ := http.NewRequestWithContext(ctx, "POST", e.srv.URL+"/media/5/recherche/auto", strings.NewReader(url.Values{"csrf": {tok}, "saison": {"4"}, "episode": {ep}}.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("X-Requested-With", "fetch")
		resp, err := e.cli.Do(r)
		if err != nil {
			return "", err
		}
		return e.body(t, resp), nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond) // la page est quittée
	defer cancel()
	if _, err := cherche(ctx, "29"); err == nil {
		t.Fatal("la première requête devait être abandonnée")
	}
	b, err := cherche(context.Background(), "30")
	if err != nil || b != "S04E30 : 1 release(s) approuvée(s), 1 téléchargement(s) lancé(s)." {
		t.Errorf("réponse : %q %v", b, err)
	}
	if l.finies.Load() != 2 || l.coupees.Load() != 0 || l.maxi.Load() != 1 {
		t.Errorf("finies %d, coupées %d, en même temps %d", l.finies.Load(), l.coupees.Load(), l.maxi.Load())
	}
	searchReply = 20 * time.Millisecond
	if b, _ = cherche(context.Background(), "29"); !strings.Contains(b, "Recherche en cours") {
		t.Errorf("recherche longue : %q", b)
	}
	for i := 0; i < 100 && l.finies.Load() < 3; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(50 * time.Millisecond) // la trace s'écrit avant la fermeture de la base
}
