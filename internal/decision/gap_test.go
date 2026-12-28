package decision

import "testing"

func TestScoreGap(t *testing.T) {
	p, err := ParseProfile([]byte(`{"id":1,"cutoff":7,"cutoffFormatScore":10000,"minUpgradeFormatScore":100,"upgradeAllowed":true,"mhQualityMode":"definition","mhDownGap":500,"mhUpGap":-400,"mhFloor":720,
		"items":[{"quality":{"id":8,"name":"WEBDL-480p","resolution":480},"allowed":true},{"quality":{"id":3,"name":"WEBDL-1080p","resolution":1080},"allowed":true},{"quality":{"id":7,"name":"Bluray-1080p","resolution":1080},"allowed":true}]}`))
	if err != nil {
		t.Fatal(err)
	}
	web, bluray := QualityModel{ID: 3}, QualityModel{ID: 7}
	for _, c := range []struct {
		nom       string
		cur       QualityModel
		curScore  int
		next      QualityModel
		nextScore int
		ok        bool
	}{
		{"petit gain, source inférieure", bluray, 1000, web, 1300, false},
		{"grand gain, source inférieure", bluray, 1000, web, 1500, true},
		{"petite baisse, meilleure source", web, 1000, bluray, 900, true},
		{"grande baisse, meilleure source", web, 1000, bluray, 500, false},
		{"même qualité, gain suffisant", web, 1000, web, 1100, true},
		{"jamais de SD à la place de HD", web, 1000, QualityModel{ID: 8}, 3000, false},
		{"même qualité, gain trop faible", web, 1000, web, 1050, false},
	} {
		if got := p.gapUpgrade(Settings{}, c.cur, c.curScore, c.next, c.nextScore); (got == RejectNone) != c.ok {
			t.Errorf("%s : %v", c.nom, got)
		}
	}
}
