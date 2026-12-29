package decide

import (
	"testing"

	"mediahub/internal/decision"
)

// Un fichier venu d'un indexeur favorisé garde son avance ; le bonus du candidat ne sert pas à remplacer.
func TestFichierFavorise(t *testing.T) {
	p, err := decision.ParseProfile([]byte(`{"id":1,"minUpgradeFormatScore":300,"items":[{"quality":{"id":1,"name":"WEBDL-1080p","resolution":1080},"allowed":true}],"formatItems":[{"format":1,"score":2000}]}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		score, bonus, fichier int
		refus                 bool
	}{{2400, 0, 500, true}, {2700, 0, 500, true}, {2800, 0, 500, false}, {2400, 500, 500, false}, {2400, 0, 0, false}, {2400, 500, 0, false}} {
		r := &Result{Score: c.score, Bonus: c.bonus, QualityID: 1}
		if got := r.preferred(p, []*FileRef{nil, {QualityID: 1, Formats: []int{1}, Bonus: c.fichier}}) != nil; got != c.refus {
			t.Errorf("%+v : refus=%v", c, got)
		}
	}
}
