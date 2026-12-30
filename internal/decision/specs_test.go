package decision

import (
	"strings"
	"testing"
)

// Une seule limite : 2 Go par minute, sans minimum.
func TestSizes(t *testing.T) {
	const gb = 1 << 30
	for _, c := range []struct {
		name     string
		size     int64
		special  bool
		runtimes []int
		series   int
		refus    bool
	}{
		{"à la limite", 90 * gb, false, []int{45}, 45, false},
		{"au-dessus", 90*gb + 1, false, []int{45}, 45, true},
		{"minuscule", 1, false, []int{45}, 45, false},
		{"taille inconnue", 0, false, []int{45}, 45, false},
		{"spécial", 500 * gb, true, []int{45}, 45, false},
		{"durée inconnue : 45 min", 90 * gb, false, []int{0}, 0, false},
		{"durée inconnue, au-dessus", 91 * gb, false, []int{0}, 0, true},
		{"durée de la série", 50 * gb, false, []int{0}, 24, true},
		{"pack", 300 * gb, false, []int{45, 45, 45, 45}, 45, false},
	} {
		if r := SonarrSize(c.size, c.special, c.series, c.runtimes); (r != nil) != c.refus {
			t.Errorf("%s : %v", c.name, r)
		}
	}
	if r := RadarrSize(220*gb, 0, "X"); r != nil {
		t.Errorf("durée par défaut de 110 min : %v", r)
	}
	if r := RadarrSize(201*gb, 100, "X"); r == nil || r.Code != RejAboveMaximumSize {
		t.Errorf("trop gros attendu : %v", r)
	}
}

func TestQualityAndScoreRejections(t *testing.T) {
	p := mustProfile(t, func(m map[string]any) {
		m["minFormatScore"] = 100
		items := m["items"].([]any)
		items[0].(map[string]any)["allowed"] = false // SDTV (id 1) interdit
	})
	if r := p.CheckQualityAllowed(1, "SDTV"); r == nil || r.Code != RejQualityNotWanted || r.Message != "SDTV is not wanted in profile" {
		t.Errorf("qualité refusée attendue: %v", r)
	}
	if p.CheckQualityAllowed(5, "WEBDL-720p") != nil {
		t.Error("720p est autorisé")
	}
	r := p.CheckMinimumScore(-5, []string{"Not French", "NF"}, "Series")
	if r == nil || r.Message != "Custom Formats Not French, NF have score -5 below Series profile minimum 100" {
		t.Errorf("message: %v", r)
	}
	if p.CheckMinimumScore(100, nil, "Series") != nil {
		t.Error("le score égal au minimum est accepté")
	}
}

func TestCheckDiskUpgrade(t *testing.T) {
	p := mustProfile(t, nil)
	name := func(id int) string { return "Q" + strings.Repeat("x", 0) }
	s := Settings{}
	bd, w720, sd := QualityModel{ID: 7}, QualityModel{ID: 5}, QualityModel{ID: 1}
	cases := []struct {
		name  string
		files []DiskFile
		next  QualityModel
		nf    []int
		want  string
	}{
		{"aucun fichier : accepté", nil, w720, nil, ""},
		{"meilleure qualité sous le cutoff", []DiskFile{{Quality: sd}}, w720, nil, ""},
		{"cutoff de qualité atteint mais pas celui du score : upgrade par score possible", []DiskFile{{Quality: bd}}, bd, []int{44}, ""},
		{"score égal", []DiskFile{{Quality: w720, Score: p.Score([]int{44})}}, w720, []int{44}, RejDiskScore},
		{"qualité inférieure", []DiskFile{{Quality: w720}}, sd, nil, RejDiskHigherPreference},
		{"cutoff de score", []DiskFile{{Quality: bd, Score: p.Score([]int{46})}}, bd, []int{46, 44}, RejDiskCutoffMet},
	}
	for _, c := range cases {
		got := ""
		if r := p.CheckDiskUpgrade(s, c.files, c.next, p.Score(c.nf), name); r != nil {
			got = r.Code
		}
		if got != c.want {
			t.Errorf("%s: %q, attendu %q", c.name, got, c.want)
		}
	}
	noUp := mustProfile(t, func(m map[string]any) { m["upgradeAllowed"] = false })
	if r := noUp.CheckDiskUpgrade(s, []DiskFile{{Quality: sd}}, w720, 0, name); r == nil {
		t.Error("sans upgrade autorisé, une qualité meilleure doit être rejetée")
	}
}
