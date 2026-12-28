package grab

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mediahub/internal/observe"
	"mediahub/internal/qbit"
	"mediahub/internal/torrent"
)

// Un pack moins bien noté qu'un épisode déjà en place : les épisodes manquants entrent, celui-là ne bouge pas.
func TestPackKeepsBetterEpisode(t *testing.T) {
	e, dir := seriesEnv(t)
	old := filepath.Join(dir, "Season 01", "ancien S01E01.mkv")
	os.MkdirAll(filepath.Dir(old), 0o755)
	os.WriteFile(old, []byte("mieux note"), 0o644)
	var mid int64
	_ = e.st.DB.QueryRow(`SELECT id FROM media WHERE kind='series'`).Scan(&mid)
	for _, q := range []string{
		`INSERT INTO media_file(media_id,src_id,relative_path,size,quality,release_group,scene_name,custom_format_score,languages,media_info,added_at,raw)
			VALUES(?,9001,'Season 01/ancien S01E01.mkv',10,'WEBDL-1080p','','',5000,'','','','{"quality":{"quality":{"id":3}}}')`,
		`UPDATE episode SET file_src_id=9001 WHERE media_id=? AND season=1 AND number=1`,
		`UPDATE episode SET air_date='2020-01-01' WHERE media_id=?`,
	} {
		if _, err := e.st.DB.Exec(q, mid); err != nil {
			t.Fatal(err)
		}
	}
	pack := scored(e.seriesCand("/a.torrent", "Ma.Serie.S01.1080p.WEB-DL-PACK", 1, nil), 100)
	if n, errs := e.svc.ProcessSeries(context.Background(), []observe.Candidate{pack}, map[int][]int{1: {2, 3}}, e.now); n != 1 || len(errs) != 0 {
		t.Fatalf("%d %v", n, errs)
	}
	dl := filepath.Join(e.root, "downloads", "Ma.Serie.S01.1080p.WEB-DL-PACK")
	os.MkdirAll(dl, 0o755)
	for _, k := range []string{"S01E01", "S01E02", "S01E03"} {
		os.WriteFile(filepath.Join(dl, "Ma.Serie."+k+".1080p.WEB-DL-PACK.mkv"), []byte(strings.Repeat("v", 5000)+k), 0o644)
	}
	hash, _ := torrent.InfoHash([]byte(torrentA))
	e.q.list["mh-series"] = []qbit.Torrent{{Hash: hash, Category: "mh-series", ContentPath: dl, State: "stalledUP", Progress: 1}}
	for i := 0; i < 2; i++ {
		e.now = e.now.Add(time.Minute)
		if err := e.svc.Track(context.Background(), e.now); err != nil {
			t.Fatal(err)
		}
	}
	if b, _ := os.ReadFile(old); string(b) != "mieux note" {
		t.Error("l'épisode mieux noté a été remplacé")
	}
	if m, _ := filepath.Glob(filepath.Join(dir, "Season 01", "*-PACK.mkv")); len(m) != 2 {
		t.Errorf("épisodes importés du pack : %v", m)
	}
	// au passage suivant, rien n'est repris : ni la même release, ni un pack qui n'améliore plus rien
	if n, _ := e.svc.ProcessSeries(context.Background(), []observe.Candidate{pack}, map[int][]int{1: {2, 3}}, e.now); n != 0 {
		t.Errorf("la même release a été reprise : %d", n)
	}
	worse := scored(e.seriesCand("/b.torrent", "Ma.Serie.S01.1080p.WEB-DL-AUTRE", 1, nil), 50)
	if why := e.svc.eligible(worse); !strings.HasPrefix(why, "pack qui n'apporte rien") {
		t.Errorf("pack moins bon sur une saison complète : %q", why)
	}
	// l'épisode 3 reste introuvable après le pack : un autre pack n'est pas pris pour lui
	if _, err := e.st.DB.Exec(`UPDATE episode SET file_src_id=0, air_date='2020-01-01' WHERE media_id=? AND season=1 AND number=3`, mid); err != nil {
		t.Fatal(err)
	}
	if why := e.svc.eligible(worse); !strings.HasPrefix(why, "pack qui n'apporte rien") {
		t.Errorf("second pack pour un épisode que le premier n'avait pas : %q", why)
	}
}
