package search

import (
	"testing"
	"time"
)

func TestMovieAvailable(t *testing.T) {
	now := time.Date(2026, 12, 13, 0, 0, 0, 0, time.UTC)
	cases := []struct {
		raw  string
		want bool
	}{
		{`{"minimumAvailability":"announced","digitalRelease":"2027-05-01T00:00:00Z"}`, true},
		{`{"minimumAvailability":"inCinemas","inCinemas":"2027-01-01T00:00:00Z"}`, false},
		{`{"minimumAvailability":"inCinemas","inCinemas":"2026-11-01T00:00:00Z"}`, true},
		{`{"minimumAvailability":"released","inCinemas":"2026-11-01T00:00:00Z"}`, false}, // 90 jours pas écoulés
		{`{"minimumAvailability":"released","inCinemas":"2026-08-01T00:00:00Z"}`, true},
		{`{"minimumAvailability":"released","digitalRelease":"2027-01-01T00:00:00Z","physicalRelease":"2026-01-01T00:00:00Z"}`, true}, // la plus proche des deux dates
		{`{"minimumAvailability":"released","status":"released"}`, true},
		{`{"minimumAvailability":"released"}`, true},
	}
	for i, c := range cases {
		if got := MovieAvailable(c.raw, now); got != c.want {
			t.Errorf("%d: %v", i, got)
		}
	}
}
