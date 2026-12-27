package importer

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mediahub/internal/naming"
)

func epEnv(t *testing.T, eps int) (root string, in EpisodeInput) {
	t.Helper()
	root = t.TempDir()
	known := map[[2]int]EpisodeRef{}
	var wanted []EpisodeRef
	for n := 1; n <= eps; n++ {
		e := EpisodeRef{Season: 1, Number: n, Title: "Titre " + string(rune('A'+n-1))}
		known[[2]int{1, n}] = e
		wanted = append(wanted, e)
	}
	in = EpisodeInput{
		SeriesDir: filepath.Join(root, "lib", "Ma Serie (2020)"), Wanted: wanted,
		Known:  func(s, n int) (EpisodeRef, bool) { e, ok := known[[2]int{s, n}]; return e, ok },
		Series: naming.Series{Title: "Ma Serie", Year: 2020},
		Naming: naming.Config{ColonReplacementFormat: 4, MultiEpisodeStyle: 5, ReplaceIllegalCharacters: false,
			StandardEpisodeFormat: "{Series TitleYear} - S{season:00}E{episode:00} - {Episode CleanTitle:90} {[Quality Full]}{-Release Group}",
			SeasonFolderFormat:    "Season {season:00}"},
		File:       naming.File{QualityName: "WEBDL-1080p", Version: 1, ReleaseGroup: "GRP"},
		StagingDir: filepath.Join(root, "lib", "_staging"),
		MinBytes:   10,
	}
	in.ContentPath = filepath.Join(root, "dl", "Ma.Serie.S01.1080p.WEB-DL-GRP")
	return
}

func put(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestEpisodePack(t *testing.T) {
	_, in := epEnv(t, 3)
	big := strings.Repeat("x", 100)
	for _, n := range []string{"01", "02", "03", "04"} {
		put(t, filepath.Join(in.ContentPath, "Ma.Serie.S01E"+n+".1080p.WEB-DL-GRP.mkv"), big+n)
	}
	put(t, filepath.Join(in.ContentPath, "Ma.Serie.S01E01.1080p.WEB-DL-GRP.fr.srt"), "sub")
	put(t, filepath.Join(in.ContentPath, "Sample", "sample.mkv"), big)

	// simulation : rien n'est écrit
	dry := in
	dry.DryRun = true
	r, err := ImportEpisodes(dry)
	if err != nil || len(r.Placed) != 3 || len(r.Skipped) != 1 {
		t.Fatalf("simulation: %v %+v", err, r)
	}
	if _, err := os.Stat(in.SeriesDir); err == nil {
		t.Fatal("la simulation ne doit rien créer")
	}
	want := "Ma Serie (2020) - S01E01 - Titre A [WEBDL-1080p]-GRP.mkv"
	if got := filepath.Base(r.Placed[0].Dest); got != want {
		t.Fatalf("nom %q, attendu %q", got, want)
	}

	r, err = ImportEpisodes(in)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range r.Placed {
		if !p.Linked {
			t.Errorf("%s : hardlink attendu", p.Dest)
		}
		if _, err := os.Stat(p.Dest); err != nil || !strings.Contains(p.Dest, "Season 01") {
			t.Errorf("destination absente ou hors du dossier de saison: %s", p.Dest)
		}
	}
	if len(r.Placed[0].Subs) != 1 || !strings.HasSuffix(r.Placed[0].Subs[0], "[WEBDL-1080p]-GRP.fr.srt") {
		t.Errorf("sous-titre: %v", r.Placed[0].Subs)
	}
	// idempotence
	r, err = ImportEpisodes(in)
	if err != nil || !r.Placed[0].Already {
		t.Fatalf("rejeu: %v %+v", err, r)
	}
}

func TestEpisodeQuarantine(t *testing.T) {
	big := strings.Repeat("x", 100)
	cases := map[string]func(in EpisodeInput){
		"épisode inconnu": func(in EpisodeInput) { put(t, filepath.Join(in.ContentPath, "Ma.Serie.S01E03E09.1080p-GRP.mkv"), big) },
		"nom illisible":   func(in EpisodeInput) { put(t, filepath.Join(in.ContentPath, "video.mkv"), big) },
		"doublon": func(in EpisodeInput) {
			put(t, filepath.Join(in.ContentPath, "Ma.Serie.S01E01.1080p-GRP.mkv"), big)
			put(t, filepath.Join(in.ContentPath, "Ma.Serie.S01E01.REPACK.1080p-GRP.mkv"), big+"y")
		},
		"archive seule": func(in EpisodeInput) { put(t, filepath.Join(in.ContentPath, "a.rar"), big) },
	}
	for name, setup := range cases {
		_, in := epEnv(t, 3)
		put(t, filepath.Join(in.ContentPath, "Ma.Serie.S01E02.1080p-GRP.mkv"), big) // un fichier valide à côté
		if name == "archive seule" {
			os.RemoveAll(in.ContentPath)
		}
		setup(in)
		_, err := ImportEpisodes(in)
		var q *ErrQuarantine
		if !errors.As(err, &q) {
			t.Errorf("%s : quarantaine attendue, obtenu %v", name, err)
		}
		if _, e := os.Stat(in.SeriesDir); e == nil {
			t.Errorf("%s : rien ne doit être écrit en cas de quarantaine", name)
		}
	}
}

func TestEpisodeUpgradeAndMulti(t *testing.T) {
	_, in := epEnv(t, 3)
	big := strings.Repeat("x", 100)
	put(t, filepath.Join(in.ContentPath, "Ma.Serie.S01E01E02.1080p.WEB-DL-GRP.mkv"), big)
	old := filepath.Join(in.SeriesDir, "Season 01", "Ma Serie (2020) - S01E01 - Titre A [HDTV-720p]-OLD.mkv")
	put(t, old, "ancien")
	in.Existing = map[[2]int][]string{{1, 1}: {old}}
	in.Wanted = in.Wanted[:2]
	r, err := ImportEpisodes(in)
	if err != nil || len(r.Placed) != 1 || len(r.Placed[0].Episodes) != 2 {
		t.Fatalf("%v %+v", err, r)
	}
	if _, err := os.Stat(old); err == nil {
		t.Error("l'ancien fichier doit avoir quitté la bibliothèque")
	}
	if len(r.Placed[0].Replaced) != 1 || r.Placed[0].Replaced[0] != old {
		t.Errorf("remplacés: %v", r.Placed[0].Replaced)
	}
	noAside(t, filepath.Dir(old))
}

func TestDangerousAndWorkDirs(t *testing.T) {
	_, in := epEnv(t, 3)
	big := strings.Repeat("x", 100)
	put(t, filepath.Join(in.ContentPath, "Ma.Serie.S01E01.1080p-GRP.mkv"), big)
	put(t, filepath.Join(in.ContentPath, "lisez-moi.exe"), "MZ")
	if _, err := ImportEpisodes(in); err == nil {
		t.Fatal("un exécutable doit mettre en quarantaine")
	}
	_, in2 := epEnv(t, 3)
	put(t, filepath.Join(in2.ContentPath, "Ma.Serie.S01E01.1080p-GRP.mkv"), big)
	put(t, filepath.Join(in2.ContentPath, "_UNPACK_", "Ma.Serie.S01E02.1080p-GRP.mkv"), big)
	r, err := ImportEpisodes(in2)
	if err != nil || len(r.Placed) != 1 {
		t.Fatalf("le dossier _UNPACK_ doit être ignoré: %v %+v", err, r)
	}
}

func TestAbsoluteNumberingImport(t *testing.T) {
	_, in := epEnv(t, 3)
	in.Series.Anime = true
	in.Naming.AnimeEpisodeFormat = in.Naming.StandardEpisodeFormat
	in.KnownAbs = func(a int) (EpisodeRef, bool) {
		if a >= 1 && a <= 3 {
			return EpisodeRef{Season: 1, Number: a, Absolute: a, Title: "T"}, true
		}
		return EpisodeRef{}, false
	}
	put(t, filepath.Join(in.ContentPath, "[Grp] Ma Serie - 02 [1080p].mkv"), strings.Repeat("x", 100))
	r, err := ImportEpisodes(in)
	if err != nil || len(r.Placed) != 1 || !strings.Contains(r.Placed[0].Dest, "S01E02") {
		t.Fatalf("%v %+v", err, r)
	}
	_, in2 := epEnv(t, 3)
	in2.Series.Anime = true
	in2.KnownAbs = in.KnownAbs
	put(t, filepath.Join(in2.ContentPath, "[Grp] Ma Serie - 99 [1080p].mkv"), strings.Repeat("x", 100))
	if _, err := ImportEpisodes(in2); err == nil {
		t.Fatal("épisode absolu inconnu : quarantaine attendue")
	}
}

// « Renommer les épisodes » décoché : le fichier garde le nom de la release, dans le dossier de sa saison.
func TestEpisodeKeepNames(t *testing.T) {
	_, in := epEnv(t, 1)
	put(t, filepath.Join(in.ContentPath, "Ma.Serie.S01E01.1080p.WEB-DL-GRP.mkv"), strings.Repeat("x", 100))
	in.KeepNames, in.DryRun = true, true
	r, err := ImportEpisodes(in)
	if err != nil || len(r.Placed) != 1 {
		t.Fatalf("%v %+v", err, r)
	}
	if want := filepath.Join(in.SeriesDir, "Season 01", "Ma.Serie.S01E01.1080p.WEB-DL-GRP.mkv"); r.Placed[0].Dest != want {
		t.Fatalf("destination %q, attendu %q", r.Placed[0].Dest, want)
	}
}

// Arc nommé : le numéro lu dans le fichier (« S02E01 ») est traduit avant de chercher l'épisode.
func TestEpisodeRenumber(t *testing.T) {
	_, in := epEnv(t, 3)
	in.Renumber = func(season int, eps, _ []int) (int, []int, bool) {
		if season != 2 {
			return 0, nil, false
		}
		return 1, []int{eps[0] + 2}, true
	}
	put(t, filepath.Join(in.ContentPath, "Ma.Serie.S02E01.1080p.WEB-DL-GRP.mkv"), strings.Repeat("x", 100))
	r, err := ImportEpisodes(in)
	if err != nil || len(r.Placed) != 1 || !strings.Contains(r.Placed[0].Dest, "S01E03") {
		t.Fatalf("%v %+v", err, r)
	}
}
