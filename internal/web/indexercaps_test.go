package web

import "testing"

// Les catégories se choisissent toujours par des cases : une catégorie choisie absente de la liste reste cochée.
func TestCheckedCats(t *testing.T) {
	out := checkedCats(standardCats, "5070, 100001")
	n := 0
	for _, c := range out {
		if c.Checked {
			n++
		}
	}
	if len(out) != len(standardCats)+1 || n != 2 || out[len(out)-1].ID != 100001 {
		t.Fatalf("cases inattendues : %d cochées, %d en tout", n, len(out))
	}
}
