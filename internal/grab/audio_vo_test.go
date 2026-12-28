package grab

import (
	"slices"
	"testing"

	"mediahub/internal/mediainfo"
)

// Un anime avec français et anglais, sans japonais, ne garde pas le bonus MULTi.
func TestAudioFormatsVOJaponaise(t *testing.T) {
	ids := map[string]int{fmtMulti: 1, fmtVF: 2}
	id := func(n string) int { return ids[n] }
	if got := audioFormats([]int{1}, mediainfo.Info{AudioLanguages: "fre/eng"}, false, false, id, "jpn"); !slices.Equal(got, []int{2}) {
		t.Errorf("fr+en : %v", got)
	}
	if got := audioFormats([]int{1}, mediainfo.Info{AudioLanguages: "fre/jpn"}, false, false, id, "jpn"); !slices.Equal(got, []int{1}) {
		t.Errorf("fr+jp : %v", got)
	}
}
