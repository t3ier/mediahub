package importer

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Un pack qui apporte un épisode déjà présent sous le même nom : le meilleur des deux reste, le reste du pack entre.
func TestEpisodeSameName(t *testing.T) {
	for _, replace := range []bool{true, false} {
		_, in := epEnv(t, 2)
		for _, n := range []string{"01", "02"} {
			put(t, filepath.Join(in.ContentPath, "Ma.Serie.S01E"+n+".1080p.WEB-DL-GRP.mkv"), strings.Repeat("n", 100))
		}
		old := filepath.Join(in.SeriesDir, "Season 01", "Ma Serie (2020) - S01E01 - Titre A [WEBDL-1080p]-GRP.mkv")
		put(t, old, "ancien fichier")
		in.Existing = map[[2]int][]string{{1, 1}: {old}}
		in.SameName = func(string) bool { return replace }
		r, err := ImportEpisodes(in)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(old)
		if replace && (len(r.Placed) != 2 || len(b) != 100) {
			t.Errorf("à remplacer : %d placés, %d octets", len(r.Placed), len(b))
		}
		if !replace && (len(r.Placed) != 1 || string(b) != "ancien fichier") {
			t.Errorf("à garder : %d placés, %q", len(r.Placed), b)
		}
		noAside(t, filepath.Dir(old))
	}
	// rien d'autre à apporter
	_, in := epEnv(t, 1)
	put(t, filepath.Join(in.ContentPath, "Ma.Serie.S01E01.1080p.WEB-DL-GRP.mkv"), strings.Repeat("n", 100))
	old := filepath.Join(in.SeriesDir, "Season 01", "Ma Serie (2020) - S01E01 - Titre A [WEBDL-1080p]-GRP.mkv")
	put(t, old, "ancien fichier")
	in.Existing = map[[2]int][]string{{1, 1}: {old}}
	in.SameName = func(string) bool { return false }
	if _, err := ImportEpisodes(in); !errors.Is(err, ErrKept) {
		t.Errorf("attendu ErrKept, reçu %v", err)
	}
}

func TestMovieSameName(t *testing.T) {
	for _, c := range []struct {
		replace bool
		old     string
	}{{true, "ancien"}, {false, "ancien"}, {true, strings.Repeat("o", 100)}} {
		root := t.TempDir()
		in := MovieInput{ContentPath: filepath.Join(root, "dl"), MovieDir: filepath.Join(root, "lib", "Film (2020)"),
			StagingDir: filepath.Join(root, "lib", "_staging"), MinBytes: 10, Name: func(string) string { return "Film (2020)" },
			SameName: func(string) bool { return c.replace }}
		put(t, filepath.Join(in.ContentPath, "Film.2020.mkv"), strings.Repeat("n", 100))
		old := filepath.Join(in.MovieDir, "Film (2020).mkv")
		put(t, old, c.old)
		in.OldFiles = []string{old}
		_, err := ImportMovie(in)
		b, _ := os.ReadFile(old)
		if c.replace && (err != nil || string(b) != strings.Repeat("n", 100)) {
			t.Errorf("à remplacer : %v %q", err, b)
		}
		if !c.replace && (!errors.Is(err, ErrKept) || string(b) != c.old) {
			t.Errorf("à garder : %v %q", err, b)
		}
		noAside(t, in.MovieDir)
	}
}
