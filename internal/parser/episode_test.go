package parser

import (
	"reflect"
	"testing"
)

// Cas synthétiques (sans données privées) pour la CI.
func TestParseEpisodeSynthetic(t *testing.T) {
	cases := []struct {
		title    string
		series   string
		season   int
		episodes []int
		abs      []int
		full     bool
		airDate  string
		tokens   string
	}{
		{"Some.Show.S01E02.1080p.WEB-DL.x264-GRP", "Some Show", 1, []int{2}, []int{}, false, "", ".1080p.WEB-DL.x264-GRP"},
		{"Some.Show.S02E03E04.720p.HDTV-GRP", "Some Show", 2, []int{3, 4}, []int{}, false, "", ".720p.HDTV-GRP"},
		{"Some Show S03 1080p BluRay x264-GRP", "Some Show", 3, []int{}, []int{}, true, "", " 1080p BluRay x264-GRP"},
		{"[Group] Some Anime - 012 [1080p]", "Some Anime", 0, []int{}, []int{12}, false, "", " [1080p]"},
		{"Daily.Show.2020.05.14.720p.HDTV-GRP", "Daily Show", 0, []int{}, []int{}, false, "2020-05-14", ".720p.HDTV-GRP"},
	}
	for _, c := range cases {
		e := ParseEpisode(c.title)
		if e == nil {
			t.Errorf("%q : non reconnu", c.title)
			continue
		}
		if e.SeriesTitle != c.series || e.SeasonNumber != c.season || !reflect.DeepEqual(e.EpisodeNumbers, c.episodes) ||
			!reflect.DeepEqual(e.AbsoluteEpisodeNumbers, c.abs) || e.FullSeason != c.full || e.AirDate != c.airDate ||
			e.ReleaseTokens != c.tokens {
			t.Errorf("%q : obtenu %+v", c.title, *e)
		}
	}
	if e := ParseEpisode("Daily.Show.2020.05.14.720p.HDTV-GRP"); e == nil || !e.IsDaily {
		t.Error("épisode quotidien attendu")
	}
	if e := ParseEpisode("[Group] Some Anime - 012 [1080p]"); e == nil || !e.IsAbsoluteNumbering {
		t.Error("numérotation absolue attendue")
	}
	if ParseEpisode("d41d8cd98f00b204e9800998ecf8427e") != nil {
		t.Error("un titre haché doit être rejeté")
	}
	if got := ReleaseTokens("Some.Show.S01E02.MULTi.1080p-GRP"); got != ".MULTi.1080p-GRP" {
		t.Errorf("ReleaseTokens = %q", got)
	}
}

func TestParseMovieSynthetic(t *testing.T) {
	m := ParseMovie("Some.Movie.2013.MULTi.1080p.BluRay.x264-GRP")
	if m == nil || len(m.MovieTitles) == 0 || m.MovieTitles[0] != "Some Movie" || m.Year != 2013 || m.SimpleReleaseTitle != "A.Movie.2013.MULTi.1080p.BluRay.x264-GRP" {
		t.Fatalf("obtenu %+v", m)
	}
	m = ParseMovie("Blade.Runner.1982.Final.Cut.1080p.BluRay-GRP")
	if m == nil || m.Year != 1982 || m.Edition != "Final Cut" {
		t.Fatalf("édition : obtenu %+v", m)
	}
	m = ParseMovie("Film.2020.tt1234567.tmdbid-4242.1080p-GRP")
	if m == nil || m.ImdbId != "tt1234567" || m.TmdbId != 4242 {
		t.Fatalf("identifiants : obtenu %+v", m)
	}
	if ParseMovie("---") != nil {
		t.Error("titre sans caractère alphanumérique rejeté attendu")
	}
}
