package decision

import (
	"bufio"
	"encoding/json"
	"os"
	"sort"
	"testing"

	"mediahub/internal/parser"
)

const oraclePath = "../../testdata/private/oracle.jsonl"

type oracleRow struct {
	App              string   `json:"app"`
	Title            string   `json:"title"`
	Matched          bool     `json:"matched"`
	Formats          []int    `json:"formats"`
	Score            int      `json:"score"`
	OriginalLanguage int      `json:"originalLanguage"`
	Profile          int      `json:"profile"`
	Languages        []int    `json:"languages"`
	MediaTitle       string   `json:"mediaTitle"`
	EpisodeTitles    []string `json:"episodeTitles"`
	ReleaseTokens    string   `json:"releaseTokens"`
	SimpleRelease    string   `json:"simpleReleaseTitle"`
	TopLanguages     []int    `json:"topLanguages"`
}

// TestEndToEndSonarr : titre brut -> parseur -> moteur de formats -> score, comparé à /parse de Sonarr.
func TestEndToEndSonarr(t *testing.T) {
	f, err := os.Open(oraclePath)
	if err != nil {
		t.Skipf("oracle privé absent (%v)", err)
	}
	defer f.Close()

	var raws []json.RawMessage
	load(t, "sonarr/customformat.json", &raws)
	var rb [][]byte
	for _, r := range raws {
		rb = append(rb, r)
	}
	eng, err := NewEngine(rb)
	if err != nil {
		t.Fatal(err)
	}
	var profRaw []json.RawMessage
	load(t, "sonarr/qualityprofile.json", &profRaw)
	profiles := map[int]*Profile{}
	for _, r := range profRaw {
		p, _ := ParseProfile(r)
		profiles[p.ID] = p
	}

	var total, setOK, scoreOK int
	shown := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var r oracleRow
		if json.Unmarshal(sc.Bytes(), &r) != nil || r.App != "sonarr" || !r.Matched {
			continue
		}
		p := parser.Parse(r.Title)
		rel := Release{Title: r.Title, Group: p.Group, Source: sonarrSources[lower(p.Quality.Source)],
			Resolution: p.Quality.Resolution, Languages: aggregated(r, p.Languages), OriginalLanguage: r.OriginalLanguage}
		got := eng.Matching(rel)
		sort.Ints(got)
		want := append([]int(nil), r.Formats...)
		sort.Ints(want)
		total++
		eq := equalInts(got, want)
		if eq {
			setOK++
		}
		if prof := profiles[r.Profile]; prof != nil && prof.Score(got) == r.Score {
			scoreOK++
		}
		if !eq && shown < 8 {
			shown++
			t.Logf("écart %q\n   attendu %v obtenu %v (langues %v, groupe %q, %s)", r.Title, want, got, p.Languages, p.Group, p.Quality.Name)
		}
	}
	t.Logf("sonarr de bout en bout: %d titres · formats identiques %d (%.2f%%) · score identique %d (%.2f%%) · timeouts %d",
		total, setOK, 100*float64(setOK)/float64(total), scoreOK, 100*float64(scoreOK)/float64(total), eng.Stats.Timeouts)
	if setOK != total || scoreOK != total {
		t.Errorf("écarts: formats %d/%d, scores %d/%d", setOK, total, scoreOK, total)
	}
}

func lower(s string) string {
	b := []byte(s)
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 32
		}
	}
	return string(b)
}

// La table d'identifiants de qualité du parseur doit correspondre à celle des profils de Sonarr.
func TestSonarrQualityIDsMatchProfiles(t *testing.T) {
	var profiles []obj
	load(t, "sonarr/qualityprofile.json", &profiles)
	checked := 0
	var walk func(items []any)
	walk = func(items []any) {
		for _, it := range items {
			m := it.(obj)
			if q, ok := m["quality"].(obj); ok {
				name, _ := q["name"].(string)
				if got := parser.SonarrQualityID(parser.Quality{Name: name}); got != num(q, "id") || (got == 0 && name != "Unknown") {
					t.Errorf("qualité %q: identifiant %d dans le profil, %d dans le parseur", name, num(q, "id"), got)
				}
				checked++
			}
			if sub, ok := m["items"].([]any); ok {
				walk(sub)
			}
		}
	}
	for _, p := range profiles {
		walk(p["items"].([]any))
	}
	if checked == 0 {
		t.Fatal("aucune qualité vérifiée")
	}
	t.Logf("%d entrées de qualité vérifiées", checked)
}

// TestEndToEndRadarr : titre brut -> parseur Radarr -> moteur de formats -> score, comparé à /parse de Radarr.
func TestEndToEndRadarr(t *testing.T) {
	f, err := os.Open(oraclePath)
	if err != nil {
		t.Skipf("oracle privé absent (%v)", err)
	}
	defer f.Close()
	var raws []json.RawMessage
	load(t, "radarr/customformat.json", &raws)
	var rb [][]byte
	for _, r := range raws {
		rb = append(rb, r)
	}
	eng, err := NewEngine(rb)
	if err != nil {
		t.Fatal(err)
	}
	var profRaw []json.RawMessage
	load(t, "radarr/qualityprofile.json", &profRaw)
	profiles := map[int]*Profile{}
	for _, r := range profRaw {
		p, _ := ParseProfile(r)
		profiles[p.ID] = p
	}
	var total, setOK, scoreOK int
	shown := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var r oracleRow
		if json.Unmarshal(sc.Bytes(), &r) != nil || r.App != "radarr" || !r.Matched {
			continue
		}
		p := parser.ParseRadarr(r.Title)
		rel := Release{Title: r.Title, Group: p.Group, Source: radarrSources[lower(p.Quality.Source)],
			Resolution: p.Quality.Resolution, Modifier: modifiers[lower(p.Quality.Modifier)],
			Languages: aggregated(r, p.Languages), OriginalLanguage: r.OriginalLanguage}
		got := eng.Matching(rel)
		sort.Ints(got)
		want := append([]int(nil), r.Formats...)
		sort.Ints(want)
		total++
		eq := equalInts(got, want)
		if eq {
			setOK++
		}
		if prof := profiles[r.Profile]; prof != nil && prof.Score(got) == r.Score {
			scoreOK++
		}
		if !eq && shown < 8 {
			shown++
			t.Logf("écart %q\n   attendu %v obtenu %v (langues %v, groupe %q, %s)", r.Title, want, got, p.Languages, p.Group, p.Quality.Name)
		}
	}
	t.Logf("radarr de bout en bout: %d titres · formats identiques %d · score identique %d · timeouts %d", total, setOK, scoreOK, eng.Stats.Timeouts)
	if total == 0 || setOK != total || scoreOK != total {
		t.Errorf("écarts: formats %d/%d, scores %d/%d", setOK, total, scoreOK, total)
	}
}

var sonarrLangFuncs = LanguageFuncs{Parse: parser.ParseLanguages, Normalize: parser.NormalizeEpisodeTitle, HasMultiple: parser.HasMultipleLanguages}
var radarrLangFuncs = LanguageFuncs{Parse: parser.ParseRadarrLanguages, Normalize: parser.NormalizeMovieTitle, HasMultiple: parser.HasMultipleLanguages}

// aggregated calcule les langues finales d'une ligne de l'oracle avec les entrées exactes de l'instance de référence.
func aggregated(r oracleRow, parsed []int) []int {
	if r.App == "radarr" {
		tokens := r.SimpleRelease
		if tokens == "" {
			tokens = r.Title
		}
		return AggregateLanguages(LanguageInput{Parsed: parsed, MediaKnown: r.Matched, ReleaseTitle: r.Title, ReleaseTokens: tokens,
			MediaTitles: []string{r.MediaTitle}, OriginalLanguage: r.OriginalLanguage}, radarrLangFuncs)
	}
	tokens := r.ReleaseTokens
	if tokens == "" {
		tokens = r.Title
	}
	return AggregateLanguages(LanguageInput{Parsed: parsed, MediaKnown: r.Matched, ReleaseTitle: r.Title, ReleaseTokens: tokens,
		MediaTitles: r.EpisodeTitles, OriginalLanguage: r.OriginalLanguage}, sonarrLangFuncs)
}

// TestAggregateLanguagesAgainstOracle : langues finales recalculées == champ `languages` de premier niveau de /parse.
func TestAggregateLanguagesAgainstOracle(t *testing.T) {
	f, err := os.Open(oraclePath)
	if err != nil {
		t.Skipf("oracle privé absent (%v)", err)
	}
	defer f.Close()
	type tally struct{ total, ok int }
	res := map[string]*tally{"sonarr": {}, "radarr": {}}
	shown := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var r oracleRow
		if json.Unmarshal(sc.Bytes(), &r) != nil || !r.Matched {
			continue
		}
		got := aggregated(r, r.Languages)
		res[r.App].total++
		if equalInts(sortedCopy(got), sortedCopy(r.TopLanguages)) {
			res[r.App].ok++
		} else if shown < 8 {
			shown++
			t.Logf("écart %s %q: attendu %v obtenu %v (parseur %v, originale %d, média %q)", r.App, r.Title, r.TopLanguages, got, r.Languages, r.OriginalLanguage, r.MediaTitle)
		}
	}
	for app, tl := range res {
		t.Logf("%s: langues finales identiques %d/%d", app, tl.ok, tl.total)
		if tl.total == 0 || tl.ok != tl.total {
			t.Errorf("%s: %d/%d", app, tl.ok, tl.total)
		}
	}
}

func sortedCopy(in []int) []int {
	out := append([]int(nil), in...)
	sort.Ints(out)
	return out
}

// Le parseur de tokens approximé de Sonarr doit redonner ceux de l'instance.
func TestReleaseTokensAgainstOracle(t *testing.T) {
	f, err := os.Open(oraclePath)
	if err != nil {
		t.Skipf("oracle privé absent (%v)", err)
	}
	defer f.Close()
	total, ok := 0, 0
	shown := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		var r oracleRow
		if json.Unmarshal(sc.Bytes(), &r) != nil || r.App != "sonarr" || !r.Matched || r.ReleaseTokens == "" {
			continue
		}
		total++
		if parser.ReleaseTokens(r.Title) == r.ReleaseTokens {
			ok++
		} else if shown < 5 {
			shown++
			t.Logf("tokens %q\n   attendu %q obtenu %q", r.Title, r.ReleaseTokens, parser.ReleaseTokens(r.Title))
		}
	}
	t.Logf("tokens de release identiques: %d/%d (approximation à compléter en M3)", ok, total)
}
