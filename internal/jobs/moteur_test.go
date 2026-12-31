package jobs

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"mediahub/internal/feed"
	"mediahub/internal/grab"
	"mediahub/internal/observe"
	"mediahub/internal/parser"
	"mediahub/internal/search"
)

// Jeu d'essai du moteur, entièrement inventé (aucun titre, indexeur ni réglage réel) : une petite bibliothèque, un
// profil, trois indexeurs avec leur bonus, et des releases nommées comme celles que rendent les indexeurs. Il rejoue
// toute la chaîne d'une recherche : règles relues de la base, décision sur chaque release, puis ordre de choix.
const (
	moteurFormats = `[
	 {"id":1,"name":"MULTi","regex":"\\bMULTI\\b","score":2000},
	 {"id":2,"name":"VFF","regex":"\\b(VFF|TRUEFRENCH)\\b","score":600},
	 {"id":3,"name":"HEVC","regex":"\\b(x265|HEVC)\\b","score":50},
	 {"id":4,"name":"Edition soignee","regex":"\\bSOIGNEE\\b","score":1300},
	 {"id":5,"name":"Petit plus","regex":"\\bPLUS\\b","score":500}]`
	moteurQualites = `[[3,"WEBDL-1080p",1080,"webdl"],[7,"Bluray-1080p",1080,"bluray"],[18,"WEBDL-2160p",2160,"webdl"],[19,"Bluray-2160p",2160,"bluray"]]`
)

type moteurCas struct {
	media   string
	sorties [][2]string    // nom de la release, indexeur
	choix   map[int]string // gain exigé pour descendre de définition → release choisie ("" : aucune acceptable)
}

var moteurJeu = []moteurCas{
	{"gros écart de score : la définition inférieure passe quand le gain atteint le seuil du profil", [][2]string{
		{"Le.Voyage.Imaginaire.2020.MULTi.VFF.2160p.BluRay.x265-GRP", "Prive"},
		{"Le Voyage Imaginaire 2020 MULTi VFF SOIGNEE 1080p BluRay x265-AUTRE", "Anime"}},
		map[int]string{1000: "Le Voyage Imaginaire 2020 MULTi VFF SOIGNEE 1080p BluRay x265-AUTRE", 2000: "Le.Voyage.Imaginaire.2020.MULTi.VFF.2160p.BluRay.x265-GRP"}},
	{"petit écart : la meilleure définition reste", [][2]string{
		{"La.Riviere.Sans.Nom.2018.MULTi.VFF.2160p.BluRay.x265-GRP", "Prive"},
		{"La.Riviere.Sans.Nom.2018.MULTi.VFF.PLUS.1080p.WEB.x265-GRP", "Prive"}},
		map[int]string{1000: "La.Riviere.Sans.Nom.2018.MULTi.VFF.2160p.BluRay.x265-GRP", 2000: "La.Riviere.Sans.Nom.2018.MULTi.VFF.2160p.BluRay.x265-GRP"}},
	{"même release sur deux indexeurs : le bonus départage", [][2]string{
		{"Un.Hiver.A.Quai.2021.MULTi.VFF.1080p.WEB.x265-GRP", "Public"},
		{"Un.Hiver.A.Quai.2021.MULTi.VFF.1080p.WEB.x265-GRP", "Prive"}},
		map[int]string{1000: "Prive", 2000: "Prive"}},
	{"aucune release en français : rien n'est acceptable", [][2]string{
		{"Le.Dernier.Phare.2019.1080p.WEB.H264-GRP", "Public"}},
		map[int]string{1000: "", 2000: ""}},
}

// moteurBase écrit la bibliothèque et les règles en base, comme le fait l'application.
func moteurBase(t *testing.T, r *Runner, gain int) {
	t.Helper()
	exec := func(q string, a ...any) {
		t.Helper()
		if _, err := r.Store.DB.Exec(q, a...); err != nil {
			t.Fatal(err)
		}
	}
	var formats []struct {
		ID    int
		Name  string
		Regex string
		Score int
	}
	var qualites [][]any
	if err := json.Unmarshal([]byte(moteurFormats), &formats); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(moteurQualites), &qualites); err != nil {
		t.Fatal(err)
	}
	var items, defs, scores []map[string]any
	for i, q := range qualites {
		quality := map[string]any{"id": q[0], "name": q[1], "resolution": q[2], "source": q[3], "modifier": "none"}
		items = append(items, map[string]any{"quality": quality, "items": []any{}, "allowed": true})
		defs = append(defs, map[string]any{"quality": quality, "title": q[1], "weight": i + 1, "minSize": 0, "maxSize": 400, "preferredSize": 395, "id": i + 1})
	}
	for _, f := range formats {
		scores = append(scores, map[string]any{"format": f.ID, "name": f.Name, "score": f.Score})
	}
	profil := map[string]any{"id": 1, "name": "Essai", "upgradeAllowed": true, "cutoff": 19, "cutoffFormatScore": 10000, "minFormatScore": 100,
		"minUpgradeFormatScore": 300, "mhDownGap": gain, "mhUpGap": -400, "mhFloor": 720, "mhPackShare": 50, "items": items, "formatItems": scores,
		"language": map[string]any{"id": -1, "name": "Any"}}
	js := func(v any) string {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	var indexeurs []map[string]any
	for _, x := range []struct {
		nom   string
		bonus int
	}{{"Prive", 300}, {"Anime", 200}, {"Public", 0}} {
		indexeurs = append(indexeurs, map[string]any{"name": x.nom, "implementation": "Torznab", "fields": []map[string]any{{"name": "mhBonus", "value": x.bonus}}})
	}
	for _, app := range []string{"radarr", "sonarr"} {
		exec(`INSERT INTO quality_profile(app,src_id,name,cutoff,cutoff_format_score,min_format_score,min_upgrade_format_score,upgrade_allowed,raw) VALUES(?,1,'Essai',19,10000,100,300,1,?)`, app, js(profil))
		for _, f := range formats {
			exec(`INSERT INTO custom_format(app,src_id,name,raw) VALUES(?,?,?,?)`, app, f.ID, f.Name, js(map[string]any{"id": f.ID, "name": f.Name, "specifications": []map[string]any{
				{"name": f.Name, "implementation": "ReleaseTitleSpecification", "negate": false, "required": true, "fields": []map[string]any{{"name": "value", "value": f.Regex}}}}}))
		}
		exec(`INSERT INTO arr_config(app,name,json) VALUES(?,'qualitydefinition',?)`, app, js(defs))
		exec(`INSERT INTO arr_config(app,name,json) VALUES(?,'indexer',?)`, app, js(indexeurs))
	}
	for i, m := range [][2]string{{"Le Voyage Imaginaire", "2020"}, {"La Rivière sans nom", "2018"}, {"Un hiver à quai", "2021"}, {"Le Dernier Phare", "2019"}} {
		year, _ := strconv.Atoi(m[1])
		raw := js(map[string]any{"id": i + 1, "title": m[0], "cleanTitle": parser.CleanMovieTitle(m[0]), "year": year, "qualityProfileId": 1, "runtime": 110, "monitored": true,
			"status": "released", "minimumAvailability": "released"})
		exec(`INSERT INTO media(kind,src_id,title,sort_title,year,path,monitored,raw) VALUES('movie',?,?,?,?,?,1,?)`, i+1, m[0], strings.ToLower(m[0]), year, "/films/"+m[0], raw)
	}
}

func TestMoteurBibliotheque(t *testing.T) {
	for _, gain := range []int{1000, 2000} {
		r := newRunner(t, time.Now(), "")
		r.Cfg.Automation.Mode = grab.ModeDryRun
		moteurBase(t, r, gain)
		env, err := observe.LoadEnv(r.Store.DB)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range moteurJeu {
			var rs []search.Result
			for i, s := range c.sorties {
				seed := 10
				it := feed.Item{Title: s[0], Indexer: s[1], Size: 8 << 30, Seeders: &seed}
				res := env.Decide(it)
				if res == nil || res.Kind != "movie" {
					t.Fatalf("%s : release non rattachée à un film : %q", c.media, s[0])
				}
				rs = append(rs, search.Result{ID: fmt.Sprint(i), Item: it, Res: res})
			}
			choix := ""
			if o := r.Order(rs); len(o) > 0 {
				n, _ := strconv.Atoi(o[0])
				choix = c.sorties[n][0]
				if c.choix[gain] == "Prive" { // même nom sur deux indexeurs : c'est l'indexeur qui dit laquelle
					choix = c.sorties[n][1]
				}
			}
			if choix != c.choix[gain] {
				t.Errorf("gain %d, %s :\n  choisi   %q\n  attendu  %q", gain, c.media, choix, c.choix[gain])
			}
		}
	}
}

// Les décisions elles-mêmes : qualité, score des formats, bonus d'indexeur et motif de refus.
func TestMoteurDecisions(t *testing.T) {
	r := newRunner(t, time.Now(), "")
	moteurBase(t, r, 1000)
	env, err := observe.LoadEnv(r.Store.DB)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		titre, indexeur, qualite string
		score, bonus             int
		refus                    string
	}{
		{"Le.Voyage.Imaginaire.2020.MULTi.VFF.2160p.BluRay.x265-GRP", "Prive", "Bluray-2160p", 2650, 300, ""},
		{"Le Voyage Imaginaire 2020 MULTi VFF SOIGNEE 1080p BluRay x265-AUTRE", "Anime", "Bluray-1080p", 3950, 200, ""},
		{"La.Riviere.Sans.Nom.2018.MULTi.VFF.PLUS.1080p.WEB.x265-GRP", "Prive", "WEBDL-1080p", 3150, 300, ""},
		{"Un.Hiver.A.Quai.2021.MULTi.VFF.1080p.WEB.x265-GRP", "Public", "WEBDL-1080p", 2650, 0, ""},
		{"Le.Dernier.Phare.2019.1080p.WEB.H264-GRP", "Public", "WEBDL-1080p", 0, 0, "CustomFormatMinimumScore"},
	} {
		res := env.Decide(feed.Item{Title: c.titre, Indexer: c.indexeur, Size: 8 << 30})
		if res == nil {
			t.Errorf("%s : non reconnue", c.titre)
			continue
		}
		refus := ""
		if len(res.Rejections) > 0 {
			refus = res.Rejections[0].Code
		}
		if res.Quality != c.qualite || res.Score != c.score || res.Bonus != c.bonus || refus != c.refus {
			t.Errorf("%s (%s) : %s, score %d, bonus %d, refus %q", c.titre, c.indexeur, res.Quality, res.Score, res.Bonus, refus)
		}
	}
}
