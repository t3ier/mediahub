package decide

import (
	"testing"

	"mediahub/internal/decision"
	"mediahub/internal/feed"
	"mediahub/internal/match"
)

// Un titre alternatif propre à une saison (« Titre S2 », « Titre Rising ») désigne cette saison : le numéro qui le suit
// se compte dans cette saison, et non en saison 1.
func TestTitreAlternatifDeSaison(t *testing.T) {
	p, err := decision.ParseProfile([]byte(`{"id":1,"items":[{"quality":{"id":3,"name":"WEBDL-1080p","resolution":1080},"allowed":true},{"quality":{"id":4,"name":"HDTV-1080p","resolution":1080},"allowed":true}]}`))
	if err != nil {
		t.Fatal(err)
	}
	eng, err := decision.NewEngine(nil)
	if err != nil {
		t.Fatal(err)
	}
	var lib match.Library
	if err := lib.AddSeries([]byte(`{"id":7,"title":"Mon Anime","cleanTitle":"monanime","year":2000,"qualityProfileId":1,"runtime":24,"seriesType":"anime","alternateTitles":[
		{"title":"Titre Japonais","sceneSeasonNumber":-1},{"title":"Titre Japonais S2","sceneSeasonNumber":2},{"title":"Titre Japonais Rising","sceneSeasonNumber":3}]}`)); err != nil {
		t.Fatal(err)
	}
	count := map[int]int{1: 25, 2: 12, 3: 22} // épisodes par saison, numérotés de 1 à n
	e := &Env{Lib: &lib, Sonarr: &App{Profiles: map[int]*decision.Profile{1: p}, Engine: eng,
		QualityN: map[string]int{"WEBDL-1080p": 3, "HDTV-1080p": 4}, QualityI: map[int]string{3: "WEBDL-1080p", 4: "HDTV-1080p"}},
		Episodes: func(_, season int, nums []int) (out []EpisodeRef) {
			for _, n := range nums {
				if n >= 1 && n <= count[season] {
					out = append(out, EpisodeRef{Title: "x", Runtime: 24})
				}
			}
			return
		},
		Seasons: func(int) map[int][]EpisodeRef {
			out := map[int][]EpisodeRef{}
			for s, n := range count {
				for i := 0; i < n; i++ {
					out[s] = append(out[s], EpisodeRef{Title: "x", Runtime: 24, AirDate: "2001-01-01"})
				}
			}
			return out
		},
		Absolute: func(_ int, abs []int) (int, []int, bool) { // absolus : 1 à 25, 26 à 37, 38 à 59
			if len(abs) != 1 {
				return 0, nil, false
			}
			switch a := abs[0]; {
			case a >= 1 && a <= 25:
				return 1, []int{a}, true
			case a <= 37:
				return 2, []int{a - 25}, a > 25
			case a <= 59:
				return 3, []int{a - 37}, true
			}
			return 0, nil, false
		}}
	for _, c := range []struct {
		title           string
		season, episode int
	}{
		{"[Grp] Titre Japonais S2 - 05 [1080p]", 2, 5},
		{"[Grp] Titre Japonais Rising - 05 [1080p]", 3, 5},
		{"[Grp] Mon Anime Rising - 05 [1080p]", 3, 5},
		{"Titre.Japonais.Rising.S01E05.1080p.WEB-DL.x264-GRP", 3, 5},
		{"Titre.Japonais.Rising.2013.S03E05.1080p.WEB-DL.x264-GRP", 3, 5},
		{"[Grp] Titre Japonais - 05 [1080p]", 1, 5},        // titre de toute la série : numéro absolu
		{"[Grp] Titre Japonais - 30 [1080p]", 2, 5},        // absolu 30 : cinquième de la saison 2
		{"[Grp] Titre Japonais Rising - 45 [1080p]", 3, 8}, // vrai numéro absolu sous le nom de la saison
	} {
		r := e.DecideSeries(feed.Item{Title: c.title, Size: 300 << 20})
		if r == nil || r.Season != c.season || len(r.Episodes) != 1 || r.Episodes[0] != c.episode || !r.Approved() {
			t.Errorf("%s : %+v", c.title, r)
		}
	}
}
