package decide

import (
	"reflect"
	"testing"

	"mediahub/internal/parser"
)

func TestMultiSeasonTitles(t *testing.T) {
	for _, c := range []struct {
		title   string
		seasons []int
		all, ok bool
	}{
		{"Ma.Serie.S01-S04.MULTi.1080p.WEB-DL-GRP", []int{1, 2, 3, 4}, false, true},
		{"Ma Serie S01 S02 S03 FRENCH 1080p WEB", []int{1, 2, 3}, false, true},
		{"Ma.Serie.S01.a.S05.MULTi.1080p.BluRay.x264-GRP", []int{1, 2, 3, 4, 5}, false, true},
		{"Ma.Serie.INTEGRALE.S01.S05.FRENCH.1080p.WEB.H264-GRP", []int{1, 2, 3, 4, 5}, false, true},
		{"Ma Serie (2020) Integrale S01-S03 MULTI 1080p", []int{1, 2, 3}, false, true},
		{"Ma Serie Saison 1 à 4 VOSTFR 1080p", []int{1, 2, 3, 4}, false, true},
		{"Ma.Serie.Saison.1-3.FRENCH.720p", []int{1, 2, 3}, false, true},
		{"Ma.Serie.S01-05.COMPLETE.1080p.WEB", []int{1, 2, 3, 4, 5}, false, true},
		{"Ma.Serie.Integrale.MULTi.1080p.BluRay.x264-GRP", nil, true, true},
		{"Ma.Serie.The.Complete.Series.1080p.BluRay-GRP", nil, true, true},
		{"Ma.Serie.COMPLETE.1080p.BluRay.x264-GRP", nil, true, true},
		// packs de saison et épisodes ordinaires : inchangés
		{"Ma.Serie.S01.1080p.WEB-DL-GRP", nil, false, false},
		{"Ma.Serie.S01.COMPLETE.1080p.WEB-DL-GRP", nil, false, false},
		{"Ma.Serie.S01E02.1080p.WEB-DL-GRP", nil, false, false},
		{"Ma.Serie.S01E01-E04.1080p.WEB-DL-GRP", nil, false, false},
		{"Ma.Serie.S02E05.COMPLETE.1080p.WEB-DL-GRP", nil, false, false},
		{"[Groupe] Ma Serie S2 - 05 [1080p]", nil, false, false},
		{"[Groupe] Ma Serie - 12 [1080p]", nil, false, false},
		{"Ma.Serie.2x05.FRENCH.720p", nil, false, false},
	} {
		seasons, all, norm, ok := multiSeason(c.title)
		if ok != c.ok || all != c.all || !reflect.DeepEqual(seasons, c.seasons) {
			t.Errorf("%q : saisons=%v tout=%v ok=%v, attendu %v %v %v", c.title, seasons, all, ok, c.seasons, c.all, c.ok)
			continue
		}
		if !ok {
			continue
		}
		info := parser.ParseEpisode(norm)
		if info == nil || parser.NormalizeEpisodeTitle(info.SeriesTitle) != parser.NormalizeEpisodeTitle("Ma Serie") && info.SeriesTitle != "Ma Serie (2020)" {
			t.Errorf("%q : titre réécrit %q illisible (%+v)", c.title, norm, info)
		}
	}
}
