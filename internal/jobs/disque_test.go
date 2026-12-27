package jobs

import (
	"path/filepath"
	"testing"

	"mediahub/internal/store"
)

// La réserve compte ce qui est déjà en cours de téléchargement et la release envisagée.
func TestDiskReserve(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if DiskReservePct(st) != 10 {
		t.Fatal("10 % par défaut")
	}
	const go1 = 1_000_000_000
	if diskShort(st.DB, 10, 200*go1, 1000*go1, 90*go1) != "" {
		t.Error("200 Go libres, 90 demandés, 100 à garder : accepté")
	}
	if diskShort(st.DB, 10, 200*go1, 1000*go1, 101*go1) == "" {
		t.Error("la réserve serait entamée : refusé")
	}
}
