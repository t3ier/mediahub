package arrfixture

import (
	"os"
	"path/filepath"
	"testing"

	"mediahub/internal/store"
)

func write(t *testing.T, dir, rel, content string) {
	t.Helper()
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// fixture crée un mini export synthétique (aucune donnée personnelle).
func fixture(t *testing.T) string {
	d := t.TempDir()
	for _, app := range []string{"sonarr", "radarr"} {
		write(t, d, app+"/qualityprofile.json", `[{"id":1,"name":"VF","cutoff":7,"cutoffFormatScore":10000,"minFormatScore":100,"upgradeAllowed":true}]`)
		write(t, d, app+"/customformat.json", `[{"id":5,"name":"x265"},{"id":6,"name":"VOSTFR"}]`)
		write(t, d, app+"/config_naming.json", `{"renameEpisodes":true}`)
	}
	write(t, d, "sonarr/series.json", `[{"id":10,"title":"Serie Test","sortTitle":"serie test","year":2020,"tmdbId":1,"tvdbId":2,"path":"/data/Series/Serie Test","qualityProfileId":1,"monitored":true,"statistics":{"sizeOnDisk":1000}}]`)
	write(t, d, "sonarr/episodes/10.json", `[{"id":100,"seasonNumber":1,"episodeNumber":1,"title":"Pilote","episodeFileId":500,"monitored":true},{"id":101,"seasonNumber":1,"episodeNumber":2,"title":"Suite","episodeFileId":0}]`)
	write(t, d, "sonarr/episodefiles/10.json", `[{"id":500,"relativePath":"Season 1/e1.mkv","size":42,"customFormatScore":1500,"quality":{"quality":{"name":"WEBDL-1080p"}},"languages":[{"name":"French"}],"mediaInfo":{"resolution":"1920x1080"}}]`)
	write(t, d, "radarr/movie.json", `[{"id":7,"title":"Film Test","sortTitle":"film test","year":2019,"tmdbId":3,"path":"/data/Films/Film Test","qualityProfileId":1,"sizeOnDisk":2000,"movieFile":{"id":9,"relativePath":"f.mkv","size":2000,"quality":{"quality":{"name":"Bluray-1080p"}}}},{"id":8,"title":"Sans fichier","sortTitle":"sans fichier","path":"/data/Films/x"}]`)
	return d
}

func TestImport(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	dir := fixture(t)
	for i := 0; i < 2; i++ { // idempotent : le deuxième import donne le même résultat
		sum, err := Import(st, dir)
		if err != nil {
			t.Fatal(err)
		}
		want := Summary{Series: 1, Episodes: 2, SeriesFiles: 1, Movies: 2, MovieFiles: 1, Profiles: 2, CustomFormats: 4, Configs: 2}
		if sum != want {
			t.Fatalf("import %d: %+v, attendu %+v", i, sum, want)
		}
	}
	var score int
	var langs string
	if err := st.DB.QueryRow(`SELECT custom_format_score, languages FROM media_file WHERE src_id = 500`).Scan(&score, &langs); err != nil || score != 1500 || langs != "French" {
		t.Fatalf("fichier: %v %d %q", err, score, langs)
	}
}

func TestImportMissingExportFails(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	defer st.Close()
	if _, err := Import(st, t.TempDir()); err == nil {
		t.Fatal("un dossier vide doit échouer")
	}
}
