package parser

import (
	"encoding/json"
	"os"
	"testing"
)

func TestCleanTitlesSynthetic(t *testing.T) {
	cases := []struct{ in, series, movie string }{
		{"The Daily Show", "thedailyshow", "thedailyshow"}, // l'article initial est conservé
		{"Show of the Year", "showyear", "showyear"},
		{"Law & Order: SVU", "lawordersvu", "lawordersvu"},
		{"Les Misérables", "lesmiserables", "lesmiserables"},
		{"3% Club", "3percentclub", "3club"},
		{"2012", "2012", "2012"},
		{"Ça", "ca", "ca"},
	}
	for _, c := range cases {
		if got := CleanSeriesTitle(c.in); got != c.series {
			t.Errorf("série %q: %q, attendu %q", c.in, got, c.series)
		}
		if got := CleanMovieTitle(c.in); got != c.movie {
			t.Errorf("film %q: %q, attendu %q", c.in, got, c.movie)
		}
	}
}

// Les champs cleanTitle des séries et films de l'instance servent d'oracle (données privées).
func TestCleanTitlesAgainstLibrary(t *testing.T) {
	check := func(file string, clean func(string) string, strictPct int) {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Skipf("export privé absent (%v)", err)
		}
		var rows []struct {
			Title      string `json:"title"`
			Original   string `json:"originalTitle"`
			CleanTitle string `json:"cleanTitle"`
			Alternate  []struct {
				Title string `json:"title"`
			} `json:"alternateTitles"`
		}
		if err := json.Unmarshal(b, &rows); err != nil {
			t.Fatal(err)
		}
		bad := 0
		for _, r := range rows {
			// Radarr nettoie le titre anglais (absent de l'export si le titre affiché est localisé) :
			// une ligne est conforme si le titre, le titre original ou un titre alternatif donne le cleanTitle.
			cands := []string{r.Title, r.Original}
			for _, a := range r.Alternate {
				cands = append(cands, a.Title)
			}
			ok := false
			for _, c := range cands {
				if c != "" && clean(c) == r.CleanTitle {
					ok = true
					break
				}
			}
			if !ok {
				bad++
				if bad <= 5 {
					t.Logf("sans correspondance: %q (attendu %q)", r.Title, r.CleanTitle)
				}
			}
		}
		if bad*100 > len(rows)*strictPct {
			t.Errorf("%s: %d écarts sur %d", file, bad, len(rows))
		}
		t.Logf("%s: %d titres, %d écarts", file, len(rows), bad)
	}
	check("../../testdata/private/export/sonarr/series.json", CleanSeriesTitle, 0)
	check("../../testdata/private/export/radarr/movie.json", CleanMovieTitle, 20) // ~18 % : titre anglais absent de l'export (titres affichés en français) ; le rattachement utilise le cleanTitle stocké
}
