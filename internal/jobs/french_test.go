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

// Un média récent ou à venir peut avoir été ajouté avant que TMDB publie son titre français : il est relu une fois par
// semaine. Un média ancien dont le titre est connu n'est jamais redemandé.
func TestTitreFrancaisRelu(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	r := newRunner(t, now, "")
	r.Now = func() time.Time { return now }
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		calls++
		fmt.Fprint(w, `{"title":"Titre Français"}`)
	}))
	defer srv.Close()
	if _, err := r.Store.DB.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,year,path,tmdb_id,raw) VALUES
		(1,'movie',9,'Original Title','o',2026,'/data/Films/Original Title (2026)',10,'{"titleFR":"Original Title"}'),
		(2,'movie',8,'Old Movie','o',1999,'/data/Films/Old Movie (1999)',11,'{"titleFR":"Vieux Film"}')`); err != nil {
		t.Fatal(err)
	}
	terms := func(id int64) []string {
		r.TMDB = tmdb.New("k")
		r.TMDB.Base = srv.URL
		target, _ := search.TargetFor(r.Store.DB, id, 0, nil)
		return r.withFrench(context.Background(), target).Terms()
	}
	if got := terms(1); !slices.Contains(got, "Titre Francais 2026") || calls != 1 {
		t.Fatalf("titre récent non relu : %q, %d appel(s)", got, calls)
	}
	if got := terms(1); !slices.Contains(got, "Titre Francais 2026") || calls != 1 {
		t.Fatalf("relu deux fois le même jour : %q, %d appel(s)", got, calls)
	}
	now = now.Add(8 * 24 * time.Hour)
	if terms(1); calls != 2 {
		t.Fatalf("pas relu après une semaine : %d appel(s)", calls)
	}
	if got := terms(2); !slices.Contains(got, "Vieux Film 1999") || calls != 2 {
		t.Fatalf("média ancien : %q, %d appel(s)", got, calls)
	}
}
