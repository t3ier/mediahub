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

func (e *env) multiCand(path, title string, seasons []int, score int) observe.Candidate {
	c := e.seriesCand(path, title, 0, nil)
	c.Result.Seasons = seasons
	c.Result.Score = score
	return c
}

func (e *env) addSeason2(t *testing.T) {
	t.Helper()
	for n := 1; n <= 2; n++ {
		if _, err := e.st.DB.Exec(`INSERT INTO episode(media_id,src_id,season,number,title,monitored) VALUES(2,?,2,?,?,1)`, 200+n, n, "Suite"); err != nil {
			t.Fatal(err)
		}
	}
}

// Trois niveaux comparés : pack de plusieurs saisons, pack d'une saison, épisode.
func TestSeriesPlanThreeLevels(t *testing.T) {
	e, _ := seriesEnv(t)
	wanted := map[int][]int{1: {1, 2, 3}, 2: {1, 2}}
	multi := e.multiCand("/a.torrent", "S01-S02", []int{1, 2}, 100)
	s2 := scored(e.seriesCand("/b.torrent", "S02", 2, nil), 200)
	s2e1 := scored(e.seriesCand("/m", "S02E01", 2, []int{1}), 300)
	s1e2 := scored(e.seriesCand("/m", "S01E02", 1, []int{2}), 150)
	s1e1 := scored(e.seriesCand("/m", "S01E01", 1, []int{1}), 50)
	s1 := scored(e.seriesCand("/b.torrent", "S01", 1, nil), 100) // pas meilleur que le pack de plusieurs saisons
	p := e.svc.PlanSeries([]observe.Candidate{s1e1, s1, s2e1, s1e2, s2, multi}, wanted)
	if len(p.Multi) != 1 || p.Multi[0].Item.Title != "S01-S02" {
		t.Fatalf("pack de plusieurs saisons attendu : %+v", p.Multi)
	}
	if sp := p.Seasons[1]; sp.Pack != nil || len(sp.Episodes) != 1 || sp.Episodes[0].Item.Title != "S01E02" {
		t.Errorf("saison 1 : seul l'épisode 2 surclasse le pack de plusieurs saisons : %+v", sp)
	}
	if sp := p.Seasons[2]; sp.Pack == nil || sp.Pack.Item.Title != "S02" || len(sp.Episodes) != 1 || sp.Episodes[0].Item.Title != "S02E01" {
		t.Errorf("saison 2 : pack de saison puis épisode 1 : %+v", sp)
	}
	// chaque saison a un pack meilleur : le pack de plusieurs saisons est abandonné
	s1top := scored(e.seriesCand("/b.torrent", "S01.top", 1, nil), 400)
	p = e.svc.PlanSeries([]observe.Candidate{multi, s1top, s2}, wanted)
	if len(p.Multi) != 0 || p.Seasons[1].Pack == nil || p.Seasons[2].Pack == nil {
		t.Errorf("packs de saison seuls attendus : %+v", p)
	}
	// le pack de plusieurs saisons est le meilleur partout : lui seul
	p = e.svc.PlanSeries([]observe.Candidate{scored(multi, 900), s1top, s2, s2e1}, wanted)
	if len(p.Multi) != 1 || p.Seasons[1].Pack != nil || p.Seasons[2].Pack != nil || len(p.Seasons[2].Episodes) != 0 {
		t.Errorf("pack de plusieurs saisons seul attendu : %+v", p)
	}
	// un pack dont la plupart des saisons ne sont pas demandées est ignoré
	p = e.svc.PlanSeries([]observe.Candidate{e.multiCand("/a.torrent", "S01-S05", []int{1, 2, 3, 4, 5}, 900), s2}, wanted)
	if len(p.Multi) != 0 || p.Seasons[2].Pack == nil {
		t.Errorf("pack débordant sur des saisons non demandées : %+v", p)
	}
	// une intégrale surtout demandée est prise, pour les seules saisons demandées
	all := e.multiCand("/a.torrent", "S01-S03", []int{1, 2, 3}, 900)
	p = e.svc.PlanSeries([]observe.Candidate{all}, wanted)
	if len(p.Multi) != 1 || len(p.Multi[0].Result.Seasons) != 2 || len(all.Result.Seasons) != 3 {
		t.Errorf("intégrale limitée aux saisons demandées : %+v", p)
	}
	// sans aucun pack : épisode par épisode
	p = e.svc.PlanSeries([]observe.Candidate{s1e1, s1e2, s2e1}, wanted)
	if len(p.Multi) != 0 || len(p.Seasons[1].Episodes) != 2 || len(p.Seasons[2].Episodes) != 1 {
		t.Errorf("épisodes seuls attendus : %+v", p)
	}
}

// Chaîne complète : le pack de plusieurs saisons est importé, puis le pack de la saison 2 remplace ses fichiers,
// puis l'épisode S02E01 remplace celui du pack de saison.
func TestSeriesMultiSeasonChain(t *testing.T) {
	e, dir := seriesEnv(t)
	e.addSeason2(t)
	wanted := map[int][]int{1: {1, 2, 3}, 2: {1, 2}}
	multi := e.multiCand("/a.torrent", "Ma.Serie.S01-S02.1080p.WEB-DL-MUL", []int{1, 2}, 100)
	s2 := scored(e.seriesCand("/b.torrent", "Ma.Serie.S02.1080p.WEB-DL-SAI", 2, nil), 200)
	s2e1 := scored(e.seriesCand("/m", "Ma.Serie.S02E01.1080p.WEB-DL-TOP", 2, []int{1}), 300)
	n, errs := e.svc.ProcessSeries(context.Background(), []observe.Candidate{s2e1, s2, multi}, wanted, e.now)
	if n != 3 || len(errs) != 0 {
		t.Fatalf("téléchargements = %d %v (attendu 3)", n, errs)
	}
	if e.count(`SELECT COUNT(*) FROM download WHERE seasons='[1,2]' AND season IS NULL AND after_id=0`) != 1 {
		t.Fatal("pack de plusieurs saisons mal enregistré")
	}
	if e.count(`SELECT COUNT(*) FROM download d JOIN download p ON p.id=d.after_id WHERE d.season=2 AND d.episodes='[]' AND p.seasons='[1,2]'`) != 1 {
		t.Fatal("le pack de la saison 2 doit dépendre du pack de plusieurs saisons")
	}
	if e.count(`SELECT COUNT(*) FROM download d JOIN download p ON p.id=d.after_id WHERE d.episodes='[1]' AND p.season=2 AND p.episodes='[]'`) != 1 {
		t.Fatal("l'épisode S02E01 doit dépendre du pack de la saison 2")
	}
	// une autre release de la saison 1 pendant que le pack de plusieurs saisons est en cours : écartée
	if why := e.svc.overlap(e.seriesCand("/b.torrent", "Ma.Serie.S01.autre", 1, nil)); why == "" {
		t.Error("un pack de plusieurs saisons en cours doit bloquer un autre téléchargement de ses saisons")
	}
	write := func(p string) {
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(strings.Repeat("v", 5000)+p), 0o644)
	}
	dl := filepath.Join(e.root, "downloads")
	dMulti := filepath.Join(dl, "Ma.Serie.S01-S02.1080p.WEB-DL-MUL")
	for _, k := range []string{"S01E01", "S01E02", "S01E03", "S02E01", "S02E02"} {
		write(filepath.Join(dMulti, "Saison "+k[2:3], "Ma.Serie."+k+".1080p.WEB-DL-MUL.mkv"))
	}
	dS2 := filepath.Join(dl, "Ma.Serie.S02.1080p.WEB-DL-SAI")
	for _, k := range []string{"S02E01", "S02E02"} {
		write(filepath.Join(dS2, "Ma.Serie."+k+".1080p.WEB-DL-SAI.mkv"))
	}
	fEp := filepath.Join(dl, "Ma.Serie.S02E01.1080p.WEB-DL-TOP.mkv")
	write(fEp)
	hashA, _ := torrent.InfoHash([]byte(torrentA))
	hashB, _ := torrent.InfoHash([]byte(torrentB))
	var hashM string
	_ = e.st.DB.QueryRow(`SELECT info_hash FROM download WHERE episodes='[1]'`).Scan(&hashM)
	// tout est terminé en même temps : les imports se font dans l'ordre de la chaîne, un niveau par passage
	e.q.list["mh-series"] = []qbit.Torrent{
		{Hash: hashM, Category: "mh-series", ContentPath: fEp, State: "stalledUP", Progress: 1},
		{Hash: hashB, Category: "mh-series", ContentPath: dS2, State: "stalledUP", Progress: 1},
		{Hash: hashA, Category: "mh-series", ContentPath: dMulti, State: "stalledUP", Progress: 1},
	}
	for i := 0; i < 4; i++ {
		e.now = e.now.Add(time.Minute)
		if err := e.svc.Track(context.Background(), e.now); err != nil {
			t.Fatal(err)
		}
	}
	if n := e.count(`SELECT COUNT(*) FROM download WHERE state='imported'`); n != 3 {
		var detail string
		rows, _ := e.st.DB.Query(`SELECT title||' : '||state||' '||detail FROM download`)
		for rows.Next() {
			var s string
			rows.Scan(&s)
			detail += "\n" + s
		}
		rows.Close()
		t.Fatalf("téléchargements importés = %d, attendu 3%s", n, detail)
	}
	glob := func(season, pat string) int {
		m, _ := filepath.Glob(filepath.Join(dir, season, pat))
		return len(m)
	}
	if glob("Season 01", "*-MUL.mkv") != 3 {
		t.Error("la saison 1 doit venir du pack de plusieurs saisons")
	}
	if glob("Season 02", "*S02E02*-SAI.mkv") != 1 || glob("Season 02", "*-MUL.mkv") != 0 {
		t.Error("la saison 2 doit venir du pack de saison, qui remplace les fichiers du pack de plusieurs saisons")
	}
	if glob("Season 02", "*S02E01*-TOP.mkv") != 1 || glob("Season 02", "*S02E01*-SAI.mkv") != 0 {
		t.Error("l'épisode S02E01 doit venir de la release isolée")
	}
	if n := e.count(`SELECT COUNT(*) FROM episode WHERE media_id=2 AND file_src_id<>0`); n != 5 {
		t.Errorf("épisodes rattachés = %d, attendu 5", n)
	}
}
