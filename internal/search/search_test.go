package search

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mediahub/internal/decide"
	"mediahub/internal/feed"
	"mediahub/internal/store"
)

func TestTerms(t *testing.T) {
	for _, c := range []struct {
		t    Target
		want string
	}{
		{Target{Kind: "movie", Title: "Dune", Year: 2021}, "Dune 2021"},
		{Target{Kind: "series", Title: "Silo", Season: 2, Episodes: []int{3}}, "Silo S02E03"},
		{Target{Kind: "series", Title: "Silo", Season: 2}, "Silo S02"},
		{Target{Kind: "series", Title: "Silo"}, "Silo"},
	} {
		if got := c.t.Terms()[0]; got != c.want {
			t.Errorf("%q, attendu %q", got, c.want)
		}
	}
}

func TestSearchURL(t *testing.T) {
	s := feed.Source{Name: "X", Kind: "torznab", BaseURL: "http://h/1/", APIPath: "/api", APIKey: "k", Categories: []int{2000, 5000, 8000, 5070}}
	u := s.SearchURL("Dune 2021", "movie")
	if !strings.Contains(u, "q=Dune+2021") || !strings.Contains(u, "cat=2000") || strings.Contains(u, "5000") {
		t.Fatal(u)
	}
	if u := s.SearchURL("Silo S01", "series"); !strings.Contains(u, "cat=5000%2C5070") {
		t.Fatal(u)
	}
	n := feed.Source{Kind: "nyaa", BaseURL: "https://nyaa.si/", Extra: "&cats=1_0"}
	if u := n.SearchURL("Bleach", "series"); u != "https://nyaa.si/?page=rss&cats=1_0&q=Bleach" {
		t.Fatal(u)
	}
}

func TestConcernsAndCache(t *testing.T) {
	tg := Target{Kind: "series", Season: 1, Episodes: []int{2}}
	for res, want := range map[*decide.Result]bool{
		{Season: 1, Episodes: []int{2}}: true, {Season: 1}: true, {Season: 1, Episodes: []int{3}}: false, {Season: 2, Episodes: []int{2}}: false,
	} {
		if concerns(res, tg) != want {
			t.Errorf("%+v", res)
		}
	}
	c := &Cache{TTL: time.Minute}
	now := time.Now()
	c.Put([]Result{{ID: "a"}}, now)
	if _, ok := c.Get("a", now); !ok {
		t.Fatal("résultat attendu")
	}
	if _, ok := c.Get("a", now.Add(2*time.Minute)); ok {
		t.Fatal("expiré")
	}
}

func TestFetchSearchHitsEndpoint(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.URL.RawQuery
		fmt.Fprint(w, `<?xml version="1.0"?><rss><channel></channel></rss>`)
	}))
	defer srv.Close()
	_, err := feed.Search(context.Background(), srv.Client(), feed.Source{Name: "T", Kind: "torznab", BaseURL: srv.URL, APIPath: "/api", APIKey: "k", Categories: []int{5000}}, "Silo S01", "series")
	if err != nil || !strings.Contains(got, "q=Silo+S01") || !strings.Contains(got, "t=search") {
		t.Fatalf("%v %s", err, got)
	}
}

// Les titres partent comme les releases les écrivent ; le titre exact reste essayé quand il diffère.
func TestTermsPlain(t *testing.T) {
	for in, want := range map[string]string{
		"Demon Slayer -Kimetsu no Yaiba- The Movie": "Demon Slayer Kimetsu no Yaiba The Movie",
		"Halal police d’État":                       "Halal police d Etat",
		"L'Œuf du roi conquérant":                   "L Oeuf du roi conquerant",
		"劇場版「鬼滅の刃」":                                 "劇場版 鬼滅の刃",
		"ベルセルク ゴールデン":                               "ベルセルク ゴールデン",
		"Dune":                                      "Dune",
	} {
		if got := plain(in); got != want {
			t.Errorf("%q : %q, attendu %q", in, got, want)
		}
	}
	saison := Target{Kind: "series", Title: "Ozark", Season: 2, Packs: true}
	if got := strings.Join(saison.Terms(), "|"); got != "Ozark S02|Ozark integrale|Ozark complete" {
		t.Errorf("saison : %q", got)
	}
	saison.Episodes = []int{1}
	if got := saison.Terms(); len(got) != 1 {
		t.Errorf("épisode : %q", got)
	}
	got := Target{Kind: "movie", Title: "Cyberpunk: Edge", Alt: []string{"Cyberpunk Edge"}, Year: 2020}.Terms()
	if strings.Join(got, "|") != "Cyberpunk Edge 2020" {
		t.Errorf("termes : %q", got)
	}
}

// Le titre exact n'est redemandé que s'il porte un accent ou une apostrophe : mesuré sur les indexeurs, une simple
// ponctuation (deux-points, tiret, virgule) rend les mêmes résultats que le titre nu, alors qu'un accent ou une
// apostrophe en rend d'autres.
func TestTermsExact(t *testing.T) {
	for _, c := range []struct {
		t    Target
		want string
	}{
		{Target{Kind: "movie", Title: "John Wick: Chapter 3 - Parabellum", Year: 2019}, "John Wick Chapter 3 Parabellum 2019"},
		{Target{Kind: "movie", Title: "Alien, le passager", Year: 1979}, "Alien le passager 1979"},
		{Target{Kind: "movie", Title: "Le Château ambulant", Year: 2004}, "Le Chateau ambulant 2004|Le Château ambulant 2004"},
		{Target{Kind: "series", Title: "Attack on Titan", Alt: []string{"L'Attaque des Titans"}, Season: 2}, "Attack on Titan S02|L Attaque des Titans S02|L'Attaque des Titans S02"},
		{Target{Kind: "movie", Title: "劇場版ハイキュー!! ゴミ捨て場の決戦", Year: 2024}, "劇場版ハイキュー ゴミ捨て場の決戦 2024|劇場版ハイキュー!! ゴミ捨て場の決戦 2024"},
	} {
		if got := strings.Join(c.t.Terms(), "|"); got != c.want {
			t.Errorf("%q, attendu %q", got, c.want)
		}
	}
}

// Anime : le titre d'origine en lettres latines (« Shingeki no Kyojin ») est aussi demandé, beaucoup de releases ne portant
// que lui. C'est le premier titre de toute la série que reprennent les titres propres à une saison ; un titre étranger
// sans lien, ou déjà contenu dans le titre principal, n'ajoute aucune requête.
func TestTargetForAnimeAlias(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for i, m := range []struct{ title, stype, alts string }{
		{"Attack on Titan", "anime", `[{"title":"Ataque a los Titanes","sceneSeasonNumber":-1},{"title":"Shingeki no Kyojin","sceneSeasonNumber":-1},{"title":"Shingeki no Kyojin S2","sceneSeasonNumber":2}]`},
		{"Demon Slayer: Kimetsu no Yaiba", "anime", `[{"title":"Kimetsu no Yaiba","sceneSeasonNumber":-1},{"title":"Kimetsu no Yaiba S2","sceneSeasonNumber":2},{"title":"Guardianes De La Noche"}]`},
		{"Malcolm in the Middle", "standard", `[{"title":"Malcolm","sceneSeasonNumber":-1},{"title":"Malcolm S2","sceneSeasonNumber":2}]`},
	} {
		raw := `{"alternateTitles":` + m.alts + `}`
		if _, err := st.DB.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,path,series_type,raw) VALUES(?,'series',?,?,'x','/data/x',?,?)`, i+1, i+1, m.title, m.stype, raw); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[int64]string{1: "Shingeki no Kyojin", 2: "", 3: ""} {
		tg, ok := TargetFor(st.DB, id, 0, nil)
		if got := strings.Join(tg.Alt, "|"); !ok || got != want {
			t.Errorf("média %d : %q, attendu %q", id, got, want)
		}
	}
}

// Recherche d'une série entière : le titre seul est demandé pour chaque saison. Avec une mémoire de recherche, la même
// requête ne part qu'une fois par indexeur ; une erreur n'est pas retenue.
func TestMemoEviteLesRequetesRepetees(t *testing.T) {
	hits := map[string]int{}
	fail := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		hits[q]++
		if q == "Panne" && fail {
			fail = false
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		fmt.Fprint(w, `<?xml version="1.0"?><rss><channel><item><title>Ma.Serie.S01.1080p</title><guid>g1</guid></item></channel></rss>`)
	}))
	defer srv.Close()
	src := feed.Source{Name: "T", Kind: "torznab", BaseURL: srv.URL, APIPath: "/api", APIKey: "k", Categories: []int{5000}}
	ctx := WithMemo(context.Background())
	for i := range 3 {
		items, err, cached := memoSearch(ctx, srv.Client(), src, "Ma Serie", "series")
		if err != nil || len(items) != 1 || cached != (i > 0) {
			t.Fatalf("passage %d : %v, %d release(s), mémoire=%v", i, err, len(items), cached)
		}
	}
	if _, err, _ := memoSearch(ctx, srv.Client(), src, "Panne", "series"); err == nil {
		t.Fatal("erreur attendue")
	}
	if _, err, cached := memoSearch(ctx, srv.Client(), src, "Panne", "series"); err != nil || cached {
		t.Fatalf("une erreur ne doit pas être retenue : %v, mémoire=%v", err, cached)
	}
	if _, _, cached := memoSearch(context.Background(), srv.Client(), src, "Ma Serie", "series"); cached {
		t.Fatal("sans mémoire, la requête repart")
	}
	if hits["Ma Serie"] != 2 || hits["Panne"] != 2 {
		t.Fatalf("requêtes envoyées : %v", hits)
	}
}
