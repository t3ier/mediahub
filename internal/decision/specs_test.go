package decision

import (
	"strings"
	"testing"
)

func f64(v float64) *float64 { return &v }

func TestSonarrSize(t *testing.T) {
	q := QualitySize{Min: f64(4), Max: f64(130)} // Mo par minute
	const mb = 1024 * 1024
	cases := []struct {
		name     string
		size     int64
		special  bool
		runtimes []int
		series   int
		want     string
	}{
		{"dans les limites", 1000 * mb, false, []int{45}, 45, ""},
		{"trop petit", 100 * mb, false, []int{45}, 45, RejBelowMinimumSize},
		{"trop gros", 7000 * mb, false, []int{45}, 45, RejAboveMaximumSize},
		{"taille inconnue acceptée", 0, false, []int{45}, 45, ""},
		{"spécial accepté", 1, true, []int{45}, 45, ""},
		{"durée inconnue rejetée", 1000 * mb, false, []int{0}, 0, RejUnknownRuntime},
		{"repli sur la durée de la série", 1000 * mb, false, []int{0}, 45, ""},
		{"somme des épisodes (pack)", 20000 * mb, false, []int{45, 45, 45, 45}, 45, ""},
		{"limite basse inclusive", 4 * 45 * mb, false, []int{45}, 45, ""},
	}
	for _, c := range cases {
		got := ""
		if r := SonarrSize(c.size, c.special, c.series, c.runtimes, q); r != nil {
			got = r.Code
		}
		if got != c.want {
			t.Errorf("%s: %q, attendu %q", c.name, got, c.want)
		}
	}
	// maximum 0 ou absent = illimité
	if SonarrSize(1<<40, false, 45, []int{45}, QualitySize{Min: f64(1), Max: f64(0)}) != nil {
		t.Error("max 0 doit être illimité")
	}
	if SonarrSize(1<<40, false, 45, []int{45}, QualitySize{}) != nil {
		t.Error("sans limites, tout est accepté")
	}
}

func TestRadarrSize(t *testing.T) {
	const mb = 1024 * 1024
	q := QualitySize{Min: f64(0), Max: f64(100)}
	if r := RadarrSize(5000*mb, 0, "X", q); r != nil { // 110 min x 100 Mo = 11000 Mo
		t.Errorf("durée par défaut 110 min: %v", r)
	}
	if r := RadarrSize(12000*mb, 100, "X", q); r == nil || r.Code != RejAboveMaximumSize {
		t.Errorf("trop gros attendu: %v", r)
	}
	if r := RadarrSize(1, 100, "X", QualitySize{Min: f64(1)}); r == nil || r.Code != RejBelowMinimumSize {
		t.Errorf("trop petit attendu: %v", r)
	}
	if RadarrSize(0, 100, "X", q) != nil {
		t.Error("taille inconnue acceptée")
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
		{"score égal", []DiskFile{{Quality: w720, Formats: []int{44}}}, w720, []int{44}, RejDiskScore},
		{"qualité inférieure", []DiskFile{{Quality: w720}}, sd, nil, RejDiskHigherPreference},
		{"cutoff de score", []DiskFile{{Quality: bd, Formats: []int{46}}}, bd, []int{46, 44}, RejDiskCutoffMet},
	}
	for _, c := range cases {
		got := ""
		if r := p.CheckDiskUpgrade(s, c.files, c.next, c.nf, name); r != nil {
			got = r.Code
		}
		if got != c.want {
			t.Errorf("%s: %q, attendu %q", c.name, got, c.want)
		}
	}
	noUp := mustProfile(t, func(m map[string]any) { m["upgradeAllowed"] = false })
	if r := noUp.CheckDiskUpgrade(s, []DiskFile{{Quality: sd}}, w720, nil, name); r == nil {
		t.Error("sans upgrade autorisé, une qualité meilleure doit être rejetée")
	}
}
