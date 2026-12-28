package decision

import "testing"

func TestScoreGap(t *testing.T) {
	p, err := ParseProfile([]byte(`{"id":1,"cutoff":7,"cutoffFormatScore":10000,"minUpgradeFormatScore":100,"upgradeAllowed":true,"mhQualityMode":"definition","mhDownGap":500,"mhUpGap":-400,"mhFloor":720,
		"items":[{"quality":{"id":8,"name":"WEBDL-480p","resolution":480},"allowed":true},{"quality":{"id":5,"name":"WEBDL-720p","resolution":720},"allowed":true},{"quality":{"id":3,"name":"WEBDL-1080p","resolution":1080},"allowed":true},{"quality":{"id":7,"name":"Bluray-1080p","resolution":1080},"allowed":true}]}`))
	if err != nil {
		t.Fatal(err)
	}
	sd, hd, web, bluray := QualityModel{ID: 8}, QualityModel{ID: 5}, QualityModel{ID: 3}, QualityModel{ID: 7}
	for _, c := range []struct {
		nom       string
		cur       QualityModel
		curScore  int
		next      QualityModel
		nextScore int
		ok        bool
	}{
		{"petit gain, définition inférieure", web, 1000, hd, 1300, false},
		{"grand gain, définition inférieure", web, 1000, hd, 1500, true},
		{"petite baisse, définition supérieure", hd, 1000, web, 900, true},
		{"grande baisse, définition supérieure", hd, 1000, web, 500, false},
		{"même définition, autre source, gain suffisant", bluray, 1000, web, 1100, true},
		{"même définition, meilleure source, score égal", web, 1000, bluray, 1000, false},
		{"même définition, gain trop faible", bluray, 1000, web, 1050, false},
		{"sortir du SD malgré des points en moins", sd, 3800, web, 2000, true},
		{"sortir du SD en perdant presque tout : non", sd, 3800, web, 250, false},
		{"jamais de SD à la place de HD", web, 1000, sd, 3000, false},
	} {
		if got := p.gapUpgrade(Settings{}, c.cur, c.curScore, c.next, c.nextScore); (got == RejectNone) != c.ok {
			t.Errorf("%s : %v", c.nom, got)
		}
	}
}
