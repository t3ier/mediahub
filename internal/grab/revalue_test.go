package grab

import (
	"slices"
	"testing"
)

func TestFormatIDs(t *testing.T) {
	for _, in := range []string{`[1,2]`, `[{"id":1},{"id":2}]`} {
		if got, ok := formatIDs(in); !ok || !slices.Equal(got, []int{1, 2}) {
			t.Errorf("%s : %v %v", in, got, ok)
		}
	}
	if _, ok := formatIDs(""); ok {
		t.Error("vide : les scores ne doivent pas être touchés")
	}
}
