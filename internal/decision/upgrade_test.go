package decision

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

const testProfile = `{"id":1,"name":"Test","cutoff":7,"cutoffFormatScore":10000,"minFormatScore":0,"minUpgradeFormatScore":10,"upgradeAllowed":true,
 "items":[
  {"quality":{"id":1},"items":[],"allowed":true},
  {"id":1000,"name":"720p","items":[{"quality":{"id":5},"allowed":true},{"quality":{"id":14},"allowed":true}],"allowed":true},
  {"quality":{"id":7},"items":[],"allowed":true}],
 "formatItems":[{"format":44,"score":500},{"format":45,"score":-100},{"format":46,"score":10005}]}`

func mustProfile(t *testing.T, mutate func(map[string]any)) *Profile {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(testProfile), &m); err != nil {
		t.Fatal(err)
	}
	if mutate != nil {
		mutate(m)
	}
	b, _ := json.Marshal(m)
	p, err := ParseProfile(b)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestIsUpgradable(t *testing.T) {
	p := mustProfile(t, nil)
	s := Settings{}
	sd, w720, rip720, bd := QualityModel{ID: 1}, QualityModel{ID: 5}, QualityModel{ID: 14}, QualityModel{ID: 7}
	cases := []struct {
		name  string
		cur   QualityModel
		curF  []int
		next  QualityModel
		nextF []int
		want  RejectReason
	}{
		{"meilleure qualité sous le cutoff", sd, nil, w720, nil, RejectNone},
		{"qualité inférieure", w720, nil, sd, []int{46}, RejectBetterQuality},
		{"WEBDL et WEBRip 720p sont dans le même groupe : même rang", w720, nil, rip720, nil, RejectCustomFormatScore},
		{"même qualité, score meilleur d'assez", w720, nil, rip720, []int{44}, RejectNone},
		{"même qualité, gros gain de score", mustQ(5), []int{44}, mustQ(14), []int{44, 45, 46}, RejectNone},
		{"même qualité, score identique", w720, []int{44}, w720, []int{44}, RejectCustomFormatScore},
		{"même qualité, score plus bas", w720, []int{44}, w720, nil, RejectCustomFormatScore},
		{"qualité cutoff atteinte, pas d'upgrade de qualité", bd, nil, bd, nil, RejectCustomFormatScore},
		{"cutoff de score atteint", bd, []int{46}, bd, []int{46, 44}, RejectCustomFormatCutoff},
	}
	for _, c := range cases {
		if got := p.up(s, c.cur, c.curF, c.next, c.nextF); got != c.want {
			t.Errorf("%s: %v, attendu %v", c.name, got, c.want)
		}
	}

	// gain minimum : +5 alors que le minimum est 10
	p2 := mustProfile(t, func(m map[string]any) {
		m["formatItems"] = []any{map[string]any{"format": 44, "score": 5}, map[string]any{"format": 45, "score": 100}}
	})
	if got := p2.up(s, w720, nil, w720, []int{44}); got != RejectMinCustomFormatScore {
		t.Errorf("gain sous le minimum: %v", got)
	}
	if got := p2.up(s, w720, nil, w720, []int{45}); got != RejectNone {
		t.Errorf("gain suffisant: %v", got)
	}

	// upgrades interdits
	p3 := mustProfile(t, func(m map[string]any) { m["upgradeAllowed"] = false })
	if got := p3.up(s, w720, nil, w720, []int{46}); got != RejectUpgradesNotAllowed {
		t.Errorf("upgrades interdits: %v", got)
	}

	// proper : accepté seulement si les propers sont préférés
	proper := QualityModel{ID: 5, Revision: Revision{Version: 2}}
	if got := p.up(Settings{PreferPropers: true}, w720, nil, proper, nil); got != RejectNone {
		t.Errorf("proper préféré: %v", got)
	}
	if got := p.up(Settings{PreferPropers: false}, w720, nil, proper, nil); got != RejectCustomFormatScore {
		t.Errorf("proper ignoré: %v", got)
	}
	if got := p.up(Settings{PreferPropers: true}, proper, nil, w720, nil); got != RejectBetterRevision {
		t.Errorf("révision inférieure: %v", got)
	}
}

func TestRejectQualityCutoff(t *testing.T) {
	// la qualité actuelle atteint le cutoff : une meilleure qualité n'est plus un upgrade
	p := mustProfile(t, func(m map[string]any) { m["cutoff"] = 5 })
	if got := p.up(Settings{}, QualityModel{ID: 5}, nil, QualityModel{ID: 7}, nil); got != RejectQualityCutoff {
		t.Errorf("%v, attendu RejectQualityCutoff", got)
	}
}

func mustQ(id int) QualityModel { return QualityModel{ID: id} }

func TestCutoffNotMet(t *testing.T) {
	p := mustProfile(t, nil)
	if !p.QualityCutoffNotMet(QualityModel{ID: 5}, nil) {
		t.Error("720p est sous le cutoff 1080p")
	}
	if p.QualityCutoffNotMet(QualityModel{ID: 7}, nil) {
		t.Error("1080p atteint le cutoff")
	}
	if !p.cut(QualityModel{ID: 7}, []int{44}) {
		t.Error("score 500 < 10000 : cutoff de formats non atteint")
	}
	if p.cut(QualityModel{ID: 7}, []int{46}) {
		t.Error("score 10005 >= 10000 : cutoff atteint")
	}
	// sans upgrade autorisé, le cutoff devient la première qualité autorisée et le score minimum
	p2 := mustProfile(t, func(m map[string]any) { m["upgradeAllowed"] = false })
	if p2.cut(QualityModel{ID: 1}, nil) {
		t.Error("upgrades interdits : tout est « atteint » dès la première qualité et le score minimum")
	}
}

// Valide QualityCutoffNotMet contre le champ qualityCutoffNotMet que Sonarr/Radarr renvoient pour chaque fichier.
func TestQualityCutoffAgainstCorpus(t *testing.T) {
	check := func(app string, files func(yield func(f, owner obj))) {
		var profRaw []json.RawMessage
		load(t, app+"/qualityprofile.json", &profRaw)
		profiles := map[int]*Profile{}
		for _, r := range profRaw {
			p, err := ParseProfile(r)
			if err != nil {
				t.Fatal(err)
			}
			profiles[p.ID] = p
		}
		var total, ok int
		files(func(f, owner obj) {
			q := nested(f, "quality")
			cur := QualityModel{ID: num(nested(q, "quality"), "id"),
				Revision: Revision{Version: num(nested(q, "revision"), "version"), Real: num(nested(q, "revision"), "real")}}
			want, _ := f["qualityCutoffNotMet"].(bool)
			total++
			if profiles[num(owner, "qualityProfileId")].QualityCutoffNotMet(cur, nil) == want {
				ok++
			} else if total-ok <= 5 {
				t.Logf("écart %s: qualité %d profil %d attendu %v", app, cur.ID, num(owner, "qualityProfileId"), want)
			}
		})
		t.Logf("%s: qualityCutoffNotMet identique pour %d/%d fichiers", app, ok, total)
		if ok != total {
			t.Errorf("%s: %d écarts sur %d fichiers", app, total-ok, total)
		}
	}
	var series, movies []obj
	load(t, "sonarr/series.json", &series)
	check("sonarr", func(yield func(f, owner obj)) {
		for _, s := range series {
			var files []obj
			b, err := os.ReadFile(filepath.Join(exportDir, "sonarr/episodefiles", strconv.Itoa(num(s, "id"))+".json"))
			if err != nil {
				continue
			}
			json.Unmarshal(b, &files)
			for _, f := range files {
				yield(f, s)
			}
		}
	})
	load(t, "radarr/movie.json", &movies)
	check("radarr", func(yield func(f, owner obj)) {
		for _, m := range movies {
			var files []obj
			b, err := os.ReadFile(filepath.Join(exportDir, "radarr/moviefiles", strconv.Itoa(num(m, "id"))+".json"))
			if err != nil {
				continue
			}
			json.Unmarshal(b, &files)
			for _, f := range files {
				yield(f, m)
			}
		}
	})
}

// Écart voulu avec Sonarr/Radarr (plan §13 E3.1) : jamais de baisse de score, sauf différence minimale négative.
func TestNoScoreDrop(t *testing.T) {
	// formats : 44 = +500, 45 = -100 ; qualité 5 (720p) < 7 (Bluray), cutoff = 7
	mk := func(min int) *Profile {
		return mustProfile(t, func(m map[string]any) { m["minUpgradeFormatScore"] = min })
	}
	faithful, strict := Settings{}, Settings{NoScoreDrop: true}
	cur, better := QualityModel{ID: 5}, QualityModel{ID: 7}
	hi, lo, none := []int{44}, []int{45}, []int(nil) // +500, -100, 0

	// fidèle à Sonarr : une meilleure qualité passe malgré la baisse de score
	if mk(10).up(faithful, cur, hi, better, lo) != RejectNone {
		t.Fatal("mode fidèle : la baisse de score doit passer")
	}
	cases := []struct {
		name        string
		min         int
		curF, nextF []int
		want        RejectReason
	}{
		{"baisse de 600 refusée (min 10)", 10, hi, lo, RejectScoreDrop},
		{"baisse refusée (min 0)", 0, hi, none, RejectScoreDrop},
		{"score égal : meilleure qualité = mise à niveau (min 10)", 10, hi, hi, RejectNone},
		{"score égal (min 0)", 0, none, none, RejectNone},
		{"hausse de score acceptée", 10, lo, hi, RejectNone},
	}
	for _, c := range cases {
		if got := mk(c.min).up(strict, cur, c.curF, better, c.nextF); got != c.want {
			t.Errorf("%s : %v, attendu %v", c.name, got, c.want)
		}
	}
	// tolérance négative : 500 → 400 (baisse de 100)
	p := mk(-200)
	if got := p.up(strict, cur, hi, better, []int{44, 45}); got != RejectNone {
		t.Errorf("min −200, baisse de 100 : %v", got)
	}
	// 500 → -100 (baisse de 600) refusée même avec −200
	if got := p.up(strict, cur, hi, better, lo); got != RejectScoreDrop {
		t.Errorf("min −200, baisse de 600 : %v", got)
	}
	// limite exacte de la tolérance : baisse de 600 (500 → −100)
	if mk(-600).up(strict, cur, hi, better, lo) != RejectNone {
		t.Error("min −600 : baisse de 600 tolérée")
	}
	if mk(-599).up(strict, cur, hi, better, lo) != RejectScoreDrop {
		t.Error("min −599 : baisse de 600 refusée")
	}
}

// up et cut : les mêmes décisions, à partir des formats.
func (p *Profile) up(s Settings, cur QualityModel, curF []int, next QualityModel, nextF []int) RejectReason {
	return p.IsUpgradable(s, cur, p.Score(curF), next, p.Score(nextF))
}
func (p *Profile) cut(cur QualityModel, f []int) bool { return p.CutoffNotMet(cur, p.Score(f), nil) }
