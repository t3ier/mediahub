package web

import (
	"net/http/httptest"
	"testing"
)

func TestScopeText(t *testing.T) {
	for want, eps := range map[string][]int{
		"S03":               nil,
		"S03E07":            {7},
		"S03E07–E08":        {7, 8},
		"S03E01–E04 S03E09": {1, 2, 3, 4, 9},
	} {
		if got := scopeText(3, eps); got != want {
			t.Errorf("%v : %q", eps, got)
		}
	}
}

func TestFilterQueue(t *testing.T) {
	var d activityData
	for i := range 120 {
		x := dlRow{ID: int64(i), Target: "Film", State: "downloading", HasPct: true, Wait: 1}
		if i < 3 {
			x.Wait, x.Speed, x.Target = 0, "1,0 Mo/s", "Bleach"
		}
		d.Queue = append(d.Queue, x)
	}
	all := d.Queue
	filterQueue(&d, httptest.NewRequest("GET", "/activite?page=3", nil))
	if len(d.Queue) != 20 || d.Pages != 3 || d.Chips[0].N != 120 || d.Chips[1].N != 3 {
		t.Fatalf("page 3 : %d lignes, %d pages, %+v", len(d.Queue), d.Pages, d.Chips)
	}
	d = activityData{Queue: all}
	filterQueue(&d, httptest.NewRequest("GET", "/activite?etat=attente&q=film&tri=nom", nil))
	if d.Pages != 3 || d.Next != "/activite?etat=attente&q=film&tri=nom&page=2" {
		t.Fatalf("filtre : %d pages, suivante %q", d.Pages, d.Next)
	}
}
