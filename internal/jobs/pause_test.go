package jobs

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"mediahub/internal/grab"
)

// Une cible cherchée pendant la pause d'un indexeur est reprise une fois en fin de passage, sans boucler.
func TestCibleRepriseApresPause(t *testing.T) {
	restPoll = time.Millisecond
	defer func() { restPoll = time.Minute }()
	r := newRunner(t, time.Now(), "")
	var bon atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.URL.Path == "/plein" {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		bon.Add(1)
		fmt.Fprint(w, `<rss><channel></channel></rss>`)
	}))
	defer srv.Close()
	idx := ""
	for _, n := range []string{"plein", "bon"} {
		idx += fmt.Sprintf(`,{"name":%q,"implementation":"Torznab","enableRss":true,"enableAutomaticSearch":true,"fields":[{"name":"baseUrl","value":%q},{"name":"apiPath","value":"/%s"},{"name":"apiKey","value":"k"},{"name":"categories","value":[2000]}]}`, n, srv.URL, n)
	}
	for _, app := range []string{"sonarr", "radarr"} {
		if _, err := r.Store.DB.Exec(`INSERT INTO arr_config(app,name,json) VALUES(?,'indexer',?)`, app, "["+idx[1:]+"]"); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Store.DB.Exec(`INSERT INTO arr_config(app,name,json) VALUES(?,'qualitydefinition','[]')`, app); err != nil {
			t.Fatal(err)
		}
	}
	for i := 1; i <= 2; i++ {
		if _, err := r.Store.DB.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,path,monitored,raw) VALUES(?,'movie',?,?,?,'/x',1,'{}')`, i, i, fmt.Sprint("Film", i), fmt.Sprint("film", i)); err != nil {
			t.Fatal(err)
		}
	}
	n, _, err := r.searchMissing(context.Background(), 20, 0, missingEvery)
	// Film1 reçoit le refus (429), Film2 tombe pendant la pause : chacun est repris une fois
	if err != nil || n != 4 || bon.Load() != 4 {
		t.Fatalf("recherches=%d requêtes=%d %v", n, bon.Load(), err)
	}
}

// Le passage planifié des manquants, coupé par un redémarrage, reprend à la minute suivante là où il en était ; une fois
// terminé, il attend l'heure prévue suivante.
func TestManquantsReprisApresCoupure(t *testing.T) {
	r := newRunner(t, h(28, 7, 0), "")
	r.Cfg.Automation.Mode, r.Cfg.Automation.ImportMode = grab.ModeLive, grab.ModeLive
	r.Cfg.Automation.LibraryRoot, r.Cfg.Automation.LibraryNoMount = t.TempDir(), true
	r.auto = &grab.Service{DB: r.Store.DB, Log: r.Log, Mode: grab.ModeLive}
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n.Add(1)
		fmt.Fprint(w, `<rss><channel></channel></rss>`)
	}))
	defer srv.Close()
	idx := fmt.Sprintf(`[{"name":"bon","implementation":"Torznab","enableRss":true,"enableAutomaticSearch":true,"fields":[{"name":"baseUrl","value":%q},{"name":"apiPath","value":"/bon"},{"name":"apiKey","value":"k"},{"name":"categories","value":[2000]}]}]`, srv.URL)
	exec := func(q string, a ...any) {
		t.Helper()
		if _, err := r.Store.DB.Exec(q, a...); err != nil {
			t.Fatal(err)
		}
	}
	for _, app := range []string{"sonarr", "radarr"} {
		exec(`INSERT INTO arr_config(app,name,json) VALUES(?,'indexer',?)`, app, idx)
		exec(`INSERT INTO arr_config(app,name,json) VALUES(?,'qualitydefinition','[]')`, app)
	}
	for i := 1; i <= 2; i++ {
		exec(`INSERT INTO media(id,kind,src_id,title,sort_title,path,monitored,raw) VALUES(?,'movie',?,?,?,'/x',1,'{}')`, i, i, fmt.Sprint("Film", i), fmt.Sprint("film", i))
	}
	r.ran("missing", h(27, 19, 0))
	if err := r.Store.SetSetting(AutoSearchKey, "1"); err != nil {
		t.Fatal(err)
	}
	wait := func(what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(4 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("rien vu : ", what)
			}
		}
	}
	idle := func() bool {
		if !r.missingRun.TryLock() {
			return false
		}
		r.missingRun.Unlock()
		return true
	}
	ctx, cancel := context.WithCancel(context.Background())
	r.autoMissing(ctx, h(28, 7, 0))
	wait("premier film", func() bool { v, _, _ := r.Store.Setting(missingDoneKey); return v != "" })
	cancel() // redémarrage pendant la pause entre deux films
	wait("fin du passage coupé", idle)
	r.Now = func() time.Time { return h(28, 7, 20) }
	if due, _ := r.due("missing", h(28, 7, 20)); !due {
		t.Fatal("un passage coupé doit reprendre")
	}
	r.autoMissing(context.Background(), h(28, 7, 20))
	wait("fin de la reprise", idle)
	if n.Load() != 2 {
		t.Fatalf("%d recherches, attendu une par film", n.Load())
	}
	if due, _ := r.due("missing", h(28, 18, 59)); due {
		t.Fatal("terminé : rien avant 19 h")
	}
	if due, _ := r.due("missing", h(28, 19, 0)); !due {
		t.Fatal("à 19 h, nouveau passage")
	}
}
