package parser

import "strings"

var (
	punctuationRe        = mustRe(`[^\w\s]`, 0)
	duplicateSpacesRe    = mustRe(`\s{2,}`, 0)
	partRe               = mustRe(`\(\d+\)$`, 0)
	specialEpisodeWordRe = mustRe(`\b(part|special|edition|christmas)\b\s?`, ic)
	multiRe              = mustRe(`[_. ](?<multi>multi)[_. ]`, ic)
	specialEpisodeRe1    = mustRe(`\.S\d+E00\.(?<episodetitle>.+?)(?:\.(?:720p|1080p|2160p|HDTV|WEB|WEBRip|WEB-DL)\.|$)`, ic)
	specialEpisodeRe2    = mustRe(`\.S\d+\.Special\.(?<episodetitle>.+?)(?:\.(?:720p|1080p|2160p|HDTV|WEB|WEBRip|WEB-DL)\.|$)`, ic)
)

// HasMultipleLanguages : le titre contient « multi » entre séparateurs (identique chez Sonarr et Radarr).
func HasMultipleLanguages(title string) bool { return matched(multiRe, title) }

func collapseSpaces(s string) string {
	s = replaceAll(punctuationRe, s, " ")
	s = replaceAll(duplicateSpacesRe, s, " ")
	return strings.ToLower(strings.TrimSpace(s))
}

// NormalizeEpisodeTitle reproduit Parser.NormalizeEpisodeTitle de Sonarr 4.0.20.3014.
func NormalizeEpisodeTitle(title string) string {
	if m, _ := specialEpisodeRe1.FindStringMatch(title); m != nil {
		title = m.GroupByName("episodetitle").String()
	} else if m, _ := specialEpisodeRe2.FindStringMatch(title); m != nil {
		title = m.GroupByName("episodetitle").String()
	}
	title = replaceAll(partRe, title, "")
	return collapseSpaces(title)
}

// NormalizeMovieTitle reproduit Parser.NormalizeMovieTitle de Radarr 6.4.4.10685.
func NormalizeMovieTitle(title string) string {
	return collapseSpaces(replaceAll(specialEpisodeWordRe, title, ""))
}
