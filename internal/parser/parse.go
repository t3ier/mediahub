package parser

// Parsed regroupe ce que le moteur de décision attend d'un titre de release.
type Parsed struct {
	Quality   Quality
	Group     string
	Languages []int
}

// ReleaseTokens renvoie la partie du titre qui suit le numéro d'épisode (ParsedEpisodeInfo.ReleaseTokens de
// Sonarr, où les langues sont analysées). Valeur exacte issue de ParseEpisode ; si le titre n'est pas reconnu
// comme épisode, le titre entier est renvoyé.
func ReleaseTokens(title string) string {
	if e := ParseEpisode(title); e != nil {
		return e.ReleaseTokens
	}
	return title
}

// Parse analyse un titre de release (comportement Sonarr).
func Parse(title string) Parsed {
	return Parsed{
		Quality:   ParseQuality(title),
		Group:     ParseReleaseGroup(title),
		Languages: ParseLanguages(ReleaseTokens(title)),
	}
}
