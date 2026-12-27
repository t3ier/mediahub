package importer

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func content(t *testing.T, p, want string) {
	t.Helper()
	if b, err := os.ReadFile(p); err != nil || string(b) != want {
		t.Fatalf("%s : %q %v, attendu %q", filepath.Base(p), b, err, want)
	}
}

// breakLink fait échouer le lien physique à partir de la n-ième mise en place (la copie de repli reçoit un « dossier »
// de travail qui est un fichier, elle échoue aussi).
func breakLink(t *testing.T, n int) {
	t.Cleanup(func() { linkFn = os.Link })
	linkFn = func(src, dst string) error {
		if n--; n > 0 {
			return os.Link(src, dst)
		}
		return errors.New("panne")
	}
}

func TestReplaceFailureRestoresOldMovie(t *testing.T) {
	root, in := setup(t)
	old := filepath.Join(in.MovieDir, "ancien.mkv")
	put(t, old, "ancien")
	in.OldFiles = []string{old}
	in.StagingDir = filepath.Join(root, "pas-un-dossier")
	put(t, in.StagingDir, "x")
	breakLink(t, 1)
	if _, err := ImportMovie(in); err == nil {
		t.Fatal("échec attendu")
	}
	content(t, old, "ancien")
	noAside(t, in.MovieDir)
}

// Un pack qui échoue au deuxième fichier rend les deux anciens, y compris celui dont le remplaçant était déjà en place.
func TestReplaceFailureRestoresWholePack(t *testing.T) {
	root, in := epEnv(t, 2)
	big := strings.Repeat("x", 100)
	in.Existing = map[[2]int][]string{}
	var olds []string
	for i, n := range []string{"01", "02"} {
		put(t, filepath.Join(in.ContentPath, "Ma.Serie.S01E"+n+".1080p-GRP.mkv"), big+n)
		old := filepath.Join(in.SeriesDir, "Season 01", "vieux"+n+".mkv")
		put(t, old, "vieux"+n)
		olds = append(olds, old)
		in.Existing[[2]int{1, i + 1}] = []string{old}
	}
	in.StagingDir = filepath.Join(root, "pas-un-dossier")
	put(t, in.StagingDir, "x")
	breakLink(t, 2)
	if _, err := ImportEpisodes(in); err == nil {
		t.Fatal("échec attendu")
	}
	content(t, olds[0], "vieux01")
	content(t, olds[1], "vieux02")
	noAside(t, filepath.Dir(olds[0]))

	// rejeu une fois la panne passée : les anciens sont supprimés, l'ancienne corbeille du disque n'est pas touchée
	linkFn = os.Link
	kept := filepath.Join(filepath.Dir(in.SeriesDir), "_replaced", "20261201-100000", "a.mkv")
	put(t, kept, "avant")
	r, err := ImportEpisodes(in)
	if err != nil || len(r.Placed) != 2 {
		t.Fatalf("%v %+v", err, r)
	}
	for _, o := range olds {
		if _, err := os.Stat(o); err == nil {
			t.Fatalf("%s non supprimé", o)
		}
	}
	noAside(t, filepath.Dir(olds[0]))
	content(t, kept, "avant")
}

// Arrêt brutal entre la mise de côté et la suppression : le rejeu retrouve le fichier de côté.
func TestReplaceResumesAfterCrash(t *testing.T) {
	_, in := setup(t)
	old := filepath.Join(in.MovieDir, "ancien.mkv")
	put(t, asidePath(old), "ancien")
	in.OldFiles = []string{old}
	r, err := ImportMovie(in)
	if err != nil || len(r.Replaced) != 1 {
		t.Fatalf("%v %+v", err, r)
	}
	noAside(t, in.MovieDir)
}

// Arrêt brutal, puis rejeu qui finit en quarantaine : l'ancien a déjà retrouvé son nom.
func TestReplaceRestoresAfterCrashEvenOnQuarantine(t *testing.T) {
	_, in := setup(t)
	old := filepath.Join(in.MovieDir, "ancien.mkv")
	put(t, asidePath(old), "ancien")
	put(t, filepath.Join(in.MovieDir, "Film.2024.MULTi.1080p-GRP.mkv"), "copie interrompue")
	in.OldFiles = []string{old}
	var q *ErrQuarantine
	if _, err := ImportMovie(in); !errors.As(err, &q) {
		t.Fatalf("quarantaine attendue : %v", err)
	}
	content(t, old, "ancien")
	noAside(t, in.MovieDir)
}

// Le fichier importé est lui-même l'ancien (import manuel d'un fichier de la bibliothèque sous un autre nom).
func TestReplaceSourceIsOld(t *testing.T) {
	_, in := setup(t)
	os.RemoveAll(in.ContentPath)
	old := filepath.Join(in.MovieDir, "brut.mkv")
	put(t, old, strings.Repeat("y", 200))
	in.ContentPath, in.OldFiles = old, []string{old}
	in.Name = func(string) string { return "propre" }
	r, err := ImportMovie(in)
	if err != nil {
		t.Fatal(err)
	}
	content(t, r.Dest, strings.Repeat("y", 200))
	if _, err := os.Stat(old); err == nil {
		t.Fatal("ancien nom non supprimé")
	}
}

// Un ancien fichier qui est la destination d'un autre placement du même import n'est jamais supprimé.
func TestReplaceNeverRemovesADestination(t *testing.T) {
	_, in := epEnv(t, 2)
	big := strings.Repeat("x", 100)
	for _, n := range []string{"01", "02"} {
		put(t, filepath.Join(in.ContentPath, "Ma.Serie.S01E"+n+".1080p-GRP.mkv"), big+n)
	}
	first, err := ImportEpisodes(in)
	if err != nil {
		t.Fatal(err)
	}
	in.Existing = map[[2]int][]string{{1, 2}: {first.Placed[0].Dest}}
	if _, err := ImportEpisodes(in); err != nil {
		t.Fatal(err)
	}
	content(t, first.Placed[0].Dest, big+"01")
}

// Un fichier multi-épisodes n'est supprimé que si tous ses épisodes sont fournis.
func TestReplaceKeepsSharedFile(t *testing.T) {
	_, in := epEnv(t, 2)
	big := strings.Repeat("x", 100)
	put(t, filepath.Join(in.ContentPath, "Ma.Serie.S01E01.1080p-GRP.mkv"), big)
	old := filepath.Join(in.SeriesDir, "Season 01", "double.mkv")
	put(t, old, "double")
	in.Existing = map[[2]int][]string{{1, 1}: {old}}
	in.Covers = map[string][][2]int{old: {{1, 1}, {1, 2}}}
	in.Wanted = in.Wanted[:1]
	r, err := ImportEpisodes(in)
	if err != nil || len(r.Placed[0].Replaced) != 0 {
		t.Fatalf("%v %+v", err, r)
	}
	content(t, old, "double")

	// les deux épisodes arrivent dans le même pack : supprimé, compté une seule fois
	put(t, filepath.Join(in.ContentPath, "Ma.Serie.S01E02.1080p-GRP.mkv"), big+"2")
	in.Existing[[2]int{1, 2}] = []string{old}
	in.Wanted = append(in.Wanted, EpisodeRef{Season: 1, Number: 2, Title: "Titre B"})
	r, err = ImportEpisodes(in)
	if err != nil || len(r.Placed) != 2 || len(r.Placed[0].Replaced)+len(r.Placed[1].Replaced) != 1 {
		t.Fatalf("%v %+v", err, r)
	}
	if _, err := os.Stat(old); err == nil {
		t.Fatal("fichier double non supprimé")
	}
}
