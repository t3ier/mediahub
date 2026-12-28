package decide

import (
	"slices"
	"testing"

	"mediahub/internal/decision"
)

// « MULTi » sans preuve de français (tracker international) perd son bonus.
func TestMultiSansPreuve(t *testing.T) {
	a := &App{Formats: map[int]string{1: FormatMulti, 2: FormatNoFR, 3: "Groupes FR - Scène"}}
	p, err := decision.ParseProfile([]byte(`{"id":1,"items":[{"quality":{"id":1,"name":"SDTV"},"allowed":true}],"formatItems":[{"format":1,"score":2000},{"format":2,"score":-10000}]}`))
	if err != nil {
		t.Fatal(err)
	}
	const remux = "Home.Alone.1990.2160p.UHD.BluRay.REMUX.MULTi.HEVC-KC"
	if got := a.proveFrench(remux, false, []int{1}, p); !slices.Equal(got, []int{2}) {
		t.Errorf("sans preuve : %v", got)
	}
	for _, c := range []struct {
		title   string
		indexer bool
		formats []int
	}{{remux, true, []int{1}}, {"Film.MULTi.VFF.1080p-X", false, []int{1}}, {"Film.MULTi.1080p-LOST", false, []int{1, 3}}} {
		if got := a.proveFrench(c.title, c.indexer, slices.Clone(c.formats), p); !slices.Equal(got, c.formats) {
			t.Errorf("%s : %v", c.title, got)
		}
	}
}
