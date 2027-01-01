package tmdb

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// serie : un faux TMDB avec une saison 1 de n épisodes (identifiants 1 à n), un spécial (100) et ces groupes.
func serie(t *testing.T, n int, groupes string, details map[string]string) *Client {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch p := r.URL.Path; {
		case p == "/tv/1":
			fmt.Fprintf(w, `{"seasons":[{"season_number":0,"episode_count":1},{"season_number":1,"episode_count":%d}]}`, n)
		case p == "/tv/1/season/0":
			fmt.Fprint(w, `{"episodes":[{"id":100,"episode_number":1,"name":"Récap","air_date":"2024-11-29"}]}`)
		case p == "/tv/1/season/1":
			var l []string
			for i := 1; i <= n; i++ {
				l = append(l, fmt.Sprintf(`{"id":%d,"episode_number":%d,"name":"E%d","air_date":"2024-01-%02d"}`, i, i, i, i))
			}
			fmt.Fprintf(w, `{"episodes":[%s]}`, strings.Join(l, ","))
		case p == "/tv/1/episode_groups":
			fmt.Fprintf(w, `{"results":[%s]}`, groupes)
		default:
			fmt.Fprint(w, details[strings.TrimPrefix(p, "/tv/episode_group/")])
		}
	}))
	t.Cleanup(srv.Close)
	c := New("x")
	c.Base = srv.URL
	return c
}

func bloc(nom string, ordre int, ids ...int) string {
	var l []string
	for i, id := range ids {
		l = append(l, fmt.Sprintf(`{"id":%d,"order":%d}`, id, i))
	}
	return fmt.Sprintf(`{"name":%q,"order":%d,"episodes":[%s]}`, nom, ordre, strings.Join(l, ","))
}

func suite(a, b int) (out []int) {
	for ; a <= b; a++ {
		out = append(out, a)
	}
	return
}

func plan(eps []Episode) string {
	var b strings.Builder
	for _, e := range eps {
		fmt.Fprintf(&b, "%d=%d:%d ", e.ID, e.Season, e.Number)
	}
	return b.String()
}

func TestSaisons(t *testing.T) {
	ctx := context.Background()
	gr := func(b ...string) string { return `{"groups":[` + strings.Join(b, ",") + `]}` }
	// Solo Leveling : le groupe isolé « Season 1 » ne contient qu'un spécial, il n'allonge pas la saison 1
	solo := map[string]string{"s": gr(bloc("Season 1", 0, 1, 2, 3), bloc("Season 2 -Arise-", 1, 4, 5), bloc("Season 1", 2, 100))}
	eps, g, err := serie(t, 5, `{"id":"air","name":"Air Date","type":1,"episode_count":9},{"id":"s","name":"Seasons","type":6,"episode_count":6}`, solo).Saisons(ctx, 1, "")
	if err != nil || g != "s" || plan(eps) != "100=0:1 1=1:1 2=1:2 3=1:3 4=2:1 5=2:2 " {
		t.Errorf("solo : %s %s %v", g, plan(eps), err)
	}
	// le groupe qui nomme TheTVDB passe d'abord ; noms d'arcs sans numéro, spéciaux en tête, deux parties d'une même saison
	d := map[string]string{"t": gr(bloc("Specials", 0, 100), bloc("Substitute", 1, 1, 2), bloc("The Entry", 2, 3), bloc("Season 3: Part 1", 3, 4), bloc("Season 3: Part 2", 4, 5)), "s": solo["s"]}
	eps, g, _ = serie(t, 5, `{"id":"s","name":"Seasons","type":6,"episode_count":9},{"id":"t","name":"TVDB Order","type":1,"episode_count":6}`, d).Saisons(ctx, 1, "")
	if g != "t" || plan(eps) != "100=0:1 1=1:1 2=1:2 3=2:1 4=3:1 5=3:2 " {
		t.Errorf("tvdb : %s %s", g, plan(eps))
	}
	// deux groupes du même nom : le plus complet, sauf si l'autre est déjà suivi
	d = map[string]string{"a": gr(bloc("Season 1", 1, suite(1, 5)...)), "b": gr(bloc("Season 1", 1, 1, 2), bloc("Season 2", 2, 3, 4, 5))}
	two := `{"id":"a","name":"Seasons","type":6,"episode_count":5},{"id":"b","name":"seasons","type":6,"episode_count":6}`
	if _, g, _ = serie(t, 5, two, d).Saisons(ctx, 1, ""); g != "b" {
		t.Errorf("le plus complet : %s", g)
	}
	if _, g, _ = serie(t, 5, two, d).Saisons(ctx, 1, "a"); g != "a" {
		t.Errorf("groupe déjà suivi : %s", g)
	}
	// épisode plus récent que le groupe : il prolonge la dernière saison
	d = map[string]string{"s": gr(bloc("Season 1", 1, 1, 2), bloc("Season 2", 2, 3, 4))}
	if eps, _, _ = serie(t, 5, `{"id":"s","name":"Seasons","type":6}`, d).Saisons(ctx, 1, ""); !strings.HasSuffix(plan(eps), "4=2:2 5=2:3 ") {
		t.Errorf("nouvel épisode : %s", plan(eps))
	}
	// groupe plein de trous, ou aucun groupe utile : numérotation de TMDB
	d = map[string]string{"s": gr(bloc("Season 1", 1, 1), bloc("Season 2", 2, 5))}
	for _, l := range []string{`{"id":"s","name":"Seasons","type":6}`, `{"id":"x","name":"Story Arc","type":5}`, ``} {
		if eps, g, err = serie(t, 5, l, d).Saisons(ctx, 1, ""); g != "" || err != nil || !strings.HasSuffix(plan(eps), "5=1:5 ") {
			t.Errorf("%q : %s %s %v", l, g, plan(eps), err)
		}
	}
}

// Longue pause après le dernier épisode rangé : la suite est une nouvelle saison.
func TestRangerNouvelleSaison(t *testing.T) {
	base := []Episode{{ID: 1, Season: 1, Number: 1, AirDate: "2024-01-01"}, {ID: 2, Season: 1, Number: 2, AirDate: "2025-01-01"}, {ID: 3, Season: 1, Number: 3, AirDate: "2025-01-08"}}
	var d groupDetails
	d.Groups = append(d.Groups, struct {
		Name     string `json:"name"`
		Order    int    `json:"order"`
		Episodes []struct {
			ID    int `json:"id"`
			Order int `json:"order"`
		} `json:"episodes"`
	}{Name: "Season 1", Order: 1, Episodes: []struct {
		ID    int `json:"id"`
		Order int `json:"order"`
	}{{ID: 1}}})
	if out, ok := ranger(base, d); !ok || plan(out) != "1=1:1 2=2:1 3=2:2 " {
		t.Errorf("%v %s", ok, plan(out))
	}
}
