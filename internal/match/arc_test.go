package match

import (
	"reflect"
	"testing"
)

func TestArc(t *testing.T) {
	var l Library
	if err := l.AddSeries([]byte(`{"id":1,"title":"Bleach","alternateTitles":[{"title":"Bleach - Sennen Kessen-hen","sceneSeasonNumber":17},{"title":"Bleach: Thousand-Year Blood War","sceneSeasonNumber":17},{"title":"Bleach S2","sceneSeasonNumber":2},{"title":"Bleach (TV)","sceneSeasonNumber":1}]}`)); err != nil {
		t.Fatal(err)
	}
	arcs := l.Series[0].Arcs
	for title, want := range map[string]int{
		"[lost108] BLEACH - Sennen Kessen-hen - 48 - VOSTFR":       17,
		"Bleach - 011 Thousand Year Blood War (1080p)":             0, // mots de l'arc après le numéro :
		"[ZigZag] BLEACH: Thousand-Year Blood War S02E01 [1080p]":  17,
		"[ZigZag] BLEACH S03 [1080p DSNP WEB-DL]":                  0,
		"Bleach S17E41 MULTi (VF, Bleach Thousand Year Blood War)": 17,
		"Bleach S2 - 05": 0,
	} {
		if title == "Bleach - 011 Thousand Year Blood War (1080p)" {
			want = 17 // « thousand year blood war » y est bien, où qu'il soit
		}
		if got := ArcSeason(arcs, title); got != want {
			t.Errorf("%s : saison %d, voulu %d", title, got, want)
		}
	}
	air := []string{"2022-10-11", "2022-10-18", "2023-07-08", "2023-07-15"} // deux parties de deux épisodes
	for _, c := range []struct {
		season   int
		eps, abs []int
		want     []int
	}{
		{17, []int{3}, nil, []int{3}},
		{0, nil, []int{4}, []int{4}},
		{1, []int{2}, nil, []int{2}},
		{2, []int{1}, nil, []int{3}},
		{2, []int{3}, nil, nil},  // la partie 2 n'a que deux épisodes
		{3, []int{1}, nil, nil},  // pas de partie 3
		{2, nil, nil, nil},       // pack d'une partie : non exprimable
		{0, nil, []int{40}, nil}, // hors de l'arc
	} {
		got, ok := ArcNumbers(17, c.season, c.eps, c.abs, air)
		if ok != (c.want != nil) || (ok && !reflect.DeepEqual(got, c.want)) {
			t.Errorf("%+v : %v %v", c, got, ok)
		}
	}
}
