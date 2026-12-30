package decide

import (
	"testing"

	"mediahub/internal/decision"
)

// Le bonus d'indexeur compte comme un format personnalisé, pour la release comme pour le fichier en place.
func TestBonusCompte(t *testing.T) {
	p, err := decision.ParseProfile([]byte(`{"id":1,"upgradeAllowed":true,"minFormatScore":100,"cutoffFormatScore":10000,"minUpgradeFormatScore":300,"cutoff":1,"items":[{"quality":{"id":1,"name":"WEBDL-1080p","resolution":1080},"allowed":true}],"formatItems":[{"format":1,"score":2550}]}`))
	if err != nil {
		t.Fatal(err)
	}
	q := decision.QualityModel{ID: 1, Revision: decision.Revision{Version: 1}}
	for _, c := range []struct {
		score, fichier int
		refus          bool
	}{{2850, 0, false}, {2850, 300, true}, {2550, 0, true}, {2800, 0, true}, {3150, 300, false}} {
		files := diskFiles(p, []*FileRef{nil, {QualityID: 1, Version: 1, Formats: []int{1}, Bonus: c.fichier}})
		if got := p.CheckDiskUpgrade(decision.Settings{NoScoreDrop: true}, files, q, c.score, func(int) string { return "" }) != nil; got != c.refus {
			t.Errorf("%+v : refus=%v", c, got)
		}
	}
}
