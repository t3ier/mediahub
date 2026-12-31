package decide

import (
	"testing"

	"mediahub/internal/decision"
	"mediahub/internal/feed"
	"mediahub/internal/match"
)

// Un anime long est souvent publié « S01E1173 » : un numéro absolu, rangé dans une saison bien plus loin. La décision
// le lit comme l'import le fait déjà ; une série ordinaire ou un épisode qui existe en saison 1 ne changent pas.
func TestAbsoluSousSaisonUn(t *testing.T) {
	p, err := decision.ParseProfile([]byte(`{"id":1,"items":[{"quality":{"id":3,"name":"WEBDL-1080p","resolution":1080},"allowed":true}]}`))
	if err != nil {
		t.Fatal(err)
	}
	eng, err := decision.NewEngine(nil)
	if err != nil {
		t.Fatal(err)
	}
	var lib match.Library
	for _, raw := range []string{`{"id":7,"title":"Mon Anime","cleanTitle":"monanime","qualityProfileId":1,"runtime":24,"seriesType":"anime"}`,
		`{"id":8,"title":"Ma Serie","cleanTitle":"maserie","qualityProfileId":1,"runtime":24}`} {
		if err := lib.AddSeries([]byte(raw)); err != nil {
			t.Fatal(err)
		}
	}
	// saison 1 : épisodes 1 à 61 ; saison 23 : épisodes 1156 à 1180 (numéros absolus identiques)
	known := func(season, n int) bool {
		return season == 1 && n >= 1 && n <= 61 || season == 23 && n >= 1156 && n <= 1180
	}
	e := &Env{Lib: &lib, Sonarr: &App{Profiles: map[int]*decision.Profile{1: p}, Engine: eng,
		QualityN: map[string]int{"WEBDL-1080p": 3}, QualityI: map[int]string{3: "WEBDL-1080p"}},
		Episodes: func(_, season int, nums []int) (out []EpisodeRef) {
			for _, n := range nums {
				if known(season, n) {
					out = append(out, EpisodeRef{Title: "x", Runtime: 24})
				}
			}
			return
		},
		Absolute: func(_ int, abs []int) (int, []int, bool) {
			season := 0
			for _, a := range abs {
				s := 1
				if a >= 1156 {
					s = 23
				}
				if !known(s, a) || season != 0 && s != season {
					return 0, nil, false
				}
				season = s
			}
			return season, abs, true
		}}
	for _, c := range []struct {
		title    string
		season   int
		episode  int
		approved bool
	}{
		{"Mon Anime S01E1173 VOSTFR 1080p WEB-DL x264-GRP", 23, 1173, true},
		{"Mon.Anime.1173.VOSTFR.1080p.WEB-DL.x264-GRP", 23, 1173, true}, // sans marque de saison : lu « S11E73 »
		{"Mon Anime S01E05 VOSTFR 1080p WEB-DL x264-GRP", 1, 5, true},
		{"Mon Anime S01E2000 VOSTFR 1080p WEB-DL x264-GRP", 1, 2000, false},
		{"Ma Serie S01E1173 VOSTFR 1080p WEB-DL x264-GRP", 1, 1173, false},
	} {
		r := e.DecideSeries(feed.Item{Title: c.title, Size: 300 << 20})
		if r == nil || r.Season != c.season || len(r.Episodes) != 1 || r.Episodes[0] != c.episode || r.Approved() != c.approved {
			t.Errorf("%s : %+v", c.title, r)
		}
	}
}
