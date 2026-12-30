package decide

import (
	"slices"
	"strings"
	"testing"

	"mediahub/internal/decision"
	"mediahub/internal/feed"
	"mediahub/internal/match"
)

// Le bonus d'indexeur compte comme un format personnalisé, pour la release comme pour le fichier en place.
func TestBonusCompte(t *testing.T) {
	p, err := decision.ParseProfile([]byte(`{"id":1,"upgradeAllowed":true,"minFormatScore":100,"cutoffFormatScore":10000,"minUpgradeFormatScore":300,"cutoff":1,"items":[{"quality":{"id":1,"name":"WEBDL-1080p","resolution":1080},"allowed":true}],"formatItems":[{"format":1,"score":2550}]}`))
	if err != nil {
		t.Fatal(err)
	}
	q := decision.QualityModel{ID: 1, Revision: decision.Revision{Version: 1}}
	for _, c := range []struct {
		score, fichier int
		refus          bool
	}{{2850, 0, false}, {2850, 300, true}, {2550, 0, true}, {2800, 0, true}, {3150, 300, false}} {
		files := diskFiles(p, []*FileRef{nil, {QualityID: 1, Version: 1, Formats: []int{1}, Bonus: c.fichier}})
		if got := p.CheckDiskUpgrade(decision.Settings{NoScoreDrop: true}, files, q, c.score, func(int) string { return "" }) != nil; got != c.refus {
			t.Errorf("%+v : refus=%v", c, got)
		}
	}
}

// Épisode : 50 points de format et 200 de bonus passent un minimum de 100. Un double épisode dont l'un manque dit lequel.
func TestBonusEpisode(t *testing.T) {
	p, err := decision.ParseProfile([]byte(`{"id":1,"minFormatScore":100,"items":[{"quality":{"id":3,"name":"WEBDL-1080p","resolution":1080},"allowed":true}],"formatItems":[{"format":1,"score":50}]}`))
	if err != nil {
		t.Fatal(err)
	}
	eng, err := decision.NewEngine([][]byte{[]byte(`{"id":1,"name":"WEB","specifications":[{"name":"Titre","implementation":"ReleaseTitleSpecification","negate":false,"required":false,"fields":[{"name":"value","value":"WEB"}]}]}`)})
	if err != nil {
		t.Fatal(err)
	}
	var lib match.Library
	if err := lib.AddSeries([]byte(`{"id":7,"title":"Ma Serie","cleanTitle":"maserie","qualityProfileId":1,"runtime":45}`)); err != nil {
		t.Fatal(err)
	}
	e := &Env{Lib: &lib, Bonus: map[string]int{"favori": 200}, Sonarr: &App{Profiles: map[int]*decision.Profile{1: p}, Engine: eng,
		QualityN: map[string]int{"WEBDL-1080p": 3}, QualityI: map[int]string{3: "WEBDL-1080p"}, Formats: map[int]string{1: "WEB"}},
		Episodes: func(_, _ int, nums []int) (out []EpisodeRef) {
			for _, n := range nums {
				if n < 7 {
					out = append(out, EpisodeRef{Title: "x", Runtime: 45})
				}
			}
			return
		}}
	one := func(title, indexer string) *Result {
		return e.DecideSeries(feed.Item{Title: title, Indexer: indexer, Size: 1 << 30})
	}
	const title = "Ma.Serie.S01E05.1080p.WEB-DL.x264-GRP"
	if r := one(title, "favori"); r == nil || !r.Approved() || r.Score != 50 || r.Bonus != 200 {
		t.Errorf("50 + 200 contre 100 : %+v", r)
	}
	if r := one(title, "autre"); r == nil || r.Approved() {
		t.Errorf("50 contre 100 : %+v", r)
	}
	if r := one("Ma.Serie.S01E06E07.1080p.WEB-DL.x264-GRP", "favori"); r == nil || !slices.ContainsFunc(r.Rejections, func(x decision.Rejection) bool { return strings.HasSuffix(x.Message, ": S01E07") }) {
		t.Errorf("épisode absent : %+v", r)
	}
}
