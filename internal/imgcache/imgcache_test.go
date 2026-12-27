package imgcache

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestSourceAllowlistAndSize(t *testing.T) {
	if _, ok := Source("https://evil.example/x.jpg", 185); ok {
		t.Fatal("hôte non autorisé accepté")
	}
	if _, ok := Source("http://image.tmdb.org/t/p/w342/a.jpg", 185); ok {
		t.Fatal("http accepté")
	}
	s, ok := Source("https://image.tmdb.org/t/p/original/a.jpg", 185)
	if !ok || s != "https://image.tmdb.org/t/p/w185/a.jpg" {
		t.Fatalf("%q %v", s, ok)
	}
}

func TestPurgeKeepsLibraryAndRecent(t *testing.T) {
	db, _ := sql.Open("sqlite", ":memory:")
	defer db.Close()
	db.Exec(`CREATE TABLE media (id INTEGER PRIMARY KEY, raw TEXT)`)
	db.Exec(`INSERT INTO media(raw) VALUES ('{"images":[{"coverType":"poster","remoteUrl":"https://image.tmdb.org/t/p/w342/keep.jpg"}]}')`)
	dir := t.TempDir()
	c := New(dir)
	src, _ := Source("https://image.tmdb.org/t/p/w342/keep.jpg", 185)
	gone, _ := Source("https://image.tmdb.org/t/p/w342/gone.jpg", 185)
	recent, _ := Source("https://image.tmdb.org/t/p/w342/recent.jpg", 185)
	old := time.Now().Add(-72 * time.Hour)
	for _, s := range []string{src, gone, recent} {
		p := filepath.Join(dir, Key(s)+".webp")
		os.WriteFile(p, []byte("x"), 0o600)
		if s != recent {
			os.Chtimes(p, old, old)
		}
	}
	n, err := c.Purge(db, 48*time.Hour)
	if err != nil || n != 1 {
		t.Fatalf("supprimées : %d, %v", n, err)
	}
	if _, err := os.Stat(filepath.Join(dir, Key(gone)+".webp")); err == nil {
		t.Fatal("l'affiche orpheline est restée")
	}
	if _, err := os.Stat(filepath.Join(dir, Key(src)+".webp")); err != nil {
		t.Fatal("l'affiche de la bibliothèque a été supprimée")
	}
}
