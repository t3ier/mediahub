package parser

import (
	"regexp"
	"strconv"
)

// Numéro absolu écrit sans marque de saison (« Titre.175.mkv », « Titre 1173 ») : l'analyseur, repris de Sonarr, y lit une
// saison et un épisode (S01E75, S11E73). Pour un anime, ce numéro est le plus souvent absolu.

var explicitSeason = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?:s\d{1,2}[ ._-]*e\d|\d{1,2}x\d{2,3}(?:[^a-z0-9]|$)|saisons?[ ._]?\d|seasons?[ ._]?\d)`)

// ExplicitSeason : le nom écrit lui-même une saison (« S01E05 », « 1x05 », « Saison 2 »).
func ExplicitSeason(name string) bool { return explicitSeason.MatchString(name) }

// CompactAbsolute rend le numéro entier (175) quand la saison et l'épisode lus (1 et 75) viennent d'un seul nombre du nom,
// sans marque de saison ; 0 sinon. À l'appelant de vérifier que ce numéro absolu existe.
func CompactAbsolute(name string, info *EpisodeInfo) int {
	if info == nil || info.SeasonNumber <= 0 || len(info.EpisodeNumbers) != 1 || len(info.AbsoluteEpisodeNumbers) > 0 ||
		info.FullSeason || info.Special || info.EpisodeNumbers[0] > 99 || ExplicitSeason(name) {
		return 0
	}
	n := info.SeasonNumber*100 + info.EpisodeNumbers[0]
	if !regexp.MustCompile(`(?:^|[^0-9])0*` + strconv.Itoa(n) + `(?:[^0-9]|$)`).MatchString(name) {
		return 0
	}
	return n
}
