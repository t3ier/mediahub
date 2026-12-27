package parser

import (
	"strconv"
	"strings"

	"github.com/dlclark/regexp2"
)

// Port de Parser.ParseMovieTitle de Radarr 6.4.4.10685 (titre(s), année, édition, identifiants, titre simplifié).
// Les motifs de titre sont dans radarr_movie_regex.go (générés à l'identique depuis Parser.cs).

// MovieInfo reproduit ParsedMovieInfo de Radarr (champs utiles à l'identification).
type MovieInfo struct {
	MovieTitles        []string
	Year               int
	Edition            string
	ImdbId             string
	TmdbId             int
	ReleaseGroup       string
	ReleaseHash        string
	ReleaseTitle       string
	OriginalTitle      string
	SimpleReleaseTitle string
}

var (
	rmReversedTitleRe   = mustReL(`(?:^|[-._ ])(p027|p0801)[-._ ]`, 0)
	rmAlternativeRe     = mustReL(`[ ]+(?:AKA|\/)[ ]+`, ic)
	rmBracketedAltRe    = mustReL(`(.*) \([ ]*AKA[ ]+(.*)\)`, ic)
	rmNormalizeAltRe    = mustReL(`[ ]+(?:A\.K\.A\.)[ ]+`, ic)
	rmImdbRe            = mustReL(`(?<imdbid>tt\d{7,8})`, ic)
	rmTmdbRe            = mustReL(`tmdb(id)?-(?<tmdbid>\d+)`, ic)
	rmRequestInfoRe     = mustReL(`^(?:\[.+?\])+`, 0)
	rmSimpleTitleRe     = mustReL(`(?:(480|540|576|720|1080|2160)[ip]|[xh][\W_]?26[45]|DD\W?5\W1|[<>?*]|848x480|1280x720|1920x1080|3840x2160|4096x2160|(8|10)b(it)?|10-bit)\s*?(?![a-b0-9])`, ic)
	rmSimpleReleaseRe   = mustReL(`\s*(?:[<>?*|])`, ic)
	rmWebsitePrefixRe   = mustReL(`^(?:(?:\[|\()\s*)?(?:www\.)?[-a-z0-9-]{1,256}\.(?<!Naruto-Kun\.)(?:[a-z]{2,6}\.[a-z]{2,6}|xn--[a-z0-9-]{4,}|[a-z]{2,})\b(?:\s*(?:\]|\))|[ -]{2,})[ -]*`, ic)
	rmWebsitePostfixRe  = mustReL(`(?:\[\s*)?(?:www\.)?[-a-z0-9-]{1,256}\.(?:xn--[a-z0-9-]{4,}|[a-z]{2,6})\b(?:\s*\])$`, ic)
	rmTorrentSuffixRe   = mustReL(`\[(?:ettv|rartv|rarbg|cttv|publichd)\]$`, ic)
	rmCleanQualityBrkRe = mustReL(`\[[a-z0-9 ._-]+\]$`, ic)
	rmRejectHashed      = []*regexp2.Regexp{
		mustReL(`^[0-9a-zA-Z]{32}`, 0),
		mustReL(`^[a-z0-9]{24}$`, 0),
		mustReL(`^[A-Z]{11}\d{3}$`, 0),
		mustReL(`^[a-z]{12}\d{3}$`, 0),
		mustReL(`^Backup_\d{5,}S\d{2}-\d{2}$`, 0),
		mustReL(`^123$`, 0),
		mustReL(`^abc$`, ic),
		mustReL(`^abc[-_. ]xyz`, ic),
		mustReL(`^b00bs$`, ic),
	}
)

func radarrRemoveExtension(title string) string { return removeMediaExtension(title, ".mk3d") }

func radarrMovieValid(title string) bool {
	lower := strings.ToLower(title)
	if strings.Contains(lower, "password") && strings.Contains(lower, "yenc") {
		return false
	}
	if !anyLetterOrDigit(title) {
		return false
	}
	bare := radarrRemoveExtension(title)
	for _, re := range rmRejectHashed {
		if matched(re, bare) {
			return false
		}
	}
	return true
}

// splitRegex : Regex.Split de .NET (motif sans groupe capturant).
func splitRegex(re *regexp2.Regexp, s string) []string {
	runes := []rune(s)
	var out []string
	prev := 0
	m, err := re.FindStringMatch(s)
	for m != nil && err == nil {
		out = append(out, string(runes[prev:m.Index]))
		prev = m.Index + m.Length
		m, err = re.FindNextMatch(m)
	}
	return append(out, string(runes[prev:]))
}

func isDigit1(s string) bool { return len(s) == 1 && s[0] >= '0' && s[0] <= '9' }

// movieNameFromTitle reproduit le traitement de ParseMovieMatchCollection sur le groupe « title » (acronymes, « Dr. »).
func movieNameFromTitle(raw string) string {
	movieName := strings.ReplaceAll(raw, "_", " ")
	movieName = replaceAll(rmNormalizeAltRe, movieName, " AKA ")
	movieName = strings.Trim(replaceAll(rmRequestInfoRe, movieName, ""), " ")

	parts := strings.Split(movieName, ".")
	var sb strings.Builder
	previousAcronym := false
	for n, part := range parts {
		nextPart := ""
		if len(parts) >= n+2 {
			nextPart = parts[n+1]
		}
		lower := strings.ToLower(part)
		switch {
		case utf16Len(part) == 1 && lower != "a" && !isDigit1(part) &&
			(previousAcronym || n < len(parts)-1) &&
			(previousAcronym || utf16Len(nextPart) != 1 || !isDigit1(nextPart)):
			sb.WriteString(part + ".")
			previousAcronym = true
		case lower == "a" && (previousAcronym || utf16Len(nextPart) == 1):
			sb.WriteString(part + ".")
			previousAcronym = true
		case lower == "dr":
			sb.WriteString(part + ".")
			previousAcronym = true
		default:
			if previousAcronym {
				sb.WriteString(" ")
				previousAcronym = false
			}
			sb.WriteString(part + " ")
		}
	}
	return strings.Trim(sb.String(), " ")
}

func radarrParseImdbID(title string) string {
	m, _ := rmImdbRe.FindStringMatch(title)
	if m == nil {
		return ""
	}
	v := gVal(grp(m, "imdbid"))
	if n := utf16Len(v); n == 9 || n == 10 {
		return v
	}
	return ""
}

func radarrParseTmdbID(title string) int {
	m, _ := rmTmdbRe.FindStringMatch(title)
	if m == nil {
		return 0
	}
	n, err := strconv.ParseInt(gVal(grp(m, "tmdbid")), 10, 32)
	if err != nil {
		return 0
	}
	return int(n)
}

func radarrParseEdition(title string) string {
	m, _ := rReportEditionRegex.FindStringMatch(title)
	if m != nil {
		if v := gVal(grp(m, "edition")); strings.TrimSpace(v) != "" {
			return strings.ReplaceAll(v, ".", " ")
		}
	}
	return ""
}

// ParseMovie analyse un titre de release comme Parser.ParseMovieTitle de Radarr. Renvoie nil si non reconnu.
func ParseMovie(original string) *MovieInfo {
	title := original
	if !radarrMovieValid(title) {
		return nil
	}
	if matched(rmReversedTitleRe, title) {
		// Radarr formate le tableau de caractères au lieu de la chaîne inversée (bogue amont reproduit).
		bare := radarrRemoveExtension(title)
		title = "System.Char[]" + string([]rune(title)[len([]rune(bare)):])
	}
	releaseTitle := radarrRemoveExtension(title)
	releaseTitle = strings.Trim(releaseTitle, "-_")
	releaseTitle = strings.NewReplacer("【", "[", "】", "]").Replace(releaseTitle)

	simple := replaceAll(rmSimpleTitleRe, releaseTitle, "")
	simple = replaceAll(rmWebsitePrefixRe, simple, "")
	simple = replaceAll(rmWebsitePostfixRe, simple, "")
	simple = replaceAll(rmTorrentSuffixRe, simple, "")
	if out, err := rmCleanQualityBrkRe.ReplaceFunc(simple, func(m regexp2.Match) string {
		if rParseQualityName(m.String()).Name != rqUnknown.Name {
			return ""
		}
		return m.String()
	}, -1, -1); err == nil {
		simple = out
	}

	for _, re := range rReportMovieTitleRes {
		ms, err := allMatches(re, simple)
		if err != nil {
			return nil
		}
		if len(ms) == 0 {
			continue
		}
		m0 := ms[0]
		tg := grp(m0, "title")
		if !gOK(tg) || gVal(tg) == "(" {
			continue // ParseMovieMatchCollection renvoie null
		}
		res := &MovieInfo{}
		movieName := movieNameFromTitle(gVal(tg))
		res.Year, _ = strconv.Atoi(gVal(grp(m0, "year")))
		if eg := grp(m0, "edition"); gOK(eg) {
			res.Edition = strings.ReplaceAll(gVal(eg), ".", " ")
		}
		res.MovieTitles = []string{movieName}
		unbracketed := replaceAll(rmBracketedAltRe, movieName, "$1 AKA $2")
		for _, alt := range splitRegex(rmAlternativeRe, unbracketed) {
			if strings.TrimSpace(alt) != "" && alt != movieName {
				res.MovieTitles = append(res.MovieTitles, alt)
			}
		}

		simpleRelease := replaceAll(rmSimpleReleaseRe, releaseTitle, "")
		replaceStr := gVal(tg)
		if strings.TrimSpace(replaceStr) != "" {
			runes := []rune(simpleRelease)
			tc := tg.Captures[len(tg.Captures)-1]
			if tc.Index < 0 || tc.Index+tc.Length > len(runes) {
				return nil // Remove lève une exception chez Radarr : analyse abandonnée
			}
			repl := "A Movie"
			if strings.Contains(replaceStr, ".") {
				repl = "A.Movie"
			}
			simpleRelease = string(runes[:tc.Index]) + repl + string(runes[tc.Index+tc.Length:])
		}

		res.ReleaseGroup = ParseRadarrReleaseGroup(simpleRelease)
		if sg := grp(m0, "subgroup"); gOK(sg) && strings.TrimSpace(gVal(sg)) != "" {
			res.ReleaseGroup = gVal(sg)
		}
		if strings.TrimSpace(res.Edition) == "" {
			res.Edition = radarrParseEdition(simpleRelease)
		}
		if hg := grp(m0, "hash"); gOK(hg) {
			if h := strings.Trim(gVal(hg), "[]"); h != "1280x720" {
				res.ReleaseHash = h
			}
		}
		res.OriginalTitle = original
		res.ReleaseTitle = releaseTitle
		res.SimpleReleaseTitle = simpleRelease
		res.ImdbId = radarrParseImdbID(simpleRelease)
		res.TmdbId = radarrParseTmdbID(simpleRelease)
		return res
	}
	return nil
}
