package parser

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"sort"
	"testing"
)

// episodeOracleRow : champs d'analyse d'épisode renvoyés par l'API /parse de Sonarr 4.0.20.3014.
type episodeOracleRow struct {
	App                      string  `json:"app"`
	Title                    string  `json:"title"`
	Parsed                   bool    `json:"parsed"`
	SeriesTitle              *string `json:"seriesTitle"`
	SeasonNumber             *int    `json:"seasonNumber"`
	EpisodeNumbers           []int   `json:"episodeNumbers"`
	AbsoluteEpisodeNumbers   []int   `json:"absoluteEpisodeNumbers"`
	FullSeason               bool    `json:"fullSeason"`
	IsPartialSeason          bool    `json:"isPartialSeason"`
	IsMultiSeason            bool    `json:"isMultiSeason"`
	IsSeasonExtra            bool    `json:"isSeasonExtra"`
	Special                  bool    `json:"special"`
	AirDate                  *string `json:"airDate"`
	IsDaily                  bool    `json:"isDaily"`
	IsAbsoluteNumbering      bool    `json:"isAbsoluteNumbering"`
	IsPossibleSpecialEpisode bool    `json:"isPossibleSpecialEpisode"`
	ReleaseTokens            *string `json:"releaseTokens"`
	SimpleReleaseTitle       *string `json:"simpleReleaseTitle"`
}

func readEpisodeOracle(t *testing.T) []episodeOracleRow {
	f, err := os.Open(oraclePath)
	if err != nil {
		t.Skipf("oracle privé absent (%v)", err)
	}
	defer f.Close()
	var rows []episodeOracleRow
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var r episodeOracleRow
		if json.Unmarshal(sc.Bytes(), &r) == nil && r.Title != "" && r.App == "sonarr" && r.Parsed {
			rows = append(rows, r)
		}
	}
	return rows
}

func strOr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func nonNil(a []int) []int {
	if a == nil {
		return []int{}
	}
	return a
}

// TestOracleEpisode compare ParseEpisode (port de Parser.ParseTitle) à l'API /parse de Sonarr.
func TestOracleEpisode(t *testing.T) {
	rows := readEpisodeOracle(t)
	if len(rows) == 0 {
		t.Skip("aucun titre sonarr analysé dans l'oracle")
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
		e := ParseEpisode(r.Title)
		if e == nil {
			check("reconnu", r.Title, false, "analysé", "nil")
			continue
		}
		check("reconnu", r.Title, true, nil, nil)
		check("seriesTitle", r.Title, e.SeriesTitle == strOr(r.SeriesTitle), strOr(r.SeriesTitle), e.SeriesTitle)
		sn := 0
		if r.SeasonNumber != nil {
			sn = *r.SeasonNumber
		}
		check("seasonNumber", r.Title, e.SeasonNumber == sn, sn, e.SeasonNumber)
		check("episodeNumbers", r.Title, reflect.DeepEqual(e.EpisodeNumbers, nonNil(r.EpisodeNumbers)), r.EpisodeNumbers, e.EpisodeNumbers)
		check("absoluteEpisodeNumbers", r.Title, reflect.DeepEqual(e.AbsoluteEpisodeNumbers, nonNil(r.AbsoluteEpisodeNumbers)), r.AbsoluteEpisodeNumbers, e.AbsoluteEpisodeNumbers)
		check("fullSeason", r.Title, e.FullSeason == r.FullSeason, r.FullSeason, e.FullSeason)
		check("isPartialSeason", r.Title, e.IsPartialSeason == r.IsPartialSeason, r.IsPartialSeason, e.IsPartialSeason)
		check("isMultiSeason", r.Title, e.IsMultiSeason == r.IsMultiSeason, r.IsMultiSeason, e.IsMultiSeason)
		check("isSeasonExtra", r.Title, e.IsSeasonExtra == r.IsSeasonExtra, r.IsSeasonExtra, e.IsSeasonExtra)
		check("special", r.Title, e.Special == r.Special, r.Special, e.Special)
		check("airDate", r.Title, e.AirDate == strOr(r.AirDate), strOr(r.AirDate), e.AirDate)
		check("isDaily", r.Title, e.IsDaily == r.IsDaily, r.IsDaily, e.IsDaily)
		check("isAbsoluteNumbering", r.Title, e.IsAbsoluteNumbering == r.IsAbsoluteNumbering, r.IsAbsoluteNumbering, e.IsAbsoluteNumbering)
		check("isPossibleSpecialEpisode", r.Title, e.IsPossibleSpecialEpisode == r.IsPossibleSpecialEpisode, r.IsPossibleSpecialEpisode, e.IsPossibleSpecialEpisode)
		check("releaseTokens", r.Title, e.ReleaseTokens == strOr(r.ReleaseTokens), strOr(r.ReleaseTokens), e.ReleaseTokens)
		if r.SimpleReleaseTitle != nil { // Sonarr n'expose pas ce champ : comparé seulement s'il est présent
			check("simpleReleaseTitle", r.Title, e.SimpleReleaseTitle == *r.SimpleReleaseTitle, *r.SimpleReleaseTitle, e.SimpleReleaseTitle)
		}
	}
	sort.Strings(names)
	bad := 0
	for _, n := range names {
		t.Logf("episode %-26s %d/%d (%.2f%%)", n, ok[n], len(rows), pct(ok[n], len(rows)))
		if ok[n] != len(rows) {
			bad++
			t.Errorf("%s : %d/%d identiques", n, ok[n], len(rows))
		}
	}
	_ = fmt.Sprint(bad)
}
