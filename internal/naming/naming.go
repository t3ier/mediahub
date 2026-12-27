// Package naming construit les noms de fichiers d'épisodes comme Sonarr 4.0.20 (FileNameBuilder).
//
// Seuls les éléments utilisés par la configuration réelle sont portés : format standard et anime,
// styles d'épisodes multiples, remplacement des deux-points, jetons de qualité, MediaInfo, groupe de
// release et formats personnalisés. Un jeton inconnu est une erreur, jamais ignoré en silence.
package naming

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Config reprend config_naming.json de Sonarr.
type Config struct {
	ColonReplacementFormat       int
	CustomColonReplacementFormat string
	MultiEpisodeStyle            int
	ReplaceIllegalCharacters     bool
	StandardEpisodeFormat        string
	AnimeEpisodeFormat           string
	SeasonFolderFormat           string
	SpecialsFolderFormat         string
}

type MediaInfo struct {
	AudioCodec, AudioChannels, VideoCodec, VideoDynamicRangeType, AudioLanguages string
	VideoBitDepth                                                                int
}

type Series struct {
	Title string
	Year  int
	Anime bool
}

type Episode struct {
	Season, Number, Absolute int
	Title                    string
}

type File struct {
	QualityName    string // « WEBDL-1080p »
	Version, Real  int
	ReleaseGroup   string
	CustomFormats  []string // noms des formats à inclure au renommage, dans l'ordre d'affichage
	MediaInfo      MediaInfo
	Extension      string // « .mkv »
	SceneName      string
	IsAnimeRelease bool
}

// Build renvoie « dossier de saison/nom de fichier » pour un ou plusieurs épisodes d'une même saison.
func (c Config) Build(s Series, eps []Episode, f File) (string, error) {
	if len(eps) == 0 {
		return "", fmt.Errorf("aucun épisode")
	}
	format := c.StandardEpisodeFormat
	if s.Anime {
		format = c.AnimeEpisodeFormat
	}
	name, err := c.render(format, s, eps, f)
	if err != nil {
		return "", err
	}
	folder := strings.ReplaceAll(c.SeasonFolderFormat, "{season:00}", fmt.Sprintf("%02d", eps[0].Season))
	if eps[0].Season == 0 && c.SpecialsFolderFormat != "" {
		folder = c.SpecialsFolderFormat
	}
	return folder + "/" + name + f.Extension, nil
}

var tokenRe = regexp.MustCompile(`(?i)\{(?P<prefix>[- ._\[(]*)(?P<token>[a-z0-9]+(?:[- ._]+[a-z0-9]+)?)(?::(?P<cf>[a-z0-9|+-]*[a-z0-9|+]))?(?P<suffix>[- ._)\]]*)\}`)

var seasonEpisodeRe = regexp.MustCompile(`(?i)(?P<se>s?\{season(?::0+)?\}(?P<sep>[- ._]?[ex])\{episode(?::0+)?\})`)

func (c Config) render(format string, s Series, eps []Episode, f File) (string, error) {
	// Saison/épisode : traité à part pour gérer les épisodes multiples.
	format = seasonEpisodeRe.ReplaceAllStringFunc(format, func(m string) string {
		sub := seasonEpisodeRe.FindStringSubmatch(m)
		return "\x00SE" + sub[2] + "\x00"
	})
	var firstErr error
	out := tokenRe.ReplaceAllStringFunc(format, func(m string) string {
		sub := tokenRe.FindStringSubmatch(m)
		prefix, token, cf, suffix := sub[1], strings.ToLower(sub[2]), sub[3], sub[4]
		val, ok := c.value(token, cf, s, eps, f)
		if !ok {
			if firstErr == nil {
				firstErr = fmt.Errorf("jeton de nommage non géré : {%s}", sub[2])
			}
			return ""
		}
		if val == "" {
			return ""
		}
		return prefix + val + suffix
	})
	if firstErr != nil {
		return "", firstErr
	}
	// Saison/épisode
	for {
		i := strings.Index(out, "\x00SE")
		if i < 0 {
			break
		}
		j := strings.Index(out[i+1:], "\x00") + i + 1
		sep := out[i+3 : j]
		out = out[:i] + c.seasonEpisode(sep, eps) + out[j+1:]
	}
	out = tiretsVides.ReplaceAllString(cleanFileName(out, c), "- ") // un jeton vide (numéro absolu inconnu) ne laisse pas « - - »
	return strings.TrimRight(strings.TrimSpace(out), " ._-"), nil
}

var tiretsVides = regexp.MustCompile(`- (?:- )+`)

func (c Config) seasonEpisode(sep string, eps []Episode) string {
	e := strings.ToUpper(strings.TrimLeft(sep, "- ._"))
	sepChar := strings.ToLower(e)
	s := fmt.Sprintf("S%02d", eps[0].Season)
	one := func(n int) string { return fmt.Sprintf("%02d", n) }
	first := eps[0].Number
	if len(eps) == 1 {
		return s + strings.ToUpper(sepChar) + one(first)
	}
	last := eps[len(eps)-1].Number
	E := strings.ToUpper(sepChar)
	switch c.MultiEpisodeStyle {
	case 0: // Extend : S01E01-02-03
		parts := []string{s + E + one(first)}
		for _, x := range eps[1:] {
			parts = append(parts, one(x.Number))
		}
		return strings.Join(parts, "-")
	case 1: // Duplicate : S01E01-S01E02
		parts := []string{}
		for _, x := range eps {
			parts = append(parts, s+E+one(x.Number))
		}
		return strings.Join(parts, "-")
	case 2: // Repeat : S01E01E02
		out := s
		for _, x := range eps {
			out += E + one(x.Number)
		}
		return out
	case 3: // Scene : S01E01-E02-E03
		parts := []string{s + E + one(first)}
		for _, x := range eps[1:] {
			parts = append(parts, E+one(x.Number))
		}
		return strings.Join(parts, "-")
	case 4: // Range : S01E01-03
		return s + E + one(first) + "-" + one(last)
	default: // 5 Prefixed Range : S01E01-E03
		return s + E + one(first) + "-" + E + one(last)
	}
}

func (c Config) value(token, cf string, s Series, eps []Episode, f File) (string, bool) {
	switch token {
	case "series titleyear":
		t := s.Title
		if s.Year > 0 && !strings.HasSuffix(t, fmt.Sprintf("(%d)", s.Year)) {
			t = fmt.Sprintf("%s (%d)", t, s.Year)
		}
		return t, true
	case "series title":
		return s.Title, true
	case "episode cleantitle", "episode title":
		t := episodeTitle(eps)
		if token == "episode cleantitle" {
			t = CleanTitle(t)
		}
		if n, err := strconv.Atoi(cf); err == nil && cf != "" {
			t = truncate(t, n)
		}
		return t, true
	case "absolute":
		if eps[0].Absolute == 0 {
			return "", true
		}
		w := len(cf)
		return fmt.Sprintf("%0*d", w, eps[0].Absolute), true
	case "custom formats":
		return strings.Join(f.CustomFormats, " "), true
	case "quality full":
		return qualityFull(f, s.Anime), true
	case "quality title":
		return f.QualityName, true
	case "release group":
		return f.ReleaseGroup, true
	case "mediainfo audiocodec":
		return f.MediaInfo.AudioCodec, true
	case "mediainfo audiochannels":
		return f.MediaInfo.AudioChannels, true
	case "mediainfo videocodec":
		return f.MediaInfo.VideoCodec, true
	case "mediainfo videodynamicrangetype":
		return f.MediaInfo.VideoDynamicRangeType, true
	case "mediainfo videobitdepth":
		if f.MediaInfo.VideoBitDepth > 0 {
			return strconv.Itoa(f.MediaInfo.VideoBitDepth), true
		}
		return "", true
	case "mediainfo audiolanguages":
		return audioLanguages(f.MediaInfo.AudioLanguages), true
	}
	return "", false
}

func qualityFull(f File, anime bool) string {
	q := f.QualityName
	if f.Version > 1 {
		if anime {
			q += " v" + strconv.Itoa(f.Version)
		} else {
			q += " Proper"
		}
	}
	return q
}

// episodeTitle : un épisode → son titre ; plusieurs → titres distincts joints par « + ».
func episodeTitle(eps []Episode) string {
	if len(eps) == 1 {
		return eps[0].Title
	}
	var parts []string
	seen := map[string]bool{}
	for _, e := range eps {
		t := strings.TrimSpace(multiSuffix.ReplaceAllString(e.Title, ""))
		if !seen[t] {
			seen[t] = true
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, " + ")
}

var multiSuffix = regexp.MustCompile(`\s*\(\d+\)$`)

var scenifyReplace = regexp.MustCompile(`[/]`)

// CleanTitle : CleanTitle de Sonarr (retire la ponctuation isolée et les apostrophes de possession).
func CleanTitle(title string) string {
	title = strings.ReplaceAll(title, "&", "and")
	title = scenifyReplace.ReplaceAllString(title, " ")
	// Les retraits suppriment le caractère et conservent les espaces voisins (comme les assertions de Sonarr).
	title = removeScenify(title)
	title = stripApostrophes(title)
	title = dots.ReplaceAllString(title, ".")
	title = strings.TrimSpace(multiSpace.ReplaceAllString(title, " "))
	return strings.TrimRight(title, " .")
}

var multiSpace = regexp.MustCompile(` {2,}`)
var dots = regexp.MustCompile(`\.{2,}`)

// removeScenify applique ScenifyRemoveChars de Sonarr (assertions arrière/avant émulées à la main : RE2 n'en a pas).
func removeScenify(s string) string {
	r := []rune(s)
	var out []rune
	isSpace := func(i int) bool { return i >= 0 && i < len(r) && (r[i] == ' ' || r[i] == '\t') }
	for i := 0; i < len(r); i++ {
		ch := r[i]
		switch {
		case strings.ContainsRune(",<>/\\;:'\"|`~!?@$%^*-_=", ch) && isSpace(i-1) && isSpace(i+1):
			continue // ponctuation isolée entre deux espaces
		case (ch == '\'' || ch == ':' || ch == '?' || ch == ',') && (i+1 == len(r) || isSpace(i+1) || ((r[i+1] == 's' || r[i+1] == 'm') && isSpace(i+2))):
			continue
		case strings.ContainsRune("()[]{}", ch):
			continue
		}
		out = append(out, ch)
	}
	return string(out)
}

func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return strings.TrimRight(string(r[:n-1]), " ") + "…"
}

// cleanFileName applique le remplacement des deux-points et retire les caractères interdits.
func cleanFileName(name string, c Config) string {
	switch c.ColonReplacementFormat {
	case 0: // Delete
		name = strings.ReplaceAll(name, ":", "")
	case 1: // Dash
		name = strings.ReplaceAll(name, ":", "-")
	case 2: // Space dash
		name = strings.ReplaceAll(name, ":", " -")
	case 3: // Space dash space
		name = strings.ReplaceAll(name, ":", " - ")
	case 4: // Smart : « : » disparaît (avec son espace éventuel) : mesuré sur le corpus (« 1:23:45 » → « 12345 »)
		name = strings.ReplaceAll(name, ": ", " ")
		name = strings.ReplaceAll(name, ":", "")
	case 5:
		name = strings.ReplaceAll(name, ":", c.CustomColonReplacementFormat)
	}
	repl := strings.NewReplacer("\\", "+", "/", "+", "<", "", ">", "", "?", "", "*", "-", "|", "", "\"", "")
	if !c.ReplaceIllegalCharacters {
		repl = strings.NewReplacer("\\", "", "/", "", "<", "", ">", "", "?", "", "*", "", "|", "", "\"", "")
	}
	return repl.Replace(name)
}

var iso2 = map[string]string{"jpn": "JA", "eng": "EN", "fre": "FR", "fra": "FR", "ger": "DE", "deu": "DE", "spa": "ES", "ita": "IT", "por": "PT",
	"hin": "HI", "tam": "TA", "tel": "TE", "kor": "KO", "chi": "ZH", "zho": "ZH", "rus": "RU", "ara": "AR", "dut": "NL", "nld": "NL", "pol": "PL",
	"swe": "SV", "tur": "TR", "tha": "TH", "vie": "VI", "ind": "ID", "heb": "HE", "gre": "EL", "ell": "EL", "cze": "CS", "ces": "CS", "hun": "HU",
	"nor": "NO", "dan": "DA", "fin": "FI", "ukr": "UK", "rum": "RO", "ron": "RO", "bul": "BG", "hrv": "HR", "may": "MS", "msa": "MS"}

// audioLanguages : langues audio distinctes sur 2 lettres, jointes par « + », entre crochets (« [JA+FR] »).
func audioLanguages(raw string) string {
	var out []string
	seen := map[string]bool{}
	for _, l := range strings.Split(raw, "/") {
		l = strings.ToLower(strings.TrimSpace(l))
		if l == "" || l == "und" {
			continue
		}
		code, ok := iso2[l]
		if !ok {
			code = strings.ToUpper(l)
			if len(code) > 2 {
				code = code[:2]
			}
		}
		if !seen[code] {
			seen[code] = true
			out = append(out, code)
		}
	}
	if len(out) == 0 {
		return ""
	}
	return "[" + strings.Join(out, "+") + "]"
}

func isWord(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// stripApostrophes retire les apostrophes de possession et de contraction (« Cartman's », « DON'T », « Hats' ») mais
// garde les guillemets simples qui entourent un mot (« 'Pride'! »). Règle mesurée sur les noms réels de Sonarr.
func stripApostrophes(s string) string {
	r := []rune(s)
	out := make([]rune, 0, len(r))
	for i, ch := range r {
		if ch == '\'' || ch == '\u2019' || ch == '\u2018' || ch == '`' {
			prevWord := i > 0 && isWord(r[i-1])
			next := rune(0)
			if i+1 < len(r) {
				next = r[i+1]
			}
			if prevWord && (next == 0 || unicode.IsSpace(next) || isWord(next)) {
				continue
			}
		}
		out = append(out, ch)
	}
	return string(out)
}
