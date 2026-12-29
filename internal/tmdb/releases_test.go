package tmdb

import (
	"encoding/json"
	"testing"
)

func TestReleaseDate(t *testing.T) {
	var c []releaseCountry
	if err := json.Unmarshal([]byte(`[{"iso_3166_1":"DE","release_dates":[{"type":3,"release_date":"2026-01-01T00:00:00Z"}]},
		{"iso_3166_1":"US","release_dates":[{"type":4,"release_date":"2026-03-01T00:00:00Z"}]},
		{"iso_3166_1":"FR","release_dates":[{"type":3,"release_date":"2026-02-04T00:00:00Z"},{"type":1,"release_date":"2026-01-02T00:00:00Z"}]}]`), &c); err != nil {
		t.Fatal(err)
	}
	for _, x := range []struct {
		got, want string
	}{{releaseDate(c, 2, 3), "2026-02-04"}, {releaseDate(c, 4), "2026-03-01"}, {releaseDate(c, 5), ""}} {
		if x.got != x.want {
			t.Errorf("%q, attendu %q", x.got, x.want)
		}
	}
}
