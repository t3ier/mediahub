package jobs

import (
	"testing"

	"mediahub/internal/decide"
	"mediahub/internal/decision"
	"mediahub/internal/search"
)

// Le résumé d'une recherche compte tous les motifs de chaque release refusée, pas seulement le premier.
func TestResumeTousLesMotifs(t *testing.T) {
	rej := func(codes ...string) search.Result {
		r := &decide.Result{}
		for _, c := range codes {
			r.Rejections = append(r.Rejections, decision.Rejection{Code: c, Message: "motif " + c})
		}
		return search.Result{Res: r}
	}
	got := summary([]search.Result{rej("A", "B"), rej("A", "B"), rej("B"), rej("C", "B")}, nil)
	want := "Releases refusées : 4. Motifs : motif B (4), motif A (2), motif C (1)"
	if got != want {
		t.Fatalf("lu %q\nattendu %q", got, want)
	}
	if got := summary([]search.Result{rej("A")}, nil); got != "Releases refusées : 1. Motif : motif A" {
		t.Fatalf("un seul motif : %q", got)
	}
}
