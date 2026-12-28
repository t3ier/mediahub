package web

import (
	"testing"
	"time"

	"mediahub/internal/decide"
	"mediahub/internal/decision"
	"mediahub/internal/search"
)

func TestQualiteNonSouhaiteeMarquee(t *testing.T) {
	for _, c := range []struct {
		code string
		want bool
	}{{decision.RejQualityNotWanted, true}, {"autre", false}} {
		x := search.Result{Res: &decide.Result{Rejections: []decision.Rejection{{Code: c.code}}}}
		if got := resultRow(x, time.Now()).Unwanted; got != c.want {
			t.Errorf("%s : Unwanted=%v", c.code, got)
		}
	}
}
