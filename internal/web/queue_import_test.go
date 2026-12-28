package web

import (
	"net/url"
	"testing"
)

// Ordre par défaut de la file : import en cours, terminé, en cours, puis le reste.
func TestSortQueueImportEnTete(t *testing.T) {
	rows := []dlRow{
		{ID: 1, State: "downloading", HasPct: true, Pct: 99, Paused: true},
		{ID: 2, State: "downloading", HasPct: true, Pct: 40},
		{ID: 3, State: "completed"},
		{ID: 4, State: "downloading", HasPct: true, Pct: 80},
		{ID: 5, State: "downloading", HasPct: true, Pct: 100},
		{ID: 6, State: "failed"},
		{ID: 7, State: "quarantine"},
	}
	for i := range rows {
		markImport(&rows[i], 40, rows[i].ID == 5)
	}
	sortQueue(rows, url.Values{})
	var got []int64
	for _, x := range rows {
		got = append(got, int64(x.ID))
	}
	for i, want := range []int64{5, 7, 3, 4, 2, 1, 6} {
		if got[i] != want {
			t.Fatalf("ordre %v", got)
		}
	}
}
