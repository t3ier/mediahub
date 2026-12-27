package logbuf

import (
	"io"
	"log/slog"
	"testing"
)

func TestRing(t *testing.T) {
	b := New(3)
	l := slog.New(b.Handler(slog.NewTextHandler(io.Discard, nil))).With("k", "v")
	for i := 0; i < 5; i++ {
		l.Info("msg", "i", i)
	}
	l.Warn("alerte")
	e := b.Entries(slog.LevelInfo)
	if len(e) != 3 || e[0].Text != "alerte k=v" || e[1].Text != "msg k=v i=4" {
		t.Fatalf("%+v", e)
	}
	if w := b.Entries(slog.LevelWarn); len(w) != 1 {
		t.Fatal(w)
	}
}
