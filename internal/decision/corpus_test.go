package decision

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// Jeu de référence privé : export de Sonarr/Radarr (absent du dépôt, le test est alors ignoré).
const exportDir = "../../testdata/private/export"

type obj = map[string]any

func load(t *testing.T, rel string, v any) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(exportDir, rel))
	if err != nil {
		t.Skipf("export privé absent (%v)", err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatal(err)
	}
}

func num(o obj, k string) int {
	f, _ := o[k].(float64)
	return int(f)
}

func nested(o obj, ks ...string) obj {
	for _, k := range ks {
		m, _ := o[k].(obj)
		if m == nil {
			return obj{}
		}
		o = m
	}
	return o
}

var sonarrSources = map[string]int{"unknown": 0, "television": 1, "televisionraw": 2, "web": 3, "webrip": 4, "dvd": 5, "bluray": 6, "blurayraw": 7}
var radarrSources = map[string]int{"unknown": 0, "cam": 1, "telesync": 2, "telecine": 3, "workprint": 4, "dvd": 5, "tv": 6, "webdl": 7, "webrip": 8, "bluray": 9}
var modifiers = map[string]int{"none": 0, "regional": 1, "screener": 2, "rawhd": 3, "brdisk": 4, "remux": 5}

// releaseFromFile reconstruit l'entrée du moteur à partir des données déjà analysées par Sonarr/Radarr.
func releaseFromFile(f obj, original int, sources map[string]int) (Release, bool) {
	title, _ := f["sceneName"].(string)
	hasScene := true
	if title == "" {
		hasScene = false
		p, _ := f["relativePath"].(string)
		if p == "" {
			p, _ = f["path"].(string)
		}
		title = filepath.Base(strings.ReplaceAll(p, "\\", "/"))
		title = strings.TrimSuffix(title, filepath.Ext(title))
	}
	q := nested(f, "quality", "quality")
	r := Release{Title: title, OriginalLanguage: original}
	if p, _ := f["relativePath"].(string); p != "" {
		r.Filename = filepath.Base(strings.ReplaceAll(p, "\\", "/"))
	}
	r.Group, _ = f["releaseGroup"].(string)
	src, _ := q["source"].(string)
	r.Source = sources[strings.ToLower(src)]
	r.Resolution = num(q, "resolution")
	mod, _ := q["modifier"].(string)
	r.Modifier = modifiers[strings.ToLower(mod)]
	if ls, ok := f["languages"].([]any); ok {
		for _, l := range ls {
			r.Languages = append(r.Languages, num(l.(obj), "id"))
		}
	}
	return r, hasScene
}

func expectedIDs(f obj) []int {
	var ids []int
	if cs, ok := f["customFormats"].([]any); ok {
		for _, c := range cs {
			ids = append(ids, num(c.(obj), "id"))
		}
	}
	sort.Ints(ids)
	return ids
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

type tally struct{ total, okSet, okScore, withScene, withSceneOK int }

func runCorpus(t *testing.T, app string, files func(yield func(f obj, series obj))) {
	var raws []json.RawMessage
	load(t, app+"/customformat.json", &raws)
	var rb [][]byte
	for _, r := range raws {
		rb = append(rb, r)
	}
	eng, err := NewEngine(rb)
	if err != nil {
		t.Fatal(err)
	}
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
	sources := sonarrSources
	if app == "radarr" {
		sources = radarrSources
	}
	var tl tally
	shown := 0
	files(func(f obj, series obj) {
		rel, hasScene := releaseFromFile(f, num(nested(series, "originalLanguage"), "id"), sources)
		got := eng.Matching(rel)
		sort.Ints(got)
		want := expectedIDs(f)
		score := profiles[num(series, "qualityProfileId")].Score(got)
		tl.total++
		setOK := equalInts(got, want)
		if setOK {
			tl.okSet++
		}
		if score == num(f, "customFormatScore") {
			tl.okScore++
		}
		if hasScene {
			tl.withScene++
			if setOK {
				tl.withSceneOK++
			}
		}
		if !setOK && shown < 8 {
			shown++
			t.Logf("écart %s: %q groupe=%q langues=%v\n   attendu %v obtenu %v", app, rel.Title, rel.Group, rel.Languages, want, got)
		}
	})
	t.Logf("%s: %d fichiers · ensemble de formats identique %d · score identique %d · avec sceneName %d dont identiques %d · timeouts regex %d",
		app, tl.total, tl.okSet, tl.okScore, tl.withScene, tl.withSceneOK, eng.Stats.Timeouts)
	if tl.okSet != tl.total || tl.okScore != tl.total {
		t.Errorf("%s: formats identiques %d/%d, scores identiques %d/%d", app, tl.okSet, tl.total, tl.okScore, tl.total)
	}
}

func TestCorpusSonarr(t *testing.T) {
	var series []obj
	load(t, "sonarr/series.json", &series)
	runCorpus(t, "sonarr", func(yield func(f obj, s obj)) {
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
}

func TestCorpusRadarr(t *testing.T) {
	var movies []obj
	load(t, "radarr/movie.json", &movies)
	runCorpus(t, "radarr", func(yield func(f obj, s obj)) {
		for _, m := range movies {
			if _, ok := m["movieFile"].(obj); !ok {
				continue
			}
			// /movie ne contient pas les formats du fichier : on lit /moviefile?movieId=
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
