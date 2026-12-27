package decision

import (
	"fmt"
	"testing"
)

const modeProfile = `{"id":1,"name":"VF","cutoff":7,"cutoffFormatScore":10000,"minUpgradeFormatScore":100,"upgradeAllowed":true,"mhQualityMode":"%s",
"items":[{"quality":{"id":5,"resolution":720,"source":"webdl"},"allowed":true},{"quality":{"id":3,"resolution":1080,"source":"webdl"},"allowed":true},
{"quality":{"id":7,"resolution":1080,"source":"bluray"},"allowed":true}],"formatItems":[{"format":1,"score":600},{"format":2,"score":3800},{"format":3,"score":650}]}`

func TestModeDefinition(t *testing.T) {
	parse := func(mode string) *Profile {
		p, err := ParseProfile([]byte(fmt.Sprintf(modeProfile, mode)))
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	s := Settings{NoScoreDrop: true, PreferPropers: true}
	bluray, web, hd := QualityModel{ID: 7}, QualityModel{ID: 3}, QualityModel{ID: 5}
	repack := QualityModel{ID: 3, Revision: Revision{Version: 2}}
	for _, c := range []struct {
		name, mode string
		cur, next  QualityModel
		curF, newF []int
		ok         bool
	}{
		{"exact : un WEB bien noté ne remplace pas un Bluray", ModeExact, bluray, web, []int{1}, []int{2}, false},
		{"définition : il le remplace", ModeDefinition, bluray, web, []int{1}, []int{2}, true},
		{"définition : sous l'écart minimal, non", ModeDefinition, bluray, web, []int{1}, []int{3}, false},
		{"définition : jamais une définition inférieure", ModeDefinition, bluray, hd, []int{1}, []int{2}, false},
		{"définition : le REPACK d'une autre source ne compte pas", ModeDefinition, bluray, repack, []int{2}, []int{1}, false},
		{"score seul : un 720p mieux noté remplace", ModeScore, bluray, hd, []int{1}, []int{2}, true},
	} {
		got := parse(c.mode).IsUpgradable(s, c.cur, c.curF, c.next, c.newF)
		if (got == RejectNone) != c.ok {
			t.Errorf("%s : %v", c.name, got)
		}
	}
}
