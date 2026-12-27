package parser

import (
	"strings"

	"github.com/dlclark/regexp2"
)

// Port du flux de Parser.ParseMovieTitle de Radarr 6.4.4.10685 : seules les étapes qui influencent
// la qualité, le groupe et les langues sont reproduites (le titre du film et l'année servent
// uniquement à remplacer le titre par « A Movie » avant l'analyse du groupe et des langues).

// RadarrParsed regroupe ce que Radarr extrait d'un titre de release.
type RadarrParsed struct {
	Quality   RadarrQuality
	Group     string
	Languages []int
	// Matched vaut false si aucune regex de titre de film n'a reconnu la release
	// (Radarr renverrait alors « non reconnu » ; les champs sont calculés sans remplacement du titre).
	Matched bool
}

const rEditionPattern = `\(?\b(?<edition>(((Recut.|Extended.|Ultimate.)?(Director.?s|Collector.?s|Theatrical|Ultimate|Extended|Despecialized|(Special|Rouge|Final|Assembly|Imperial|Diamond|Signature|Hunter|Rekall)(?=(.(Cut|Edition|Version)))|\d{2,3}(th)?.Anniversary)(?:.(Cut|Edition|Version))?(.(Extended|Uncensored|Remastered|Unrated|Uncut|Open.?Matte|IMAX|Fan.?Edit))?|((Uncensored|Remastered|Unrated|Uncut|Open?.Matte|IMAX|Fan.?Edit|Restored|((2|3|4)in1))))))\b\)?`

var (
	rMovieTitleRes = []*regexp2.Regexp{
		mustRe(`^(?:\[(?<subgroup>.+?)\][-_. ]?)(?<title>(?![(\[]).+?)\s*\((?<year>(1(8|9)|20)\d{2})\).*?(?<hash>\[\w{8}\])?(?:$|\.)`, ic),
		mustRe(`^(?:\[(?<subgroup>.+?)\][-_. ]?)(?<title>(?![(\[]).+?)?(?:(?:[-_\W](?<![)\[!]))*(?<year>(1(8|9)|20)\d{2}(?!p|i|x|\d+|\]|\W\d+)))+.*?(?<hash>\[\w{8}\])?(?:$|\.)`, ic),
		mustRe(`^(?:\[(?<subgroup>.+?)\][-_. ]?)(?<title>(?![(\[]).+?)((v)(?:\d{1,2})(?:([-_. ])))(\[.*)?(?:[\[(][^])])?.*?(?<hash>\[\w{8}\])(?:$|\.)`, ic),
		mustRe(`^(?:\[(?<subgroup>.+?)\][-_. ]?)(?<title>(?![(\[]).+?)(\[.*).*?(?<hash>\[\w{8}\])(?:$|\.)`, ic),
		mustRe(`^(?:\[(?<subgroup>.+?)\][-_. ]?)(?<title>(?![(\[]).+)(?:[\[(][^])]).*?(?<hash>\[\w{8}\])(?:$|\.)`, ic),
		mustRe(`^(?<title>(?![(\[]).+?)((\W|_))(`+rEditionPattern+`.{1,3})?(?:(?<!(19|20)\d{2}.*?)(?<!(?:Good|The)[_ .-])(German|TrueFrench))(.+?)(?=((19|20)\d{2}|$))(?<year>(19|20)\d{2}(?!p|i|\d+|\]|\W\d+))?(\W+|_|$)(?!\\)`, ic),
		mustRe(`^(?<title>(?![(\[]).+?)?(?:(?:[-_\W](?<![)\[!]))*`+rEditionPattern+`.{1,3}(?<year>(1(8|9)|20)\d{2}(?!p|i|\d+|\]|\W\d+)))+(\W+|_|$)(?!\\)`, ic),
		mustRe(`^(?<title>(?![(\[]).+?)?(?:(?:[-_\W](?<![)\[!]))*(?<year>(1(8|9)|20)\d{2}(?!p|i|(1(8|9)|20)\d{2}|\]|\W(1(8|9)|20)\d{2})))+(\W+|_|$)(?!\\)`, ic),
		mustRe(`^(?<title>.+?)?(?:(?:[-_\W](?<![()\[!]))*(?<year>(\[\w *\])))+(\W+|_|$)(?!\\)`, ic),
		mustRe(`^(?<title>(?![(\[]).+?)?(?:(?:[-_\W](?<![)!]))*(?<year>(1(8|9)|20)\d{2}(?!p|i|\d+|\W\d+)))+(\W+|_|$)(?!\\)`, ic),
		mustRe(`^(?<title>.+?)?(?:(?:[-_\W](?<![)\[!]))*(?<year>(1(8|9)|20)\d{2}(?!p|i|\d+|\]|\W\d+)))+(\W+|_|$)(?!\\)`, ic),
	}
	rRejectHashedRes = []*regexp2.Regexp{
		mustRe(`^[0-9a-zA-Z]{32}`, 0),
		mustRe(`^[a-z0-9]{24}$`, 0),
		mustRe(`^[A-Z]{11}\d{3}$`, 0),
		mustRe(`^[a-z]{12}\d{3}$`, 0),
		mustRe(`^Backup_\d{5,}S\d{2}-\d{2}$`, 0),
		mustRe(`^123$`, 0),
		mustRe(`^abc$`, ic),
		mustRe(`^abc[-_. ]xyz`, ic),
		mustRe(`^b00bs$`, ic),
	}
	rSimpleTitleRe        = mustRe(`(?:(480|540|576|720|1080|2160)[ip]|[xh][\W_]?26[45]|DD\W?5\W1|[<>?*]|848x480|1280x720|1920x1080|3840x2160|4096x2160|(8|10)b(it)?|10-bit)\s*?(?![a-b0-9])`, ic)
	rSimpleReleaseTitleRe = mustRe(`\s*(?:[<>?*|])`, ic)
	rCleanQualityBrackets = mustRe(`\[[a-z0-9 ._-]+\]$`, ic)
)

// ParseRadarr reproduit la façon dont l'API /parse de Radarr obtient qualité, groupe et langues.
func ParseRadarr(title string) RadarrParsed {
	res := RadarrParsed{}
	if !radarrValidBeforeParsing(title) {
		return res
	}
	releaseTitle := replaceAll(fileExtensionRe, title, "")
	releaseTitle = strings.Trim(releaseTitle, "-_")
	releaseTitle = strings.NewReplacer("【", "[", "】", "]").Replace(releaseTitle)

	simpleTitle := replaceAll(rSimpleTitleRe, releaseTitle, "")
	simpleTitle = replaceAll(websitePrefixRe, simpleTitle, "")
	simpleTitle = replaceAll(rWebsitePostfix, simpleTitle, "")
	simpleTitle = replaceAll(torrentSuffixRe, simpleTitle, "")
	if out, err := rCleanQualityBrackets.ReplaceFunc(simpleTitle, func(m regexp2.Match) string {
		if rParseQualityName(m.String()).Name != rqUnknown.Name {
			return ""
		}
		return m.String()
	}, -1, -1); err == nil {
		simpleTitle = out
	}

	simpleRelease := replaceAll(rSimpleReleaseTitleRe, releaseTitle, "")
	for _, re := range rMovieTitleRes {
		m, _ := re.FindStringMatch(simpleTitle)
		if m == nil {
			continue
		}
		tg := m.GroupByName("title")
		if tg == nil || len(tg.Captures) == 0 || tg.String() == "(" {
			continue
		}
		runes := []rune(simpleRelease)
		idx, ln := tg.Index, tg.Length
		if idx < 0 || idx+ln > len(runes) {
			break // Radarr lèverait une exception : release non reconnue
		}
		if strings.TrimSpace(tg.String()) != "" {
			repl := "A Movie"
			if strings.Contains(tg.String(), ".") {
				repl = "A.Movie"
			}
			simpleRelease = string(runes[:idx]) + repl + string(runes[idx+ln:])
		}
		group := ParseRadarrReleaseGroup(simpleRelease)
		if sg := m.GroupByName("subgroup"); sg != nil && len(sg.Captures) > 0 && sg.String() != "" {
			group = sg.String()
		}
		res.Matched = true
		res.Group = group
		res.Languages = radarrLanguagesFor(simpleRelease, group)
		res.Quality = ParseRadarrQuality(title)
		return res
	}
	// Non reconnu : calcul sans remplacement du titre.
	res.Group = ParseRadarrReleaseGroup(simpleRelease)
	res.Languages = radarrLanguagesFor(simpleRelease, res.Group)
	res.Quality = ParseRadarrQuality(title)
	return res
}

func radarrLanguagesFor(simpleRelease, group string) []int {
	if strings.TrimSpace(group) != "" {
		simpleRelease = strings.ReplaceAll(simpleRelease, group, "RlsGrp")
	}
	return ParseRadarrLanguages(simpleRelease)
}

func radarrValidBeforeParsing(title string) bool {
	lower := strings.ToLower(title)
	if strings.Contains(lower, "password") && strings.Contains(lower, "yenc") {
		return false
	}
	hasAlnum := false
	for _, r := range title {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r > 127 {
			hasAlnum = true
			break
		}
	}
	if !hasAlnum {
		return false
	}
	bare := replaceAll(fileExtensionRe, title, "")
	for _, re := range rRejectHashedRes {
		if matched(re, bare) {
			return false
		}
	}
	return true
}
