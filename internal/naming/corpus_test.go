package naming

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

const exportDir = "../../testdata/private/export/sonarr"

func readJSON(t *testing.T, p string, v any) {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Skipf("corpus privé absent : %v", err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatal(err)
	}
}

var renamedRe = regexp.MustCompile(` - S\d+E\d+(-E?\d+)? - `)

// TestCorpusNaming : plan §6.4. Pour chaque fichier déjà renommé par Sonarr, le nom recalculé à partir de
// ses métadonnées (MediaInfo, formats, qualité, groupe, titre d'épisode) doit être identique au nom réel.
func TestCorpusNaming(t *testing.T) {
	var cfgRaw struct {
		ColonReplacementFormat       int    `json:"colonReplacementFormat"`
		CustomColonReplacementFormat string `json:"customColonReplacementFormat"`
		MultiEpisodeStyle            int    `json:"multiEpisodeStyle"`
		ReplaceIllegalCharacters     bool   `json:"replaceIllegalCharacters"`
		StandardEpisodeFormat        string `json:"standardEpisodeFormat"`
		AnimeEpisodeFormat           string `json:"animeEpisodeFormat"`
		SeasonFolderFormat           string `json:"seasonFolderFormat"`
		SpecialsFolderFormat         string `json:"specialsFolderFormat"`
	}
	readJSON(t, exportDir+"/config_naming.json", &cfgRaw)
	cfg := Config(cfgRaw)

	var cfs []struct {
		Name    string `json:"name"`
		Include bool   `json:"includeCustomFormatWhenRenaming"`
	}
	readJSON(t, exportDir+"/customformat.json", &cfs)
	include := map[string]bool{}
	for _, c := range cfs {
		include[c.Name] = c.Include
	}

	var series []struct {
		ID         int    `json:"id"`
		Title      string `json:"title"`
		Year       int    `json:"year"`
		SeriesType string `json:"seriesType"`
	}
	readJSON(t, exportDir+"/series.json", &series)
	bySeries := map[int]Series{}
	for _, s := range series {
		bySeries[s.ID] = Series{Title: s.Title, Year: s.Year, Anime: s.SeriesType == "anime"}
	}

	type epRaw struct {
		ID       int    `json:"id"`
		SeriesID int    `json:"seriesId"`
		FileID   int    `json:"episodeFileId"`
		Season   int    `json:"seasonNumber"`
		Number   int    `json:"episodeNumber"`
		Absolute int    `json:"absoluteEpisodeNumber"`
		Title    string `json:"title"`
	}
	byFile := map[int][]Episode{}
	epFiles, _ := filepath.Glob(exportDir + "/episodes/*.json")
	for _, p := range epFiles {
		var eps []epRaw
		readJSON(t, p, &eps)
		for _, e := range eps {
			if e.FileID != 0 {
				byFile[e.FileID] = append(byFile[e.FileID], Episode{Season: e.Season, Number: e.Number, Absolute: e.Absolute, Title: e.Title})
			}
		}
	}

	type fileRaw struct {
		ID           int    `json:"id"`
		SeriesID     int    `json:"seriesId"`
		RelativePath string `json:"relativePath"`
		ReleaseGroup string `json:"releaseGroup"`
		SceneName    string `json:"sceneName"`
		Quality      struct {
			Quality struct {
				Name string `json:"name"`
			} `json:"quality"`
			Revision struct{ Version, Real int } `json:"revision"`
		} `json:"quality"`
		CustomFormats []struct {
			Name string `json:"name"`
		} `json:"customFormats"`
		MediaInfo struct {
			AudioCodec            string  `json:"audioCodec"`
			AudioChannels         float64 `json:"audioChannels"`
			AudioLanguages        string  `json:"audioLanguages"`
			VideoCodec            string  `json:"videoCodec"`
			VideoBitDepth         int     `json:"videoBitDepth"`
			VideoDynamicRangeType string  `json:"videoDynamicRangeType"`
		} `json:"mediaInfo"`
	}
	var files []fileRaw
	fp, _ := filepath.Glob(exportDir + "/episodefiles/*.json")
	for _, p := range fp {
		var part []fileRaw
		readJSON(t, p, &part)
		files = append(files, part...)
	}

	var total, same, animeFmt, legacy, original int
	var diffs []string
	for _, f := range files {
		base := f.RelativePath[strings.LastIndex(f.RelativePath, "/")+1:]
		if !renamedRe.MatchString(base) {
			continue // jamais renommé par Sonarr : hors périmètre du critère
		}
		eps := byFile[f.ID]
		sr := bySeries[f.SeriesID]
		prefix := cleanFileName(func() string { v, _ := cfg.value("series titleyear", "", sr, nil, File{}); return v }(), cfg)
		switch {
		case strings.HasPrefix(f.RelativePath, "Saison ") || strings.Contains(base, "Multi-French"):
			legacy++ // ancien format de nommage (dossier « Saison », qualité « Multi-French »)
			continue
		case !strings.HasPrefix(base, prefix):
			original++ // nom d'origine de la release, jamais renommé par Sonarr
			continue
		}
		total++
		if len(eps) == 0 {
			diffs = append(diffs, "SANS ÉPISODE: "+f.RelativePath)
			continue
		}
		sort.Slice(eps, func(i, j int) bool { return eps[i].Number < eps[j].Number })
		in := File{QualityName: f.Quality.Quality.Name, Version: f.Quality.Revision.Version, Real: f.Quality.Revision.Real,
			ReleaseGroup: f.ReleaseGroup, SceneName: f.SceneName, Extension: f.RelativePath[strings.LastIndex(f.RelativePath, "."):],
			MediaInfo: MediaInfo{AudioCodec: f.MediaInfo.AudioCodec, AudioChannels: channels(f.MediaInfo.AudioChannels), VideoCodec: f.MediaInfo.VideoCodec,
				VideoBitDepth: f.MediaInfo.VideoBitDepth, VideoDynamicRangeType: f.MediaInfo.VideoDynamicRangeType, AudioLanguages: f.MediaInfo.AudioLanguages}}
		for _, c := range f.CustomFormats {
			if include[c.Name] {
				in.CustomFormats = append(in.CustomFormats, c.Name)
			}
		}
		got, err := cfg.Build(bySeries[f.SeriesID], eps, in)
		if err != nil {
			t.Fatalf("%s : %v", f.RelativePath, err)
		}
		if got == f.RelativePath {
			same++
		} else if sa := sr; !sa.Anime {
			// renommé à l'époque où la série était de type « anime » : le format anime doit redonner le nom réel
			sa.Anime = true
			if alt, err := cfg.Build(sa, eps, in); err == nil && alt == f.RelativePath {
				animeFmt++
			} else {
				diffs = append(diffs, "ATTENDU: "+f.RelativePath+"\n      OBTENU: "+got)
			}
		} else {
			diffs = append(diffs, "ATTENDU: "+f.RelativePath+"\n      OBTENU: "+got)
		}
	}
	pct := 100 * float64(same+animeFmt) / float64(total)
	t.Logf("noms identiques : %d/%d (%.2f %%) dont %d au format anime d'époque ; exclus : %d ancien format, %d noms d'origine", same+animeFmt, total, pct, animeFmt, legacy, original)
	if out := os.Getenv("NAMING_DIFFS"); out != "" {
		_ = os.WriteFile(out, []byte(strings.Join(diffs, "\n")), 0o644)
	}
	if pct < 99.5 {
		for i, d := range diffs {
			if i >= 15 {
				break
			}
			t.Log(d)
		}
		t.Errorf("%.2f %% < 99,5 %% (voir NAMING_DIFFS pour la liste complète)", pct)
	}
}

func channels(c float64) string {
	switch c {
	case 0:
		return ""
	case 1:
		return "1.0"
	case 2:
		return "2.0"
	case 6:
		return "5.1"
	case 8:
		return "7.1"
	}
	return fmt.Sprintf("%g", c)
}
