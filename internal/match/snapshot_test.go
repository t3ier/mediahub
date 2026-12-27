package match

import (
	"bufio"
	"encoding/json"
	"os"
	"testing"

	"mediahub/internal/parser"
)

const priv = "../../testdata/private/"

func loadLibrary(t *testing.T) *Library {
	t.Helper()
	var lib Library
	for _, f := range []struct {
		file string
		add  func([]byte) error
	}{{"export/sonarr/series.json", lib.AddSeries}, {"export/radarr/movie.json", lib.AddMovie}} {
		b, err := os.ReadFile(priv + f.file)
		if err != nil {
			t.Skipf("export privé absent (%v)", err)
		}
		var rows []json.RawMessage
		if err := json.Unmarshal(b, &rows); err != nil {
			t.Fatal(err)
		}
		for _, r := range rows {
			if err := f.add(r); err != nil {
				t.Fatal(err)
			}
		}
	}
	return &lib
}

type snapRow struct {
	App          string          `json:"app"`
	Title        string          `json:"title"`
	MappedSeries *int            `json:"mappedSeriesId"`
	MappedMovie  *int            `json:"mappedMovieId"`
	Rejections   []string        `json:"rejections"`
	ImdbID       json.RawMessage `json:"imdbId"`
	TmdbID       int             `json:"tmdbId"`
}

func snapshot(t *testing.T) []snapRow {
	f, err := os.Open(priv + "rss-snapshot.jsonl")
	if err != nil {
		t.Skipf("instantané privé absent (%v)", err)
	}
	defer f.Close()
	var rows []snapRow
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var r snapRow
		if json.Unmarshal(sc.Bytes(), &r) == nil {
			rows = append(rows, r)
		}
	}
	return rows
}

// Rattachement des releases de l'instantané : mêmes séries/films que Sonarr/Radarr (ou même « inconnu »).
func TestMatchAgainstSnapshot(t *testing.T) {
	lib := loadLibrary(t)
	var total, ok int
	for _, r := range snapshot(t) {
		var got, want int
		switch r.App {
		case "sonarr":
			if r.MappedSeries != nil {
				want = *r.MappedSeries
			}
			if info := parser.ParseEpisode(r.Title); info != nil {
				if s, _ := lib.MatchSeries(info.SeriesTitle, "", 0); s != nil {
					got = s.ID
				}
			}
		case "radarr":
			if r.MappedMovie != nil {
				want = *r.MappedMovie
			}
			if info := parser.ParseMovie(r.Title); info != nil {
				if m, _ := lib.MatchMovie(info.MovieTitles, info.Year, info.ImdbId, info.TmdbId); m != nil {
					got = m.ID
				}
			}
		}
		total++
		if got == want {
			ok++
		} else {
			t.Errorf("%s %q: obtenu %d, attendu %d (rejets: %v)", r.App, r.Title, got, want, r.Rejections)
		}
	}
	t.Logf("%d/%d rattachements identiques", ok, total)
}
