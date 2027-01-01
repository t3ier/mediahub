package jobs

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"mediahub/internal/renumber"
	"mediahub/internal/tmdb"
)

type fauxSaisons struct{ base, rangs []tmdb.Episode }

func (f fauxSaisons) Episodes(context.Context, int) ([]tmdb.Episode, error) { return f.base, nil }
func (f fauxSaisons) Saisons(context.Context, int, string) ([]tmdb.Episode, string, error) {
	return f.rangs, "g", nil
}

// Dossier passé aux saisons de diffusion : les épisodes changent de saison et leurs fichiers sont déplacés et renommés, même quand
// le nom visé est encore pris par un fichier qui doit bouger à son tour (épisodes sans titre distinct).
func TestAlignSeasonsRenomme(t *testing.T) {
	r := newRunner(t, time.Now(), "")
	db, root := r.Store.DB, filepath.ToSlash(t.TempDir())
	dir := root + "/Solo"
	db.Exec(`INSERT INTO arr_config(app,name,json) VALUES('sonarr','config_naming',?)`, `{"animeEpisodeFormat":"S{season:00}E{episode:00} - {Episode CleanTitle:90}","standardEpisodeFormat":"S{season:00}E{episode:00} - {Episode CleanTitle:90}","seasonFolderFormat":"Season {season:00}"}`)
	db.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,path,raw,series_type,monitored,tmdb_id) VALUES(1,'series',1,'Solo','solo',?,'{}','anime',1,7)`, dir)
	var f fauxSaisons
	// saison 1 : 1 à 4, saison 2 : 1 et 2 ; rangés ensuite en 1, 2 | 3, 4 | 5, 6
	for i := 1; i <= 6; i++ {
		s, n := 1, i
		if i > 4 {
			s, n = 2, i-4
		}
		date := fmt.Sprintf("2024-01-%02d", i)
		f.base = append(f.base, tmdb.Episode{ID: i, Season: s, Number: n, Title: "Chapitre", AirDate: date})
		f.rangs = append(f.rangs, tmdb.Episode{ID: i, Season: (i + 1) / 2, Number: (i+1)%2 + 1, Title: "Chapitre", AirDate: date})
		rel := fmt.Sprintf("Season %02d/S%02dE%02d - Chapitre.mkv", s, s, n)
		p := filepath.Join(dir, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(fmt.Sprint("ep", i)), 0o644)
		db.Exec(`INSERT INTO episode(media_id,src_id,season,number,title,air_date,monitored,file_src_id) VALUES(1,?,?,?,'Chapitre',?,1,?)`, -i, s, n, date, 10+i)
		db.Exec(`INSERT INTO media_file(media_id,src_id,relative_path,quality,raw) VALUES(1,?,?,'WEBDL-1080p','{}')`, 10+i, rel)
	}
	if err := renumber.SetMode(db, root, renumber.TVDB); err != nil {
		t.Fatal(err)
	}
	if left := r.alignSeasons(context.Background(), f); left != "" {
		t.Fatalf("en attente : %s", left)
	}
	for i := 1; i <= 6; i++ {
		rel := fmt.Sprintf("Season %02d/S%02dE%02d - Chapitre.mkv", (i+1)/2, (i+1)/2, (i+1)%2+1)
		if b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel))); err != nil || string(b) != fmt.Sprint("ep", i) {
			t.Errorf("épisode %d : %s %q %v", i, rel, b, err)
		}
		var got string
		if db.QueryRow(`SELECT relative_path FROM media_file WHERE src_id=?`, 10+i).Scan(&got); got != rel {
			t.Errorf("base, épisode %d : %s", i, got)
		}
	}
	if len(renumber.ToRename(db)) != 0 {
		t.Error("série encore à renommer")
	}
}
