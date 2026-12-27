package parser

import "strings"

// Port de ReleaseGroupParser de Radarr 6.4.4.10685.

var (
	rReleaseGroupRe = mustRe(`-(?<releasegroup>[a-z0-9]+(?<part2>-[a-z0-9]+)?(?!.+?(?:480p|576p|720p|1080p|2160p)))(?<!(?:WEB-(DL|Rip)|Blu-Ray|480p|576p|720p|1080p|2160p|DTS-HD|DTS-X|DTS-MA|DTS-ES|-ES|-EN|-CAT|-ENG|-JAP|-GER|-FRA|-FRE|-ITA|-HDRip|\d{1,2}-bit|[ ._]\d{4}-\d{2}|-\d{2}|tmdb(id)?-(?<tmdbid>\d+)|(?<imdbid>tt\d{7,8}))(?:\k<part2>)?)(?:\b|[-._ ]|$)|[-._ ]\[(?<releasegroup>[a-z0-9]+)\]$`, ic)
	rExceptionExact = mustRe(`\b(?<releasegroup>KRaLiMaRKo|E\.N\.D|D\-Z0N3|Koten_Gars|BluDragon|ZØNEHD|HQMUX|VARYG|YIFY|YTS(.(MX|LT|AG))?|TMd|Eml HDTeam|LMain|DarQ|BEN THE MEN|TAoE|QxR|126811)\b`, ic)
	rExceptionGroup = mustRe(`(?<=[._ \[])(?<releasegroup>(Silence|afm72|Panda|Ghost|MONOLITH|Tigole|Joy|ImE|UTR|t3nzin|Anime Time|Project Angel|Hakata Ramen|HONE|GiLG|Vyndros|SEV|Garshasp|Kappa|Natty|RCVR|SAMPA|YOGI|r00t|EDGE2020|RZeroX|FreetheFish|Anna|Bandi|Qman|theincognito|HDO|DusIctv|DHD|CtrlHD|-ZR-|ADC|XZVN|RH|Kametsu|Celdra)(?=\]|\)))`, ic)
	rCleanGroupRe   = mustRe(`(-(RP|1|NZBGeek|Obfuscated|Obfuscation|Scrambled|sample|Pre|postbot|xpost|Rakuv[a-z0-9]*|WhiteRev|BUYMORE|AsRequested|AlternativeToRequested|GEROV|Z0iDS3N|Chamele0n|4P|4Planet|AlteZachen|RePACKPOST))+$`, ic)
	rWebsitePostfix = mustRe(`(?:\[\s*)?(?:www\.)?[-a-z0-9-]{1,256}\.(?:xn--[a-z0-9-]{4,}|[a-z]{2,6})\b(?:\s*\])$`, ic)
)

// ParseRadarrReleaseGroup renvoie le groupe de release ("" si inconnu).
func ParseRadarrReleaseGroup(title string) string {
	title = strings.TrimSpace(title)
	title = replaceAll(fileExtensionRe, title, "")
	title = replaceAll(websitePrefixRe, title, "")
	title = replaceAll(torrentSuffixRe, title, "")

	if m, _ := animeGroupRe.FindStringMatch(title); m != nil {
		return m.GroupByName("subgroup").String()
	}
	title = replaceAll(rCleanGroupRe, title, "")

	if g := lastGroup(rExceptionExact, title); g != "" {
		return g
	}
	if g := lastGroup(rExceptionGroup, title); g != "" {
		return g
	}
	g := lastGroup(rReleaseGroupRe, title)
	if g == "" || isInt(g) || matched(invalidGroupRe, g) {
		return ""
	}
	return g
}
