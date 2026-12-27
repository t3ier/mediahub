package renumber

import (
	"testing"

	"mediahub/internal/tmdb"
)

// Deux épisodes diffusés le même jour, dont TMDB date le second du lendemain : chacun doit retrouver le sien.
func TestDeuxEpisodesLeMemeJour(t *testing.T) {
	old := []Old{
		{ID: 1, Season: 17, Number: 39, Title: "The Visible Answer", AirDate: "2024-12-28", FileSrc: 1},
		{ID: 2, Season: 17, Number: 40, Title: "My Last Words", AirDate: "2024-12-28", FileSrc: 2},
	}
	nu := []tmdb.Episode{
		{Season: 2, Number: 39, Title: "THE VISIBLE ANSWER", AirDate: "2024-12-28"},
		{Season: 2, Number: 40, Title: "MY LAST WORDS", AirDate: "2024-12-29"},
	}
	p := Build(old, nu)
	if len(p.Blocking) > 0 {
		t.Fatal(p.Blocking)
	}
	for i, want := range []int{39, 40} {
		if m := p.Matches[i]; m.New == nil || m.New.Number != want {
			t.Errorf("S17E%d rattaché à %+v, attendu E%d", m.Old.Number, m.New, want)
		}
	}
}
