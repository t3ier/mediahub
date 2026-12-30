package jobs

import (
	"context"
	"testing"
	"time"
)

// La recherche automatique ne redemande pas la même cible aux indexeurs avant 24 h ; une recherche demandée, si.
func TestMissingNotRepeatedWithinADay(t *testing.T) {
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	r := newRunner(t, now, "")
	r.Now = func() time.Time { return now }
	if _, err := r.Store.DB.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,path,monitored,raw) VALUES(1,'movie',10,'Film','film','/x',1,'')`); err != nil {
		t.Fatal(err)
	}
	pass := func(age time.Duration) int {
		n, _, err := r.searchMissing(context.Background(), 20, 0, age)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if a, b, c := pass(missingEvery), pass(missingEvery), pass(0); a != 1 || b != 0 || c != 1 {
		t.Fatalf("premier=%d second=%d demandée=%d", a, b, c)
	}
	now = now.Add(missingEvery)
	if n := pass(missingEvery); n != 1 {
		t.Fatalf("le lendemain : %d", n)
	}
}

// Une recherche demandée à la main cherche aussi les films pas encore disponibles ; le passage automatique les laisse.
func TestMissingDemandeChercheTout(t *testing.T) {
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	r := newRunner(t, now, "")
	r.Now = func() time.Time { return now }
	if _, err := r.Store.DB.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,path,monitored,raw) VALUES(1,'movie',10,'Film','film','/x',1,'{"minimumAvailability":"released","digitalRelease":"2099-01-01"}')`); err != nil {
		t.Fatal(err)
	}
	for age, want := range map[time.Duration]int{missingEvery: 0, 0: 1} {
		if n, _, err := r.searchMissing(context.Background(), 20, 0, age); err != nil || n != want {
			t.Errorf("délai %v : %d recherches (%v), attendu %d", age, n, err, want)
		}
	}
}
