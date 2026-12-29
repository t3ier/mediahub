package search

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"mediahub/internal/decide"
	"mediahub/internal/feed"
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
	if strings.Join(got, "|") != "Cyberpunk Edge 2020|Cyberpunk: Edge 2020" {
		t.Errorf("termes : %q", got)
	}
}
