package tmdb

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestIdenticalCallsFireOnce(t *testing.T) {
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		time.Sleep(100 * time.Millisecond)
		w.Write([]byte(`{"results":[]}`))
	}))
	defer srv.Close()
	c := &Client{Base: srv.URL, Key: "k", HTTP: srv.Client()}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); var v map[string]any; _ = c.get(context.Background(), "/search/movie", &v) }()
	}
	wg.Wait()
	var v map[string]any
	_ = c.get(context.Background(), "/search/movie", &v) // servi par le cache
	if n.Load() != 1 {
		t.Fatalf("%d appels sortants, 1 attendu", n.Load())
	}
}
