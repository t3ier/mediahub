package jobs

import (
	"context"
	"io"
	"log/slog"
	"os"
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

func TestDailyBackupRunsOncePerDayAfterConfiguredHour(t *testing.T) {
	early := newRunner(t, time.Date(2026, 12, 4, 2, 0, 0, 0, time.Local), "") // avant 3 h : rien
	early.Tick(context.Background())
	if _, err := os.Stat(early.Cfg.Backup.Dir); err == nil {
		t.Fatal("sauvegarde faite avant l'heure configurée")
	}
	r := newRunner(t, time.Date(2026, 12, 4, 3, 30, 0, 0, time.Local), "")
	r.Tick(context.Background())
	r.Tick(context.Background()) // deuxième passage le même jour : aucune nouvelle sauvegarde
	entries, _ := os.ReadDir(r.Cfg.Backup.Dir)
	if len(entries) != 1 {
		t.Fatalf("%d sauvegardes, attendu 1", len(entries))
	}
	js, _ := r.Store.Jobs()
	if len(js) != 1 || !js[0].OK {
		t.Fatalf("jobs: %+v", js)
	}
}
