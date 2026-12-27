package parser

import (
	"strings"

	"github.com/dlclark/regexp2"
)

var (
	releaseGroupRe  = mustRe(`-(?<releasegroup>[A-Za-zÀ-ÖØ-öø-ÿ0-9]+(?<part2>-[A-Za-zÀ-ÖØ-öø-ÿ0-9]+)?(?!.+?(?:HDTV|SDTV|480p|576p|720p|1080p|2160p)))(?<!(?:HDTV|SDTV|WEB-DL|Blu-Ray|480p|576p|720p|1080p|2160p|DTS-HD|DTS-X|DTS-MA|DTS-ES|-ES|-EN|-CAT|-GER|-FRA|-FRE|-ITA|\d{1,2}-bit|[ ._]\d{4}-\d{2}|-\d{2})(?:\k<part2>)?)(?:\b|[-._ ]|$)|[-._ ]\[(?<releasegroup>[A-Za-zÀ-ÖØ-öø-ÿ0-9]+)\]$`, ic)
	invalidGroupRe  = mustRe(`^([se]\d+|[0-9a-f]{8})$`, ic)
	animeGroupRe    = mustRe(`^(?:\[(?<subgroup>(?!\s).+?(?<!\s))\](?:_|-|\s|\.)?)`, ic)
	exceptionExact  = mustRe(`(?:(?<releasegroup>Fight-BB|VARYG|E\.N\.D|KRaLiMaRKo|BluDragon|DarQ|KCRT|BEN[_. ]THE[_. ]MEN|TAoE|QxR|Vialle)\b)`, ic)
	exceptionGroup  = mustRe(`(?<=[._ \[])(?<releasegroup>(Joy|ImE|UTR|t3nzin|Anime Time|Project Angel|Hakata Ramen|HONE|Vyndros|SEV|Garshasp|Kappa|Natty|RCVR|SAMPA|YOGI|r00t|EDGE2020|Celdra)(?=\]|\)))`, ic)
	cleanGroupRe    = mustRe(`^(.*?[-._ ](S\d+E\d+)[-._ ])|(-(RP|1|NZBGeek|\[N-Z-B\]|Obfuscated|Scrambled|sample|Pre|postbot|xpost|Rakuv[a-z0-9]*|WhiteRev|BUYMORE|AsRequested|AlternativeToRequested|GEROV|Z0iDS3N|Chamele0n|4P|4Planet|AlteZachen|RePACKPOST))+$`, ic)
	websitePrefixRe = mustRe(`^(?:(?:\[|\()\s*)?(?:www\.)?[-a-z0-9-]{1,256}\.(?<!Naruto-Kun\.)(?:[a-z]{2,6}\.[a-z]{2,6}|xn--[a-z0-9-]{4,}|[a-z]{2,})\b(?:\s*(?:\]|\))|[ -]{2,})[ -]*`, ic)
	torrentSuffixRe = mustRe(`\[(?:ettv|rartv|rarbg|cttv|publichd)\]$`, ic)
	fileExtensionRe = mustRe(`\.(?:mkv|mp4|m4v|avi|wmv|mov|mpg|mpeg|ts|m2ts|flv|webm|divx|ogm|vob|iso|nzb|torrent)$`, ic)
)

func replaceAll(re *regexp2.Regexp, s, repl string) string {
	out, err := re.Replace(s, repl, -1, -1)
	if err != nil {
		return s
	}
	return out
}

// ParseReleaseGroup renvoie le groupe de release ("" si inconnu).
func ParseReleaseGroup(title string) string {
	title = strings.TrimSpace(title)
	title = replaceAll(fileExtensionRe, title, "")
	// (les remplacements préalables propres aux sorties chinoises de Sonarr ne sont pas portés)
	title = replaceAll(websitePrefixRe, title, "")
	title = replaceAll(torrentSuffixRe, title, "")

	if m, _ := animeGroupRe.FindStringMatch(title); m != nil {
		return m.GroupByName("subgroup").String()
	}
	title = replaceAll(cleanGroupRe, title, "")

	if g := lastGroup(exceptionGroup, title); g != "" {
		return g
	}
	if g := lastGroup(exceptionExact, title); g != "" {
		return g
	}
	g := lastGroup(releaseGroupRe, title)
	if g == "" {
		return ""
	}
	if isInt(g) || matched(invalidGroupRe, g) {
		return ""
	}
	return g
}

func lastGroup(re *regexp2.Regexp, s string) string {
	var last *regexp2.Match
	for m, _ := re.FindStringMatch(s); m != nil; m, _ = re.FindNextMatch(m) {
		last = m
	}
	if last == nil {
		return ""
	}
	// plusieurs groupes nommés "releasegroup" : .NET les fusionne ; on prend la dernière capture non vide
	g := last.GroupByName("releasegroup")
	if g == nil || len(g.Captures) == 0 {
		return ""
	}
	return g.Captures[len(g.Captures)-1].String()
}

func isInt(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
