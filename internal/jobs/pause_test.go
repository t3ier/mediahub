package jobs

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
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
