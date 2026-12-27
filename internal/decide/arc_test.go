package decide

import "testing"

func TestArcAbsoluteFallback(t *testing.T) {
	e := &Env{Absolute: func(_ int, abs []int) (int, []int, bool) {
		if abs[0] == 48 {
			return 3, []int{2}, true
		}
		return 1, []int{abs[0]}, true
	}}
	air := []string{"2025-01-01", "2025-01-08"}
	if n, ok := e.arcNumbers(1, 3, 0, nil, []int{48}, air); !ok || n[0] != 2 {
		t.Errorf("absolu dans la saison de l'arc : %v %v", n, ok)
	}
	if n, ok := e.arcNumbers(1, 3, 0, nil, []int{30}, air); ok {
		t.Errorf("absolu hors de la saison de l'arc : accepté %v", n)
	}
}
