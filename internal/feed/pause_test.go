package feed

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Après un 429, plus aucune requête ne part vers l'indexeur jusqu'à la fin du repos.
func TestPauseAfter429(t *testing.T) {
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		w.Header().Set("Retry-After", "600")
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	defer srv.Close()
	s := Source{Name: "x", Kind: "torznab", BaseURL: srv.URL}
	if _, err := Fetch(context.Background(), srv.Client(), s); err == nil || errors.Is(err, ErrPause) {
		t.Fatalf("premier appel : %v", err)
	}
	if _, err := Fetch(context.Background(), srv.Client(), s); !errors.Is(err, ErrPause) || hits != 1 {
		t.Fatalf("second appel : %v (%d requêtes)", err, hits)
	}
}
