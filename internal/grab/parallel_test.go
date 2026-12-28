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

// Une release mieux notée se télécharge à côté de celle en cours ; la moins bonne, finie après, n'est pas importée
// et son torrent reste dans qBittorrent.
func TestParallelKeepsBest(t *testing.T) {
	e, _ := seriesEnv(t)
	ctx := context.Background()
	cand := func(path, name string, score int) observe.Candidate {
		return scored(e.seriesCand(path, name, 1, []int{2}), score)
	}
	low := cand("/a.torrent", "Ma.Serie.S01E02.1080p.WEB-DL-BAS", 100)
	if n, errs := e.svc.Process(ctx, []observe.Candidate{low}, e.now); n != 1 || len(errs) != 0 {
		t.Fatalf("premier : %d %v", n, errs)
	}
	if n, _ := e.svc.Process(ctx, []observe.Candidate{cand("/b.torrent", "Ma.Serie.S01E02.1080p.WEB-DL-EGAL", 100)}, e.now); n != 0 {
		t.Fatal("à score égal, pas de second téléchargement")
	}
	e.now = e.now.Add(time.Minute)
	if n, errs := e.svc.Process(ctx, []observe.Candidate{cand("/b.torrent", "Ma.Serie.S01E02.1080p.WEB-DL-TOP", 300)}, e.now); n != 1 || len(errs) != 0 {
		t.Fatalf("meilleur : %d %v", n, errs)
	}
	done := func(torrentData, name string) qbit.Torrent {
		hash, _ := torrent.InfoHash([]byte(torrentData))
		dl := filepath.Join(e.root, "downloads", name)
		os.MkdirAll(dl, 0o755)
		os.WriteFile(filepath.Join(dl, name+".mkv"), []byte(strings.Repeat("v", 5000)+name), 0o644)
		return qbit.Torrent{Hash: hash, Category: "mh-series", ContentPath: dl, State: "stalledUP", Progress: 1}
	}
	track := func(list ...qbit.Torrent) {
		e.q.list["mh-series"] = list
		e.now = e.now.Add(time.Minute)
		if err := e.svc.Track(ctx, e.now); err != nil {
			t.Fatal(err)
		}
	}
	top := done(torrentB, "Ma.Serie.S01E02.1080p.WEB-DL-TOP")
	hashA, _ := torrent.InfoHash([]byte(torrentA))
	track(qbit.Torrent{Hash: hashA, Category: "mh-series", State: "downloading", Progress: 0.5}, top)
	track(done(torrentA, "Ma.Serie.S01E02.1080p.WEB-DL-BAS"), top)
	if e.count(`SELECT COUNT(*) FROM download WHERE state='imported' AND detail LIKE 'non importé%' AND title LIKE '%BAS'`) != 1 {
		t.Fatal("le moins bon doit sortir de la file")
	}
	if e.count(`SELECT COUNT(*) FROM media_file WHERE media_id=2 AND custom_format_score=300`) != 1 || e.count(`SELECT COUNT(*) FROM media_file WHERE media_id=2`) != 1 {
		t.Fatal("seul le meilleur fichier doit rester")
	}
	if len(e.q.deleted) != 0 {
		t.Fatalf("aucun torrent ne doit être supprimé : %v", e.q.deleted)
	}
}
