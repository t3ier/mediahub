package importer

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, p string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(strings.Repeat("x", size)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func setup(t *testing.T) (root string, in MovieInput) {
	root = t.TempDir()
	in = MovieInput{
		ContentPath: filepath.Join(root, "downloads", "Film.2024.MULTi.1080p-GRP"),
		MovieDir:    filepath.Join(root, "Films", "Film (2024) {tmdb-1}"),
		StagingDir:  filepath.Join(root, ".mh-staging"),
		MinBytes:    100,
	}
	write(t, filepath.Join(in.ContentPath, "Film.2024.MULTi.1080p-GRP.mkv"), 5000)
	write(t, filepath.Join(in.ContentPath, "Sample", "sample.mkv"), 300)
	write(t, filepath.Join(in.ContentPath, "Film.2024.MULTi.1080p-GRP.srt"), 200)
	write(t, filepath.Join(in.ContentPath, "readme.nfo"), 50)
	return
}

func TestImportMovie(t *testing.T) {
	_, in := setup(t)
	r, err := ImportMovie(in)
	if err != nil {
		t.Fatal(err)
	}
	src, _ := os.Stat(filepath.Join(in.ContentPath, "Film.2024.MULTi.1080p-GRP.mkv"))
	dst, err := os.Stat(r.Dest)
	if err != nil || !os.SameFile(src, dst) || !r.Linked {
		t.Fatalf("le fichier doit être un hardlink : err=%v linked=%v", err, r.Linked)
	}
	if len(r.Subs) != 1 {
		t.Fatalf("sous-titres = %v", r.Subs)
	}
	if _, err := os.Stat(filepath.Join(in.MovieDir, "sample.mkv")); err == nil {
		t.Fatal("l'échantillon ne doit pas être importé")
	}
	if _, err := os.Stat(filepath.Join(in.MovieDir, "readme.nfo")); err == nil {
		t.Fatal(".nfo ignoré")
	}
	// idempotence : rejouer ne change rien
	r2, err := ImportMovie(in)
	if err != nil || !r2.Already {
		t.Fatalf("rejeu : %+v %v", r2, err)
	}
}

func TestUpgradeDeletesOld(t *testing.T) {
	_, in := setup(t)
	old := filepath.Join(in.MovieDir, "Film.2024.720p-OLD.mkv")
	write(t, old, 3000)
	in.OldFiles = []string{old}
	r, err := ImportMovie(in)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(old); err == nil {
		t.Fatal("l'ancien fichier doit avoir quitté la bibliothèque")
	}
	if len(r.Replaced) != 1 || r.Replaced[0] != old {
		t.Fatalf("replaced = %v", r.Replaced)
	}
	noAside(t, in.MovieDir)
}

// noAside : aucun fichier mis de côté n'est resté dans dir.
func noAside(t *testing.T, dir string) {
	t.Helper()
	if left, _ := filepath.Glob(filepath.Join(dir, "*"+asideSuffix)); len(left) != 0 {
		t.Fatalf("fichier de côté oublié : %v", left)
	}
}

func TestDryRunTouchesNothing(t *testing.T) {
	_, in := setup(t)
	old := filepath.Join(in.MovieDir, "old.mkv")
	write(t, old, 3000)
	in.OldFiles = []string{old}
	in.DryRun = true
	r, err := ImportMovie(in)
	if err != nil || r.Dest == "" || len(r.Replaced) != 1 {
		t.Fatalf("plan = %+v %v", r, err)
	}
	if _, err := os.Stat(r.Dest); err == nil {
		t.Fatal("dry_run ne doit rien créer")
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatal("dry_run ne doit rien déplacer")
	}
	noAside(t, in.MovieDir)
}

func TestQuarantineAndErrors(t *testing.T) {
	// pack : deux vidéos de taille comparable
	_, in := setup(t)
	write(t, filepath.Join(in.ContentPath, "Film.2.mkv"), 4500)
	var q *ErrQuarantine
	if _, err := ImportMovie(in); !errors.As(err, &q) {
		t.Fatalf("pack : quarantaine attendue, obtenu %v", err)
	}
	if _, err := os.Stat(in.MovieDir); err == nil {
		t.Fatal("rien ne doit être créé en cas de quarantaine")
	}
	// archive seule
	_, in = setup(t)
	os.RemoveAll(in.ContentPath)
	write(t, filepath.Join(in.ContentPath, "film.rar"), 5000)
	if _, err := ImportMovie(in); !errors.As(err, &q) {
		t.Fatalf("rar : quarantaine attendue, obtenu %v", err)
	}
	// aucune vidéo
	_, in = setup(t)
	os.RemoveAll(in.ContentPath)
	write(t, filepath.Join(in.ContentPath, "a.txt"), 50)
	if _, err := ImportMovie(in); !errors.Is(err, ErrNoVideo) {
		t.Fatalf("sans vidéo : %v", err)
	}
	// destination existante différente : jamais d'écrasement
	_, in = setup(t)
	write(t, filepath.Join(in.MovieDir, "Film.2024.MULTi.1080p-GRP.mkv"), 123)
	if _, err := ImportMovie(in); !errors.As(err, &q) {
		t.Fatalf("collision : quarantaine attendue, obtenu %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(in.MovieDir, "Film.2024.MULTi.1080p-GRP.mkv")); len(b) != 123 {
		t.Fatal("le fichier existant a été modifié")
	}
}

func TestCopyFallback(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "a.mkv")
	write(t, src, 777)
	lib := filepath.Join(root, "lib")
	os.MkdirAll(lib, 0o755)
	dst := filepath.Join(lib, "a.mkv")
	staging := filepath.Join(root, "staging")
	if err := copyVia(src, dst, staging); err != nil {
		t.Fatal(err)
	}
	a, _ := os.Stat(src)
	b, err := os.Stat(dst)
	if err != nil || b.Size() != 777 || os.SameFile(a, b) {
		t.Fatalf("la copie doit être un fichier distinct de même taille : %v", err)
	}
	if left, _ := filepath.Glob(filepath.Join(staging, "*")); len(left) != 0 {
		t.Fatalf("le staging doit être vide : %v", left)
	}
	if linked, err := place(src, dst, staging); err == nil || linked {
		t.Fatal("place ne doit jamais écraser")
	}
}
