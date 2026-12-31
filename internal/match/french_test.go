package match

import "testing"

// Une release au titre français est rattachée à la série, sans prendre le pas sur une série qui porte ce titre.
func TestTitreFrancais(t *testing.T) {
	var l Library
	for _, raw := range []string{`{"id":1,"title":"Attack on Titan","cleanTitle":"attackontitan","year":2013,"titleFR":"L'Attaque des Titans"}`,
		`{"id":2,"title":"Autre","cleanTitle":"autre","titleFR":"Silo"}`, `{"id":3,"title":"Silo","cleanTitle":"silo"}`} {
		if err := l.AddSeries([]byte(raw)); err != nil {
			t.Fatal(err)
		}
	}
	for title, want := range map[string]int{"L Attaque des Titans": 1, "L'Attaque des Titans 2013": 1, "Attack on Titan": 1, "Silo": 3} {
		if s, _ := l.MatchSeries(title, "", 0); s == nil || s.ID != want {
			t.Errorf("%q : %+v", title, s)
		}
	}
	if s, _ := l.MatchSeries("L'Attaque des Titans 1999", "", 0); s != nil {
		t.Error("autre année")
	}
}
