package decide

import (
	"bufio"
	"encoding/json"
	"os"
	"sort"
	"strings"
	"testing"

	"mediahub/internal/decision"
	"mediahub/internal/feed"
	"mediahub/internal/match"
)

const priv = "../../testdata/private/"

func readJSON(t *testing.T, rel string, v any) {
	t.Helper()
	b, err := os.ReadFile(priv + rel)
	if err != nil {
		t.Skipf("export privé absent (%v)", err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("%s: %v", rel, err)
	}
}

func loadApp(t *testing.T, app string) *App {
	var formats []json.RawMessage
	readJSON(t, "export/"+app+"/customformat.json", &formats)
	var fb [][]byte
	names := map[int]string{}
	for _, f := range formats {
		fb = append(fb, f)
		var h struct {
			ID   int    `json:"id"`
			Name string `json:"name"`
		}
		_ = json.Unmarshal(f, &h)
		names[h.ID] = h.Name
	}
	eng, err := decision.NewEngine(fb)
	if err != nil {
		t.Fatal(err)
	}
	var profs []json.RawMessage
	readJSON(t, "export/"+app+"/qualityprofile.json", &profs)
	profiles := map[int]*decision.Profile{}
	for _, r := range profs {
		p, err := decision.ParseProfile(r)
		if err != nil {
			t.Fatal(err)
		}
		profiles[p.ID] = p
	}
	var defs []json.RawMessage
	readJSON(t, "export/"+app+"/qualitydefinition.json", &defs)
	rawDefs, _ := json.Marshal(defs)
	sizes, err := decision.ParseQualitySizes(rawDefs)
	if err != nil {
		t.Fatal(err)
	}
	qn, qi := map[string]int{}, map[int]string{}
	for _, d := range defs {
		var h struct {
			Quality struct {
				ID   int    `json:"id"`
				Name string `json:"name"`
			} `json:"quality"`
		}
		_ = json.Unmarshal(d, &h)
		qn[h.Quality.Name] = h.Quality.ID
		qi[h.Quality.ID] = h.Quality.Name
	}
	return &App{Profiles: profiles, Engine: eng, Sizes: sizes, QualityN: qn, QualityI: qi, Formats: names}
}

type fileJSON struct {
	ID      int `json:"id"`
	Quality struct {
		Quality struct {
			ID int `json:"id"`
		} `json:"quality"`
		Revision struct {
			Version int `json:"version"`
			Real    int `json:"real"`
		} `json:"revision"`
	} `json:"quality"`
	CustomFormats []struct {
		ID int `json:"id"`
	} `json:"customFormats"`
}

func (f fileJSON) ref() *FileRef {
	r := &FileRef{QualityID: f.Quality.Quality.ID, Version: f.Quality.Revision.Version, Real: f.Quality.Revision.Real}
	for _, c := range f.CustomFormats {
		r.Formats = append(r.Formats, c.ID)
	}
	return r
}

func testEnv(t *testing.T) *Env {
	t.Helper()
	var lib match.Library
	var series, movies []json.RawMessage
	readJSON(t, "export/sonarr/series.json", &series)
	readJSON(t, "export/radarr/movie.json", &movies)
	for _, s := range series {
		if err := lib.AddSeries(s); err != nil {
			t.Fatal(err)
		}
	}
	for _, m := range movies {
		if err := lib.AddMovie(m); err != nil {
			t.Fatal(err)
		}
	}
	env := &Env{Lib: &lib, Sonarr: loadApp(t, "sonarr"), Radarr: loadApp(t, "radarr"),
		MinSeeders: map[string]int{}, MultiLang: map[string][]int{}}

	var idx []struct {
		Name   string `json:"name"`
		Fields []struct {
			Name  string          `json:"name"`
			Value json.RawMessage `json:"value"`
		} `json:"fields"`
	}
	readJSON(t, "export/sonarr/indexer.json", &idx)
	for _, i := range idx {
		for _, f := range i.Fields {
			switch f.Name {
			case "minimumSeeders":
				var n int
				_ = json.Unmarshal(f.Value, &n)
				env.MinSeeders[i.Name] = n
			case "multiLanguages":
				var l []int
				_ = json.Unmarshal(f.Value, &l)
				env.MultiLang[i.Name] = l
			}
		}
	}

	type ep struct {
		Season  int    `json:"seasonNumber"`
		Number  int    `json:"episodeNumber"`
		Title   string `json:"title"`
		Runtime int    `json:"runtime"`
		FileID  int    `json:"episodeFileId"`
	}
	cache := map[int]struct {
		eps   []ep
		files map[int]*FileRef
	}{}
	env.Episodes = func(seriesID, season int, numbers []int) []EpisodeRef {
		c, ok := cache[seriesID]
		if !ok {
			var eps []ep
			var files []fileJSON
			readJSON(t, "export/sonarr/episodes/"+itoa(seriesID)+".json", &eps)
			readJSON(t, "export/sonarr/episodefiles/"+itoa(seriesID)+".json", &files)
			c.eps, c.files = eps, map[int]*FileRef{}
			for _, f := range files {
				c.files[f.ID] = f.ref()
			}
			cache[seriesID] = c
		}
		var out []EpisodeRef
		for _, e := range c.eps {
			if e.Season != season {
				continue
			}
			for _, n := range numbers {
				if e.Number == n {
					out = append(out, EpisodeRef{Title: e.Title, Runtime: e.Runtime, File: c.files[e.FileID]})
				}
			}
		}
		return out
	}
	env.MovieFile = func(movieID int) *FileRef {
		var files []fileJSON
		readJSON(t, "export/radarr/moviefiles/"+itoa(movieID)+".json", &files)
		if len(files) == 0 {
			return nil
		}
		return files[0].ref()
	}
	return env
}

func itoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// category ramène un message de rejet de Sonarr/Radarr à un code mediahub.
func category(msg string) string {
	switch {
	case strings.HasPrefix(msg, "Unknown Series"), strings.HasPrefix(msg, "Unknown Movie"), strings.Contains(msg, "matches an alias for series"):
		return "UnknownMedia"
	case strings.HasSuffix(msg, "is not wanted in profile"):
		return decision.RejQualityNotWanted
	case strings.HasPrefix(msg, "Custom Formats "):
		return decision.RejMinimumScore
	case strings.Contains(msg, "is smaller than minimum"):
		return decision.RejBelowMinimumSize
	case strings.Contains(msg, "is larger than maximum"):
		return decision.RejAboveMaximumSize
	case strings.Contains(msg, "meets cutoff"), strings.Contains(msg, "meets quality cutoff"):
		return decision.RejDiskCutoffMet
	case strings.Contains(msg, "equal or higher Custom Format score"):
		return decision.RejDiskScore
	case strings.Contains(msg, "equal or higher preference"):
		return decision.RejDiskHigherPreference
	case strings.Contains(msg, "Custom Format cutoff"):
		return decision.RejDiskScoreCutoff
	case strings.Contains(msg, "score increment"):
		return decision.RejDiskScoreIncrement
	case strings.Contains(msg, "Not enough seeders"):
		return "MinimumSeeders"
	}
	return "?" + msg
}

func codes(in []string) string {
	seen := map[string]bool{}
	for _, c := range in {
		seen[c] = true
	}
	var out []string
	for c := range seen {
		out = append(out, c)
	}
	sort.Strings(out)
	return strings.Join(out, ",")
}

type snapRow struct {
	App        string   `json:"app"`
	Title      string   `json:"title"`
	Indexer    string   `json:"indexer"`
	Size       int64    `json:"size"`
	Seeders    *int     `json:"seeders"`
	Approved   bool     `json:"approved"`
	Rejections []string `json:"rejections"`
}

// Les décisions de mediahub sur l'instantané RSS doivent avoir les mêmes motifs de rejet que Sonarr/Radarr.
// Jeu restreint (peu de releases rattachées à un média) : la validation se poursuit en observation (plan §6.3).
func TestDecideAgainstSnapshot(t *testing.T) {
	env := testEnv(t)
	f, err := os.Open(priv + "rss-snapshot.jsonl")
	if err != nil {
		t.Skipf("instantané privé absent (%v)", err)
	}
	defer f.Close()
	var total, same, matched, matchedSame int
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var r snapRow
		if json.Unmarshal(sc.Bytes(), &r) != nil {
			continue
		}
		it := feed.Item{Indexer: r.Indexer, Title: r.Title, Size: r.Size, Seeders: r.Seeders}
		// Sonarr ne voit que les séries, Radarr que les films : on compare application par application.
		var res *Result
		if r.App == "sonarr" {
			res = env.DecideSeries(it)
		} else {
			res = env.DecideMovie(it)
		}
		if res == nil {
			res = &Result{Rejections: []decision.Rejection{{Code: "UnknownMedia"}}}
		}
		var want, got []string
		for _, m := range r.Rejections {
			want = append(want, category(m))
		}
		for _, m := range res.Rejections {
			got = append(got, m.Code)
		}
		total++
		eq := codes(want) == codes(got)
		if eq {
			same++
		}
		if res.Kind != "" {
			matched++
			if eq {
				matchedSame++
			}
		}
		if !eq {
			t.Errorf("%s %q\n   attendu  %v\n   obtenu   %v (qualité %s, score %d, formats %v)", r.App, r.Title, codes(want), codes(got), res.Quality, res.Score, res.Formats)
			for _, m := range r.Rejections {
				t.Logf("   Sonarr/Radarr: %s", m)
			}
			for _, m := range res.Rejections {
				t.Logf("   mediahub:      %s", m.Message)
			}
		}
	}
	t.Logf("%d/%d décisions aux motifs identiques ; dont %d/%d sur les releases rattachées à un média", same, total, matchedSame, matched)
}

// Impact de l'écart « pas de baisse de score » (plan §13 E3.1) sur l'instantané RSS : nombre de décisions qui changent.
func TestNoScoreDropImpactOnSnapshot(t *testing.T) {
	faithful, strict := testEnv(t), testEnv(t)
	strict.Settings.NoScoreDrop = true
	f, err := os.Open(priv + "rss-snapshot.jsonl")
	if err != nil {
		t.Skipf("instantané privé absent (%v)", err)
	}
	defer f.Close()
	var total, changed int
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var r snapRow
		if json.Unmarshal(sc.Bytes(), &r) != nil {
			continue
		}
		it := feed.Item{Indexer: r.Indexer, Title: r.Title, Size: r.Size, Seeders: r.Seeders}
		decide := func(e *Env) *Result {
			if r.App == "sonarr" {
				return e.DecideSeries(it)
			}
			return e.DecideMovie(it)
		}
		a, b := decide(faithful), decide(strict)
		if a == nil || b == nil {
			continue
		}
		total++
		if codes(rejCodes(a)) != codes(rejCodes(b)) {
			changed++
			t.Logf("décision modifiée : %s", r.Title)
		}
	}
	t.Logf("%d décisions rattachées à un média ; %d changent avec la règle anti-baisse de score", total, changed)
}

func rejCodes(r *Result) []string {
	var out []string
	for _, m := range r.Rejections {
		out = append(out, m.Code)
	}
	return out
}
