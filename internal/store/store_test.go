package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func open(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestMigrationsAreIdempotent(t *testing.T) {
	p := filepath.Join(t.TempDir(), "t.db")
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	v1, _ := s.SchemaVersion()
	s.Close()
	s, err = Open(p) // deuxième ouverture : aucune migration rejouée
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	v2, _ := s.SchemaVersion()
	if v1 < 1 || v1 != v2 {
		t.Fatalf("versions de schéma: %d puis %d, attendu une version stable", v1, v2)
	}
	var n int
	s.DB.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&n)
	if n != v1 {
		t.Fatalf("%d migrations enregistrées, attendu %d", n, v1)
	}
}

func TestUserAndSession(t *testing.T) {
	s := open(t)
	if _, err := s.UserByName("nobody"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("utilisateur inconnu: %v", err)
	}
	if err := s.UpsertUser("admin", "h1"); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertUser("admin", "h2"); err != nil { // mise à jour, pas de doublon
		t.Fatal(err)
	}
	u, err := s.UserByName("admin")
	if err != nil || u.PasswordHash != "h2" {
		t.Fatalf("utilisateur: %+v %v", u, err)
	}
	if err := s.CreateSession("sid", "csrf", u.ID, time.Hour); err != nil {
		t.Fatal(err)
	}
	se, err := s.SessionByID("sid")
	if err != nil || se.UserName != "admin" || se.CSRF != "csrf" {
		t.Fatalf("session: %+v %v", se, err)
	}
	s.CreateSession("old", "c", u.ID, -time.Hour)
	if _, err := s.SessionByID("old"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("session expirée acceptée: %v", err)
	}
	s.DeleteSession("sid")
	if _, err := s.SessionByID("sid"); !errors.Is(err, ErrNotFound) {
		t.Fatal("session supprimée toujours valide")
	}
}

func TestSettingsAndJobs(t *testing.T) {
	s := open(t)
	if _, ok, _ := s.Setting("k"); ok {
		t.Fatal("réglage absent attendu")
	}
	s.SetSetting("k", "v1")
	s.SetSetting("k", "v2")
	if v, ok, _ := s.Setting("k"); !ok || v != "v2" {
		t.Fatalf("réglage: %q %v", v, ok)
	}
	s.RecordJob("backup", true, "ok")
	s.RecordJob("backup", false, "boom")
	js, err := s.Jobs()
	if err != nil || len(js) != 1 || js[0].OK || js[0].Detail != "boom" {
		t.Fatalf("jobs: %+v %v", js, err)
	}
}
