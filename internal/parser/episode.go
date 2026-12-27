package parser

import (
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/dlclark/regexp2"
)

// Port de Parser.ParseTitle (analyse d'épisode) de Sonarr 4.0.20.3014.
// Les motifs sont dans episode_regex.go (générés à l'identique depuis Parser.cs).

// episodeTimeout : les motifs de titre de Sonarr sont lourds en retours arrière, le délai par défaut
// du paquet (250 ms) est trop court pour regexp2 sur les titres longs.
const episodeTimeout = 3 * time.Second

func mustReL(pattern string, opts regexp2.RegexOptions) *regexp2.Regexp {
	re := regexp2.MustCompile(pattern, opts)
	re.MatchTimeout = episodeTimeout
	return re
}

// EpisodeInfo reproduit ParsedEpisodeInfo de Sonarr (champs utiles à la décision).
type EpisodeInfo struct {
	ReleaseTitle                  string
	SeriesTitle                   string
	SeasonNumber                  int
	EpisodeNumbers                []int
	AbsoluteEpisodeNumbers        []int
	SpecialAbsoluteEpisodeNumbers []float64
	AirDate                       string // yyyy-MM-dd, vide si non quotidien
	FullSeason                    bool
	IsPartialSeason               bool
	IsMultiSeason                 bool
	IsSeasonExtra                 bool
	IsSplitEpisode                bool
	IsMiniSeries                  bool
	Special                       bool
	SeasonPart                    int
	DailyPart                     *int
	ReleaseGroup                  string
	ReleaseHash                   string
	// ReleaseTokens : partie du titre de release qui suit le numéro d'épisode (Sonarr y analyse les langues).
	ReleaseTokens string
	// SimpleReleaseTitle : titre nettoyé sur lequel les motifs ont été appliqués (Sonarr ne l'expose pas dans son API).
	SimpleReleaseTitle string

	// Propriétés calculées de ParsedEpisodeInfo.
	IsDaily                  bool
	IsAbsoluteNumbering      bool
	IsPossibleSpecialEpisode bool
}

var (
	sReversedTitleRe    = mustReL(`(?:^|[-._ ])(p027|p0801|\d{2,3}E\d{2}S)[-._ ]`, 0)
	sFileExtensionRe    = mustReL(`\.[a-z0-9]{2,4}$`, ic)
	sSimpleTitleRe      = mustReL(`(?:(480|540|576|720|1080|2160)[ip]|[xh][\W_]?26[45]|DD\W?5\W1|[<>?*]|848x480|1280x720|1920x1080|3840x2160|4096x2160|(?<![a-f0-9])(8|10)(b(?![a-z0-9])|bit)|10-bit)\s*?`, ic)
	sWebsitePostfixRe   = mustReL(`(?:\[\s*)?(?:www\.)?[-a-z0-9-]{1,256}\.(?:xn--[a-z0-9-]{4,}|[a-z]{2,6})\b(?:\s*\])$`, ic)
	sWebsitePrefixRe    = mustReL(`^(?:(?:\[|\()\s*)?(?:www\.)?[-a-z0-9-]{1,256}\.(?<!Naruto-Kun\.)(?:[a-z]{2,6}\.[a-z]{2,6}|xn--[a-z0-9-]{4,}|[a-z]{2,})\b(?:\s*(?:\]|\))|[ -]{2,})[ -]*`, ic)
	sTorrentSuffixRe    = mustReL(`\[(?:ettv|rartv|rarbg|cttv|publichd)\]$`, ic)
	sCleanQualityBrktRe = mustReL(`\[[a-z0-9 ._-]+\]$`, ic)
	sSixDigitAirDateRe  = mustReL(`(?<=[_.-])(?<airdate>(?<!\d)(?<airyear>[1-9]\d{1})(?<airmonth>[0-1][0-9])(?<airday>[0-3][0-9]))(?=[_.-])`, ic)
	sSeasonFolderRe     = mustReL(`^(Season[ ._-]*\d+|Specials)$`, 0)
	sRequestInfoRe      = mustReL(`^(?:\[.+?\])+`, 0)
	sNumbers            = []string{"zero", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine"}

	// MediaFileExtensions de Sonarr, plus .par2 et .nzb (Parser.RemoveFileExtension).
	sMediaFileExtensions = map[string]bool{
		".webm": true, ".m4v": true, ".3gp": true, ".nsv": true, ".ty": true, ".strm": true, ".rm": true, ".rmvb": true,
		".m3u": true, ".ifo": true, ".mov": true, ".qt": true, ".divx": true, ".xvid": true, ".bivx": true, ".nrg": true,
		".pva": true, ".wmv": true, ".asf": true, ".asx": true, ".ogm": true, ".ogv": true, ".m2v": true, ".avi": true,
		".bin": true, ".dat": true, ".dvr-ms": true, ".mpg": true, ".mpeg": true, ".mp4": true, ".avc": true, ".vp3": true,
		".svq3": true, ".nuv": true, ".viv": true, ".dv": true, ".fli": true, ".flv": true, ".wpl": true, ".img": true,
		".iso": true, ".vob": true, ".mkv": true, ".ts": true, ".wtv": true, ".m2ts": true,
		".par2": true, ".nzb": true,
	}
)

// removeMediaExtension reproduit RemoveFileExtension ; extra ajoute des extensions (ex. .mk3d pour Radarr).
func removeMediaExtension(title string, extra ...string) string {
	out, err := sFileExtensionRe.ReplaceFunc(title, func(m regexp2.Match) string {
		ext := strings.ToLower(m.String())
		if sMediaFileExtensions[ext] {
			return ""
		}
		for _, e := range extra {
			if ext == e {
				return ""
			}
		}
		return m.String()
	}, -1, -1)
	if err != nil {
		return title
	}
	return out
}

func reverseRunes(s string) string {
	r := []rune(s)
	for i, j := 0, len(r)-1; i < j; i, j = i+1, j-1 {
		r[i], r[j] = r[j], r[i]
	}
	return string(r)
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// anyLetterOrDigit : title.Any(char.IsLetterOrDigit).
func anyLetterOrDigit(title string) bool {
	for _, r := range title {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return true
		}
	}
	return false
}

func sonarrValidBeforeParsing(title string) bool {
	lower := strings.ToLower(title)
	if strings.Contains(lower, "password") && strings.Contains(lower, "yenc") {
		return false
	}
	if !anyLetterOrDigit(title) {
		return false
	}
	bare := removeMediaExtension(title)
	for _, re := range sonarrRejectHashed {
		if matched(re, bare) {
			return false
		}
	}
	return !matched(sSeasonFolderRe, bare)
}

// allMatches : Regex.Matches de .NET.
func allMatches(re *regexp2.Regexp, s string) ([]*regexp2.Match, error) {
	var res []*regexp2.Match
	m, err := re.FindStringMatch(s)
	for m != nil && err == nil {
		res = append(res, m)
		m, err = re.FindNextMatch(m)
	}
	return res, err
}

func grp(m *regexp2.Match, name string) *regexp2.Group { return m.GroupByName(name) }

func gOK(g *regexp2.Group) bool { return g != nil && len(g.Captures) > 0 }

func gVal(g *regexp2.Group) string {
	if !gOK(g) {
		return ""
	}
	return g.Captures[len(g.Captures)-1].String()
}

func gEnd(g *regexp2.Group) int {
	if !gOK(g) {
		return 0
	}
	c := g.Captures[len(g.Captures)-1]
	return c.Index + c.Length
}

// convertToNumerals : ConvertToNumerals de Sonarr (chiffres décimaux Unicode -> ASCII).
func convertToNumerals(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= 128 && unicode.Is(unicode.Nd, r) {
			start := r
			for unicode.Is(unicode.Nd, start-1) {
				start--
			}
			b.WriteString(strconv.Itoa(int(r-start) % 10))
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func parseNumber(value string) (int, error) {
	if n, err := strconv.ParseInt(strings.TrimSpace(convertToNumerals(value)), 10, 32); err == nil {
		return int(n), nil
	}
	lower := strings.ToLower(value)
	for i, w := range sNumbers {
		if w == lower {
			return i, nil
		}
	}
	return 0, fmt.Errorf("%s n'est pas un nombre", value)
}

func parseDecimal(value string) (float64, error) {
	return strconv.ParseFloat(strings.TrimSpace(convertToNumerals(value)), 64)
}

type invalidDateError struct{}

func (invalidDateError) Error() string { return "date invalide" }

func rangeInts(start, count int) []int {
	out := make([]int, 0, count)
	for i := 0; i < count; i++ {
		out = append(out, start+i)
	}
	return out
}

func capEnd(c regexp2.Capture) int { return c.Index + c.Length }

// parseEpisodeMatches reproduit ParseMatchCollection. Renvoie (nil, nil) pour « essayer le motif suivant »
// et une erreur lorsque Sonarr lèverait une exception (l'analyse entière échoue alors).
func parseEpisodeMatches(ms []*regexp2.Match, releaseTitle string) (*EpisodeInfo, error) {
	m0 := ms[0]
	seriesName := strings.NewReplacer(".", " ", "_", " ").Replace(gVal(grp(m0, "title")))
	seriesName = strings.Trim(replaceAll(sRequestInfoRe, seriesName, ""), " ")

	airYear, _ := strconv.Atoi(gVal(grp(m0, "airyear")))
	last := gEnd(grp(m0, "title"))
	bump := func(e int) {
		if e > last {
			last = e
		}
	}
	var res *EpisodeInfo

	if airYear < 1900 {
		res = &EpisodeInfo{ReleaseTitle: releaseTitle, EpisodeNumbers: []int{}, AbsoluteEpisodeNumbers: []int{}}
		for _, mg := range ms {
			epCaps := capsOf(grp(mg, "episode"))
			absCaps := capsOf(grp(mg, "absoluteepisode"))
			if len(epCaps) > 0 {
				first, err := parseNumber(epCaps[0].String())
				if err != nil {
					return nil, err
				}
				lastN, err := parseNumber(epCaps[len(epCaps)-1].String())
				if err != nil {
					return nil, err
				}
				if first > lastN {
					return nil, nil
				}
				res.EpisodeNumbers = rangeInts(first, lastN-first+1)
				bump(capEnd(epCaps[len(epCaps)-1]))
				if gOK(grp(mg, "special")) {
					res.Special = true
				}
				if gOK(grp(mg, "splitepisode")) {
					res.IsSplitEpisode = true
				}
			}
			if len(absCaps) > 0 {
				first, err := parseDecimal(absCaps[0].String())
				if err != nil {
					return nil, err
				}
				lastN, err := parseDecimal(absCaps[len(absCaps)-1].String())
				if err != nil {
					return nil, err
				}
				if first > lastN {
					return nil, nil
				}
				if first != float64(int64(first)) || lastN != float64(int64(lastN)) {
					if len(absCaps) != 1 {
						return nil, nil
					}
					res.SpecialAbsoluteEpisodeNumbers = []float64{first}
					res.Special = true
					bump(capEnd(absCaps[0]))
				} else {
					res.AbsoluteEpisodeNumbers = rangeInts(int(first), int(lastN-first)+1)
					if gOK(grp(mg, "special")) {
						res.Special = true
					}
					bump(capEnd(absCaps[len(absCaps)-1]))
				}
			}
			if len(epCaps) == 0 && len(absCaps) == 0 {
				if strings.TrimSpace(gVal(grp(m0, "extras"))) != "" {
					res.IsSeasonExtra = true
				}
				if sp := strings.TrimSpace(gVal(grp(m0, "seasonpart"))); sp != "" {
					n, err := strconv.Atoi(sp)
					if err != nil {
						return nil, err
					}
					res.SeasonPart = n
					res.IsPartialSeason = true
				} else {
					res.FullSeason = true
				}
			}
			if len(epCaps) == 2 && gOK(grp(m0, "episodecount")) && epCaps[1].String() == gVal(grp(m0, "episodecount")) {
				res.EpisodeNumbers = []int{}
				res.FullSeason = true
			}
		}
		var seasons []int
		distinct := map[int]bool{}
		for _, c := range capsOf(grp(m0, "season")) {
			if n, err := strconv.Atoi(c.String()); err == nil {
				seasons = append(seasons, n)
				distinct[n] = true
				bump(capEnd(c))
			}
		}
		if len(distinct) > 1 {
			res.IsMultiSeason = true
		}
		if len(seasons) > 0 {
			res.SeasonNumber = seasons[0]
		} else if len(res.AbsoluteEpisodeNumbers) == 0 && len(res.EpisodeNumbers) > 0 {
			res.SeasonNumber = 1
			res.IsMiniSeries = true
		}
	} else {
		var airMonth, airDay int
		if gOK(grp(m0, "ambiguousairmonth")) && gOK(grp(m0, "ambiguousairday")) {
			am, err := strconv.Atoi(gVal(grp(m0, "ambiguousairmonth")))
			if err != nil {
				return nil, err
			}
			ad, err := strconv.Atoi(gVal(grp(m0, "ambiguousairday")))
			if err != nil {
				return nil, err
			}
			if ad <= 12 && am <= 12 {
				return nil, invalidDateError{}
			}
			airMonth, airDay = am, ad
		} else {
			var err error
			if airMonth, err = strconv.Atoi(gVal(grp(m0, "airmonth"))); err != nil {
				return nil, err
			}
			if airDay, err = strconv.Atoi(gVal(grp(m0, "airday"))); err != nil {
				return nil, err
			}
			if airMonth > 12 {
				airMonth, airDay = airDay, airMonth
			}
		}
		if airMonth < 1 || airMonth > 12 || airDay < 1 || airYear > 9999 {
			return nil, invalidDateError{}
		}
		airDate := time.Date(airYear, time.Month(airMonth), airDay, 0, 0, 0, 0, time.UTC)
		if airDate.Day() != airDay { // jour inexistant dans ce mois
			return nil, invalidDateError{}
		}
		now := time.Now().AddDate(0, 0, 1)
		limit := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
		if airDate.After(limit) {
			return nil, invalidDateError{}
		}
		if airDate.Before(time.Date(1970, 1, 1, 0, 0, 0, 0, time.UTC)) && strings.TrimSpace(gVal(grp(m0, "titleyear"))) == "" {
			return nil, invalidDateError{}
		}
		for _, n := range []string{"airyear", "airmonth", "airday"} {
			bump(gEnd(grp(m0, n)))
		}
		res = &EpisodeInfo{ReleaseTitle: releaseTitle, AirDate: airDate.Format("2006-01-02"),
			EpisodeNumbers: []int{}, AbsoluteEpisodeNumbers: []int{}}
		if g := grp(m0, "part"); gOK(g) {
			n, err := strconv.Atoi(gVal(g))
			if err != nil {
				return nil, err
			}
			res.DailyPart = &n
		}
	}

	rel := []rune(releaseTitle)
	if last < len(rel) {
		res.ReleaseTokens = string(rel[last:])
	} else {
		res.ReleaseTokens = releaseTitle
	}
	res.SeriesTitle = seriesName
	return res, nil
}

// ParseEpisode analyse un titre de release comme Parser.ParseTitle de Sonarr. Renvoie nil si non reconnu.
func ParseEpisode(title string) *EpisodeInfo {
	if !sonarrValidBeforeParsing(title) {
		return nil
	}
	if matched(sReversedTitleRe, title) {
		bare := removeMediaExtension(title)
		title = reverseRunes(bare) + string([]rune(title)[len([]rune(bare)):])
	}
	releaseTitle := removeMediaExtension(title)
	releaseTitle = strings.NewReplacer("【", "[", "】", "]").Replace(releaseTitle)
	for _, p := range sonarrPreSub {
		releaseTitle = replaceAll(p.re, releaseTitle, p.repl)
	}

	simple := replaceAll(sSimpleTitleRe, releaseTitle, "")
	simple = replaceAll(sWebsitePrefixRe, simple, "")
	simple = replaceAll(sWebsitePostfixRe, simple, "")
	simple = replaceAll(sTorrentSuffixRe, simple, "")
	if out, err := sCleanQualityBrktRe.ReplaceFunc(simple, func(m regexp2.Match) string {
		if ParseQuality(m.String()).Name != qUnknown.Name {
			return ""
		}
		return m.String()
	}, -1, -1); err == nil {
		simple = out
	}

	if m, _ := sSixDigitAirDateRe.FindStringMatch(simple); m != nil {
		y, mo, d := gVal(grp(m, "airyear")), gVal(grp(m, "airmonth")), gVal(grp(m, "airday"))
		if mo != "00" || d != "00" {
			simple = strings.ReplaceAll(simple, gVal(grp(m, "airdate")), "20"+y+"."+mo+"."+d)
		}
	}

	for _, re := range sonarrReportTitleRes {
		ms, err := allMatches(re, simple)
		if err != nil {
			return nil // délai dépassé
		}
		if len(ms) == 0 {
			continue
		}
		res, err := parseEpisodeMatches(ms, releaseTitle)
		if err != nil {
			return nil // exception ou date invalide : Sonarr abandonne l'analyse
		}
		if res == nil {
			continue
		}
		if res.FullSeason && containsFold(res.ReleaseTokens, "Special") {
			res.FullSeason = false
			res.Special = true
		}
		res.SimpleReleaseTitle = simple
		res.ReleaseGroup = ParseReleaseGroup(releaseTitle)
		if g := grp(ms[0], "subgroup"); gOK(g) && strings.TrimSpace(gVal(g)) != "" {
			res.ReleaseGroup = gVal(g)
		}
		if g := grp(ms[0], "hash"); gOK(g) {
			if h := strings.Trim(gVal(g), "[]()"); h != "1280x720" {
				res.ReleaseHash = h
			}
		}
		res.finish()
		return res
	}
	return nil
}

// finish calcule les propriétés dérivées de ParsedEpisodeInfo.
func (e *EpisodeInfo) finish() {
	e.IsDaily = strings.TrimSpace(e.AirDate) != ""
	e.IsAbsoluteNumbering = len(e.AbsoluteEpisodeNumbers) > 0
	noTitle := strings.TrimSpace(e.SeriesTitle) == ""
	noAir := strings.TrimSpace(e.AirDate) == ""
	e.IsPossibleSpecialEpisode = (noAir && noTitle && (len(e.EpisodeNumbers) == 0 || e.SeasonNumber == 0)) ||
		(!noTitle && e.Special) ||
		(len(e.EpisodeNumbers) == 1 && e.EpisodeNumbers[0] == 0)
}

func capsOf(g *regexp2.Group) []regexp2.Capture {
	if g == nil {
		return nil
	}
	return g.Captures
}
