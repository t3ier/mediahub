package parser

import (
	"bufio"
	"encoding/json"
	"os"
	"reflect"
	"sort"
	"testing"
)

// movieOracleRow : champs d'analyse de film renvoyés par l'API /parse de Radarr 6.4.4.10685.
type movieOracleRow struct {
	App                string   `json:"app"`
	Title              string   `json:"title"`
	Parsed             bool     `json:"parsed"`
	MovieTitles        []string `json:"movieTitles"`
	Year               int      `json:"year"`
	Edition            *string  `json:"edition"`
	ImdbID             *string  `json:"imdbId"`
	TmdbID             int      `json:"tmdbId"`
	SimpleReleaseTitle *string  `json:"simpleReleaseTitle"`
}

func readMovieOracle(t *testing.T) []movieOracleRow {
	f, err := os.Open(oraclePath)
	if err != nil {
		t.Skipf("oracle privé absent (%v)", err)
	}
	defer f.Close()
	var rows []movieOracleRow
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var r movieOracleRow
		if json.Unmarshal(sc.Bytes(), &r) == nil && r.Title != "" && r.App == "radarr" && r.Parsed {
			rows = append(rows, r)
		}
	}
	return rows
}

// TestOracleMovie compare ParseMovie (port de Parser.ParseMovieTitle) à l'API /parse de Radarr.
func TestOracleMovie(t *testing.T) {
	rows := readMovieOracle(t)
	if len(rows) == 0 {
		t.Skip("aucun titre radarr analysé dans l'oracle")
	}
	ok := map[string]int{}
	shown := map[string]int{}
	var names []string
	check := func(field, title string, equal bool, want, got any) {
		if _, seen := ok[field]; !seen {
			ok[field] = 0
			names = append(names, field)
		}
		if equal {
			ok[field]++
		} else if shown[field] < 6 {
			shown[field]++
			t.Logf("%s %q\n   attendu %v obtenu %v", field, title, want, got)
		}
	}
	for _, r := range rows {
		m := ParseMovie(r.Title)
		if m == nil {
			check("reconnu", r.Title, false, "analysé", "nil")
			continue
		}
		check("reconnu", r.Title, true, nil, nil)
		want := r.MovieTitles
		if want == nil {
			want = []string{}
		}
		check("movieTitles", r.Title, reflect.DeepEqual(m.MovieTitles, want), want, m.MovieTitles)
		check("year", r.Title, m.Year == r.Year, r.Year, m.Year)
		check("edition", r.Title, m.Edition == strOr(r.Edition), strOr(r.Edition), m.Edition)
		check("imdbId", r.Title, m.ImdbId == strOr(r.ImdbID), strOr(r.ImdbID), m.ImdbId)
		check("tmdbId", r.Title, m.TmdbId == r.TmdbID, r.TmdbID, m.TmdbId)
		check("simpleReleaseTitle", r.Title, m.SimpleReleaseTitle == strOr(r.SimpleReleaseTitle), strOr(r.SimpleReleaseTitle), m.SimpleReleaseTitle)
	}
	sort.Strings(names)
	for _, n := range names {
		t.Logf("film %-20s %d/%d (%.2f%%)", n, ok[n], len(rows), pct(ok[n], len(rows)))
		if ok[n] != len(rows) {
			t.Errorf("%s : %d/%d identiques", n, ok[n], len(rows))
		}
	}
}
