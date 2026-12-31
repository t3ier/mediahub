package jobs

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"mediahub/internal/search"
	"mediahub/internal/tmdb"
)

// Le titre français est demandé aux indexeurs ; TMDB n'est interrogé qu'une fois.
func TestRechercheTitreFrancais(t *testing.T) {
	r := newRunner(t, time.Now(), "")
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		calls++
		fmt.Fprint(w, `{"name":"L'Attaque des Titans"}`)
	}))
	defer srv.Close()
	if _, err := r.Store.DB.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,path,tmdb_id,raw) VALUES(1,'series',9,'Attack on Titan','a','/data/Animes/Attack on Titan (2013)',1429,'{}')`); err != nil {
		t.Fatal(err)
	}
	for i := range 2 {
		r.TMDB = tmdb.New("k") // sans mémoire : seule la base évite le second appel
		r.TMDB.Base = srv.URL
		target, _ := search.TargetFor(r.Store.DB, 1, 2, nil)
		terms := r.withFrench(context.Background(), target).Terms()
		for _, want := range []string{"Attack on Titan S02", "L Attaque des Titans S02", "L'Attaque des Titans S02"} {
			if !slices.Contains(terms, want) {
				t.Errorf("passage %d : %q absent de %q", i, want, terms)
			}
		}
	}
	if calls != 1 {
		t.Errorf("%d appels à TMDB", calls)
	}
}
