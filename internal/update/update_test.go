package update

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		latest, current string
		want            bool
	}{
		{"v1.0.1", "v1.0.0", true}, {"v1.10.0", "v1.9.9", true}, {"v1.0.0", "v1.0.0", false},
		{"v1.0.0", "v2.0.0", false}, {"v1.0.0", "m19i", true}, {"v1.0.0", "dev", false}, {"nightly", "v1.0.0", false},
	} {
		if got := Newer(c.latest, c.current); got != c.want {
			t.Errorf("Newer(%s, %s) = %v", c.latest, c.current, got)
		}
	}
}

func TestLatest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path != "/repos/moi/depot/releases/latest":
			http.NotFound(w, r)
		case r.Header.Get("Authorization") != "Bearer jeton":
			w.WriteHeader(http.StatusUnauthorized)
		default:
			w.Write([]byte(`{"tag_name":"v1.2.3"}`))
		}
	}))
	defer srv.Close()
	tag, err := Source{Repo: "moi/depot", Token: "jeton", API: srv.URL}.Latest(context.Background())
	if err != nil || tag != "v1.2.3" {
		t.Fatal(tag, err)
	}
	for _, s := range []Source{{Repo: "moi/depot", API: srv.URL}, {Repo: "moi/absent", API: srv.URL}, {Repo: "../etc", API: srv.URL}} {
		if _, err := s.Latest(context.Background()); err == nil {
			t.Error("erreur attendue pour", s.Repo)
		}
	}
}
