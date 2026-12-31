package grab

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"mediahub/internal/observe"
)

// animeSim : un anime de deux saisons de trois épisodes (absolus 1 à 6), avec un titre d'origine et un titre propre à la
// saison 2. scores : score du fichier en place de chaque épisode de la saison 2 (0 : pas de fichier).
func animeSim(t *testing.T, stype string, scores [3]int) (*env, func(n int) string) {
	e, dir := seriesEnv(t)
	db := e.st.DB
	must := func(_ any, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.Exec(`UPDATE media SET series_type=?, raw='{"alternateTitles":[{"title":"Titre Japonais","sceneSeasonNumber":-1},{"title":"Titre Japonais Rising","sceneSeasonNumber":2}]}' WHERE id=2`, stype))
	for n := 1; n <= 3; n++ {
		must(db.Exec(`INSERT INTO episode(media_id,src_id,season,number,title,monitored) VALUES(2,?,2,?,?,1)`, 200+n, n, "Suite "+string(rune('A'+n-1))))
	}
	must(db.Exec(`UPDATE episode SET air_date='2020-01-01', absolute=(season-1)*3+number`))
	must(db.Exec(`UPDATE arr_config SET json=replace(json,'"animeEpisodeFormat":""','"animeEpisodeFormat":"{Series TitleYear} - S{season:00}E{episode:00} - {absolute:000} {[Quality Full]}{-Release Group}"') WHERE name='config_naming'`))
	os.MkdirAll(filepath.Join(dir, "Season 01"), 0o755)
	os.MkdirAll(filepath.Join(dir, "Season 02"), 0o755)
	file := func(n int) string { return filepath.Join(dir, "Season 02", fmt.Sprintf("ancien S02E%02d.mkv", n)) }
	// la saison 1 a déjà ses fichiers : aucun cas ne doit y toucher
	for n := 1; n <= 3; n++ {
		os.WriteFile(filepath.Join(dir, "Season 01", fmt.Sprintf("ancien S01E%02d.mkv", n)), []byte("ancien"), 0o644)
		must(db.Exec(`INSERT INTO media_file(media_id,src_id,relative_path,size,quality,custom_format_score,raw) VALUES(2,?,?,10,'WEBDL-1080p',100,'{"quality":{"quality":{"id":5}},"customFormats":[]}')`,
			8000+n, fmt.Sprintf("Season 01/ancien S01E%02d.mkv", n)))
		must(db.Exec(`UPDATE episode SET file_src_id=? WHERE media_id=2 AND season=1 AND number=?`, 8000+n, n))
	}
	for i, sc := range scores {
		n := i + 1
		if sc == 0 {
			continue
		}
		os.WriteFile(file(n), []byte("ancien"), 0o644)
		must(db.Exec(`INSERT INTO media_file(media_id,src_id,relative_path,size,quality,custom_format_score,raw) VALUES(2,?,?,10,'WEBDL-1080p',?,'{"quality":{"quality":{"id":5}},"customFormats":[]}')`,
			9000+n, fmt.Sprintf("Season 02/ancien S02E%02d.mkv", n), sc))
		must(db.Exec(`UPDATE episode SET file_src_id=? WHERE media_id=2 AND season=2 AND number=?`, 9000+n, n))
	}
	return e, file
}

// Simulations d'import : chaque forme de nom, d'anime ou de série ordinaire, dans chaque état de la saison visée. Une release notée 300 arrive
// pour la saison 2 ; seuls les épisodes visés qui n'ont pas de fichier, ou un fichier moins bien noté, sont remplacés, et
// jamais un épisode d'une autre saison.
func TestSimulationsImport(t *testing.T) {
	states := map[string][3]int{
		"saison vide":             {0, 0, 0},
		"fichiers mieux notés":    {500, 500, 500},
		"fichiers moins bien":     {50, 50, 50},
		"un seul épisode présent": {500, 0, 0},
		"mélange":                 {500, 50, 0},
	}
	type sim struct {
		name, title string
		eps         []int // épisodes de la saison 2 visés par la décision (nil : toute la saison)
		files       []string
		aimed       []int
	}
	// série ordinaire : mêmes états, noms à numéros de saison ; un numéro absolu n'y est jamais rangé
	ordinary := []sim{
		{"épisode", "Ma.Serie.S02E02.1080p.WEB-DL-GRP", []int{2}, []string{"Ma.Serie.S02E02.1080p.WEB-DL-GRP.mkv"}, []int{2}},
		{"pack", "Ma.Serie.S02.1080p.WEB-DL-GRP", nil,
			[]string{"Ma.Serie.S02E01.1080p.WEB-DL-GRP.mkv", "Ma.Serie.S02E02.1080p.WEB-DL-GRP.mkv", "Ma.Serie.S02E03.1080p.WEB-DL-GRP.mkv"}, []int{1, 2, 3}},
		{"pack, numéros 2x01", "Ma.Serie.S02.1080p.WEB-DL-GRP", nil, []string{"Ma Serie - 2x01 - Un.mkv", "Ma Serie - 2x02 - Deux.mkv", "Ma Serie - 2x03 - Trois.mkv"}, []int{1, 2, 3}},
		{"pack, numéros 201", "Ma.Serie.S02.1080p.WEB-DL-GRP", nil, []string{"Ma.Serie.201.Un.mkv", "Ma.Serie.202.Deux.mkv", "Ma.Serie.203.Trois.mkv"}, []int{1, 2, 3}},
		{"pack avec un bonus hors saison", "Ma.Serie.S02.1080p.WEB-DL-GRP", nil,
			[]string{"Ma.Serie.S02E01.1080p.WEB-DL-GRP.mkv", "Ma.Serie.S02E02.1080p.WEB-DL-GRP.mkv", "Ma.Serie.S02E03.1080p.WEB-DL-GRP.mkv", "Ma.Serie.S01E01.1080p.WEB-DL-GRP.mkv"}, []int{1, 2, 3}},
	}
	cases := []sim{
		{"épisode, titre de la saison", "[Grp] Titre Japonais Rising - 02 [1080p]", []int{2}, []string{"[Grp] Titre Japonais Rising - 02 [1080p].mkv"}, []int{2}},
		{"épisode, numéro absolu", "[Grp] Ma Serie - 05 [1080p]", []int{2}, []string{"[Grp] Ma Serie - 05 [1080p].mkv"}, []int{2}},
		{"épisode, absolu sous S01", "Ma Serie S01E05 VOSTFR 1080p WEB-GRP", []int{2}, []string{"Ma Serie S01E05 VOSTFR 1080p WEB-GRP.mkv"}, []int{2}},
		{"épisode, numéro de saison", "Ma.Serie.S02E02.1080p.WEB-DL-GRP", []int{2}, []string{"Ma.Serie.S02E02.1080p.WEB-DL-GRP.mkv"}, []int{2}},
		{"pack, numéros de saison", "Ma.Serie.S02.1080p.WEB-DL-GRP", nil,
			[]string{"Ma.Serie.S02E01.1080p.WEB-DL-GRP.mkv", "Ma.Serie.S02E02.1080p.WEB-DL-GRP.mkv", "Ma.Serie.S02E03.1080p.WEB-DL-GRP.mkv"}, []int{1, 2, 3}},
		{"pack ordinaire, fichiers au titre de la saison", "Ma.Serie.S02.MULTi.1080p.WEB-DL-GRP", nil,
			[]string{"[Grp] Titre Japonais Rising - 01 [1080p].mkv", "[Grp] Titre Japonais Rising - 02 [1080p].mkv", "[Grp] Titre Japonais Rising - 03 [1080p].mkv"}, []int{1, 2, 3}},
		{"pack, titre de la saison", "[Grp] Titre Japonais Rising (01-03) [1080p]", []int{1, 2, 3},
			[]string{"[Grp] Titre Japonais Rising - 01 [1080p].mkv", "[Grp] Titre Japonais Rising - 02 [1080p].mkv", "[Grp] Titre Japonais Rising - 03 [1080p].mkv"}, []int{1, 2, 3}},
		{"pack, numéros absolus", "[Grp] Ma Serie 04-06 [1080p]", nil,
			[]string{"[Grp] Ma Serie - 04 [1080p].mkv", "[Grp] Ma Serie - 05 [1080p].mkv", "[Grp] Ma Serie - 06 [1080p].mkv"}, []int{1, 2, 3}},
	}
	type run struct {
		stype string
		sim
	}
	var all []run
	for _, c := range cases {
		all = append(all, run{"anime", c})
	}
	for _, c := range ordinary {
		all = append(all, run{"standard", c})
	}
	for sname, scores := range states {
		for _, c := range all {
			t.Run(sname+"/"+c.stype+"/"+c.name, func(t *testing.T) {
				e, file := animeSim(t, c.stype, scores)
				cand := scored(e.seriesCand("/a.torrent", c.title, 2, c.eps), 300)
				n, errs := e.svc.Process(context.Background(), []observe.Candidate{cand}, e.now)
				if n != 1 {
					// rien à gagner : la release n'est pas prise
					for _, k := range c.aimed {
						if sc := scores[k-1]; sc == 0 || sc < 300 {
							t.Fatalf("release non prise alors que l'épisode %d est à améliorer (%v)", k, errs)
						}
					}
					return
				}
				state, detail := e.arrive(c.title, c.files...)
				aimed := map[int]bool{}
				for _, k := range c.aimed {
					aimed[k] = true
				}
				for k := 1; k <= 3; k++ {
					var src int64
					_ = e.st.DB.QueryRow(`SELECT file_src_id FROM episode WHERE media_id=2 AND season=2 AND number=?`, k).Scan(&src)
					old := scores[k-1]
					switch {
					case aimed[k] && old < 300:
						if src >= 0 {
							t.Errorf("S02E%02d devait recevoir la release (%s : %s)", k, state, detail)
						}
						if old > 0 && there(file(k)) {
							t.Errorf("S02E%02d : l'ancien fichier moins bien noté est resté", k)
						}
					case old > 0:
						if src != int64(9000+k) || !there(file(k)) {
							t.Errorf("S02E%02d : le fichier en place ne devait pas être touché (%s : %s)", k, state, detail)
						}
					default:
						if src != 0 {
							t.Errorf("S02E%02d n'était pas visé et a reçu un fichier (%s : %s)", k, state, detail)
						}
					}
				}
				if got := e.count(`SELECT COUNT(*) FROM episode WHERE media_id=2 AND season=1 AND file_src_id BETWEEN 8001 AND 8003`); got != 3 {
					t.Errorf("la saison 1 a été touchée : %d épisode(s) intact(s) sur 3 (%s : %s)", got, state, detail)
				}
			})
		}
	}
}
