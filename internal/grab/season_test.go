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

func scored(c observe.Candidate, score int) observe.Candidate { c.Result.Score = score; return c }

// Un pack de saison et un épisode isolé mieux noté : le pack est importé d'abord, puis l'épisode le remplace.
func TestSeasonPackThenBetterEpisode(t *testing.T) {
	e, dir := seriesEnv(t)
	pack := scored(e.seriesCand("/a.torrent", "Ma.Serie.S01.1080p.WEB-DL-GRP", 1, nil), 100)
	ep2 := scored(e.seriesCand("/b.torrent", "Ma.Serie.S01E02.1080p.WEB-DL-TOP", 1, []int{2}), 300)
	ep1 := scored(e.seriesCand("/m", "Ma.Serie.S01E01.1080p.WEB-DL-BAS", 1, []int{1}), 50)
	n, errs := e.svc.ProcessSeason(context.Background(), []observe.Candidate{ep1, ep2, pack}, []int{1, 2, 3}, e.now)
	if n != 2 || len(errs) != 0 {
		t.Fatalf("téléchargements = %d %v (attendu : le pack et l'épisode 2)", n, errs)
	}
	if e.count(`SELECT COUNT(*) FROM download d JOIN download p ON p.id=d.after_id WHERE d.episodes='[2]' AND p.episodes='[]'`) != 1 {
		t.Fatal("l'épisode 2 doit dépendre du pack (after_id)")
	}
	hashA, _ := torrent.InfoHash([]byte(torrentA))
	hashB, _ := torrent.InfoHash([]byte(torrentB))
	dlPack := filepath.Join(e.root, "downloads", "Ma.Serie.S01.1080p.WEB-DL-GRP")
	os.MkdirAll(dlPack, 0o755)
	for _, k := range []string{"01", "02", "03"} {
		os.WriteFile(filepath.Join(dlPack, "Ma.Serie.S01E"+k+".1080p.WEB-DL-GRP.mkv"), []byte(strings.Repeat("v", 5000)+k), 0o644)
	}
	dlEp := filepath.Join(e.root, "downloads", "Ma.Serie.S01E02.1080p.WEB-DL-TOP.mkv")
	os.WriteFile(dlEp, []byte(strings.Repeat("w", 6000)), 0o644)
	state := func(eps string) string {
		var s string
		_ = e.st.DB.QueryRow(`SELECT state FROM download WHERE episodes=?`, eps).Scan(&s)
		return s
	}
	// l'épisode finit avant le pack : il attend
	epT := qbit.Torrent{Hash: hashB, Category: "mh-series", ContentPath: dlEp, State: "stalledUP", Progress: 1}
	e.q.list["mh-series"] = []qbit.Torrent{epT, {Hash: hashA, Category: "mh-series", State: "downloading", Progress: 0.5}}
	e.now = e.now.Add(time.Minute)
	if err := e.svc.Track(context.Background(), e.now); err != nil {
		t.Fatal(err)
	}
	if s := state("[2]"); s != "completed" {
		t.Fatalf("épisode avant le pack : état %s, attendu completed (import en attente)", s)
	}
	// le pack finit : importé ; au passage suivant l'épisode le remplace
	e.q.list["mh-series"] = []qbit.Torrent{epT, {Hash: hashA, Category: "mh-series", ContentPath: dlPack, State: "stalledUP", Progress: 1}}
	for i := 0; i < 2; i++ {
		e.now = e.now.Add(time.Minute)
		if err := e.svc.Track(context.Background(), e.now); err != nil {
			t.Fatal(err)
		}
	}
	if state("[]") != "imported" || state("[2]") != "imported" {
		t.Fatalf("états : pack=%s épisode=%s", state("[]"), state("[2]"))
	}
	if m, _ := filepath.Glob(filepath.Join(dir, "Season 01", "*S01E02*-TOP.mkv")); len(m) != 1 {
		t.Error("l'épisode 2 doit venir de la release isolée")
	}
	if m, _ := filepath.Glob(filepath.Join(dir, "Season 01", "*S01E02*-GRP.mkv")); len(m) != 0 {
		t.Error("le fichier du pack pour l'épisode 2 doit avoir été remplacé")
	}
	if n := e.count(`SELECT COUNT(*) FROM episode WHERE media_id=2 AND file_src_id<>0`); n != 3 {
		t.Errorf("épisodes rattachés = %d", n)
	}
	if n := e.count(`SELECT custom_format_score FROM media_file f JOIN episode ep ON ep.file_src_id=f.src_id AND ep.media_id=f.media_id WHERE ep.number=2`); n != 300 {
		t.Errorf("score de l'épisode 2 = %d", n)
	}
}

func TestSeasonPlan(t *testing.T) {
	e, _ := seriesEnv(t)
	pack := scored(e.seriesCand("/a.torrent", "S01", 1, nil), 100)
	lows := scored(e.seriesCand("/a.torrent", "S01E01.bas", 1, []int{1}), 100) // score égal : le pack suffit
	// sans pack : la meilleure release de chaque épisode
	p := e.svc.PlanSeason([]observe.Candidate{lows, scored(e.seriesCand("/b.torrent", "S01E01.haut", 1, []int{1}), 200), scored(e.seriesCand("/b.torrent", "S01E02", 1, []int{2}), 10)}, []int{1, 2, 3})
	if p.Pack != nil || len(p.Episodes) != 2 || p.Episodes[0].Result.Score != 200 {
		t.Fatalf("sans pack : %+v", p)
	}
	// pack et épisodes pas meilleurs : pack seul
	if p = e.svc.PlanSeason([]observe.Candidate{pack, lows}, []int{1, 2, 3}); p.Pack == nil || len(p.Episodes) != 0 {
		t.Fatalf("pack seul attendu : %+v", p)
	}
	// tous les épisodes demandés sont meilleurs que le pack : le pack est inutile
	var eps []observe.Candidate
	for n := 1; n <= 3; n++ {
		eps = append(eps, scored(e.seriesCand("/b.torrent", "ep", 1, []int{n}), 500))
	}
	if p = e.svc.PlanSeason(append(eps, pack), []int{1, 2, 3}); p.Pack != nil || len(p.Episodes) != 3 {
		t.Fatalf("épisodes seuls attendus : %+v", p)
	}
	// meilleur score mais qualité inférieure : ne remplace pas le pack
	e.svc.QualityIndex = func(c observe.Candidate) int { return c.Result.QualityID }
	low := scored(e.seriesCand("/b.torrent", "S01E03.720p", 1, []int{3}), 900)
	low.Result.QualityID = 1
	if p = e.svc.PlanSeason([]observe.Candidate{pack, low}, []int{1, 2, 3}); p.Pack == nil || len(p.Episodes) != 0 {
		t.Fatalf("une qualité inférieure ne doit pas remplacer le pack : %+v", p)
	}
}

// La priorité de l'indexeur passe avant le score : à qualité égale, des épisodes mieux notés d'un indexeur moins
// prioritaire ne remplacent pas le pack de l'indexeur préféré ; une meilleure qualité, si.
func TestIndexerPriorityBeforeScore(t *testing.T) {
	e, _ := seriesEnv(t)
	e.svc.Priority = map[string]int{"Prefere": 2, "Public": 3}
	e.svc.QualityIndex = func(c observe.Candidate) int { return c.Result.QualityID }
	from := func(indexer string, c observe.Candidate, quality int) observe.Candidate {
		c.Item.Indexer, c.Result.QualityID = indexer, quality
		return c
	}
	pack := from("Prefere", scored(e.seriesCand("/a.torrent", "S01", 1, nil), 2000), 3)
	var eps []observe.Candidate
	for n := 1; n <= 3; n++ {
		eps = append(eps, from("Public", scored(e.seriesCand("/b.torrent", "ep", 1, []int{n}), 2900), 3))
	}
	if p := e.svc.PlanSeason(append(eps, pack), []int{1, 2, 3}); p.Pack == nil || len(p.Episodes) != 0 {
		t.Fatalf("pack de l'indexeur préféré attendu : %+v", p)
	}
	for i := range eps {
		eps[i].Result.QualityID = 4
	}
	if p := e.svc.PlanSeason(append(eps, pack), []int{1, 2, 3}); p.Pack != nil || len(p.Episodes) != 3 {
		t.Fatalf("meilleure qualité : épisodes attendus : %+v", p)
	}
}
