package backup

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func newDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "src.db")+"?_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	if _, err := db.Exec(`CREATE TABLE t(v TEXT); INSERT INTO t VALUES ('hello')`); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestRunCreatesVerifiedRestorableBackup(t *testing.T) {
	db := newDB(t)
	dir := filepath.Join(t.TempDir(), "bk")
	path, err := Run(db, dir, 5, time.Date(2026, 12, 4, 3, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(path) != "mediahub-20261204-030000.db" {
		t.Fatalf("nom inattendu: %s", path)
	}
	// Restauration : on ouvre la copie et on relit la donnée.
	cp, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer cp.Close()
	var v string
	if err := cp.QueryRow(`SELECT v FROM t`).Scan(&v); err != nil || v != "hello" {
		t.Fatalf("donnée restaurée: %q %v", v, err)
	}
}

func TestRetentionKeepsNewest(t *testing.T) {
	db := newDB(t)
	dir := t.TempDir()
	base := time.Date(2026, 1, 1, 3, 0, 0, 0, time.UTC)
	for i := 0; i < 5; i++ {
		if _, err := Run(db, dir, 3, base.AddDate(0, 0, i)); err != nil {
			t.Fatal(err)
		}
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 3 {
		t.Fatalf("%d fichiers conservés, attendu 3", len(entries))
	}
	p, at := Latest(dir)
	if filepath.Base(p) != "mediahub-20260105-030000.db" || !at.Equal(base.AddDate(0, 0, 4)) {
		t.Fatalf("Latest: %s %v", p, at)
	}
}

func TestRunNeverOverwrites(t *testing.T) {
	db := newDB(t)
	dir := t.TempDir()
	at := time.Date(2026, 3, 1, 3, 0, 0, 0, time.UTC)
	if _, err := Run(db, dir, 3, at); err != nil {
		t.Fatal(err)
	}
	first, _ := os.ReadFile(filepath.Join(dir, "mediahub-20260301-030000.db"))
	p2, err := Run(db, dir, 3, at)
	if err != nil || filepath.Base(p2) != "mediahub-20260301-030001.db" {
		t.Fatalf("la seconde sauvegarde doit être décalée : %s %v", p2, err)
	}
	if again, _ := os.ReadFile(filepath.Join(dir, "mediahub-20260301-030000.db")); string(again) != string(first) {
		t.Fatal("sauvegarde existante modifiée")
	}
}

func TestVerifyDetectsGarbage(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bad.db")
	os.WriteFile(p, []byte("ceci n'est pas une base SQLite, c'est du texte de plus de cent octets........................................"), 0o600)
	if err := Verify(p); err == nil {
		t.Fatal("fichier corrompu jugé valide")
	}
}

func TestLatestEmpty(t *testing.T) {
	if p, _ := Latest(filepath.Join(t.TempDir(), "absent")); p != "" {
		t.Fatalf("Latest sur dossier absent: %q", p)
	}
}

func TestStageAndApplyPending(t *testing.T) {
	dir, data := t.TempDir(), t.TempDir()
	db, _ := sql.Open("sqlite", filepath.Join(t.TempDir(), "src.db"))
	defer db.Close()
	db.Exec(`CREATE TABLE t(v)`)
	db.Exec(`INSERT INTO t VALUES('ancien')`)
	p, err := Run(db, dir, 5, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(data, "mediahub.db"), []byte("base courante"), 0o600)
	if Stage(dir, data, "../x.db") == nil || Stage(dir, data, "autre.txt") == nil {
		t.Fatal("nom invalide accepté")
	}
	if err := Stage(dir, data, filepath.Base(p)); err != nil {
		t.Fatal(err)
	}
	got, err := ApplyPending(data, time.Now())
	if err != nil || got != p {
		t.Fatal(got, err)
	}
	if b, _ := os.ReadFile(filepath.Join(data, "mediahub.db")); string(b) == "base courante" {
		t.Fatal("base non remplacée")
	}
	if m, _ := filepath.Glob(filepath.Join(data, "mediahub.db.avant-restauration-*")); len(m) != 1 {
		t.Fatal("ancienne base non conservée")
	}
	if got, _ := ApplyPending(data, time.Now()); got != "" {
		t.Fatal("marqueur non consommé")
	}
	if l := List(dir); len(l) != 1 {
		t.Fatal(l)
	}
}

func TestRetentionNeverAboveSeven(t *testing.T) {
	db := newDB(t)
	dir := t.TempDir()
	base := time.Date(2026, 1, 1, 3, 0, 0, 0, time.UTC)
	for i := 0; i < 10; i++ {
		if _, err := Run(db, dir, 30, base.AddDate(0, 0, i)); err != nil {
			t.Fatal(err)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != MaxKeep {
		t.Fatalf("%d sauvegardes conservées, attendu %d", len(entries), MaxKeep)
	}
}
