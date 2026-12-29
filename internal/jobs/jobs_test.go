package jobs

import (
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"mediahub/internal/config"
	"mediahub/internal/notify"
	"mediahub/internal/store"
)

func newRunner(t *testing.T, now time.Time, hook string) *Runner {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "j.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cfg, _ := config.Load("")
	cfg.Backup.Dir = filepath.Join(t.TempDir(), "bk")
	return &Runner{Cfg: cfg, Store: st, Notify: notify.NewDiscord(hook),
		Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: func() time.Time { return now }}
}
