package match

// Arcs nommés (« Bleach - Sennen Kessen-hen », « Thousand-Year Blood War ») : la release porte le nom de l'arc et
// numérote à partir de lui, alors que la bibliothèque le range dans une saison (17 pour cet exemple).

import (
	"regexp"
	"strings"
	"time"
)

// Arc : nom d'arc, tel qu'il figure dans un titre alternatif, et la saison qu'il désigne.
type Arc struct {
	Phrase string // mots en minuscules, entourés d'espaces
	Season int
}

var nonWord = regexp.MustCompile(`[^a-z0-9]+`)

func words(s string) string {
	return " " + strings.TrimSpace(nonWord.ReplaceAllString(strings.ToLower(s), " ")) + " "
}

// arcOf : le reste d'un titre alternatif qui commence par le titre de la série (au moins deux mots, sans chiffre ni
// « season » : « S2 » ou « 2nd Season » ne sont pas des arcs).
func arcOf(series, alias string) (string, bool) {
	s, a := words(series), words(alias)
	if !strings.HasPrefix(a, s) {
		return "", false
	}
	rest := " " + a[len(s):]
	if len(strings.Fields(rest)) < 2 || strings.ContainsAny(rest, "0123456789") || strings.Contains(rest, " season ") {
		return "", false
	}
	return rest, true
}

// ArcSeason : saison désignée par le nom d'arc présent dans le titre de la release, 0 sinon.
func ArcSeason(arcs []Arc, release string) int {
	r := words(release)
	for _, a := range arcs {
		if strings.Contains(r, a.Phrase) {
			return a.Season
		}
	}
	return 0
}

// ArcNumbers traduit la numérotation d'une release d'arc en numéros de la saison arc. season, eps et abs viennent du
// titre ; air donne la date de diffusion des épisodes de la saison, dans l'ordre. ok=false : traduction incertaine,
// la release ne doit pas être prise.
//
//   - « S17E05 » : déjà juste.
//   - « 48 » ou « S01E03 » : comptés depuis le début de l'arc.
//   - « S02E01 » : deuxième partie de l'arc (les parties sont séparées par plus de quatre mois sans diffusion).
func ArcNumbers(arc, season int, eps, abs []int, air []string) ([]int, bool) {
	offset, limit := 0, len(air)
	if len(eps) == 0 {
		eps = abs
	} else if season == arc {
		return eps, true
	} else if season > 1 {
		starts := []int{0}
		for i := 1; i < len(air); i++ {
			x, err1 := time.Parse("2006-01-02", air[i-1])
			y, err2 := time.Parse("2006-01-02", air[i])
			if err1 == nil && err2 == nil && y.Sub(x) > 120*24*time.Hour {
				starts = append(starts, i)
			}
		}
		if season > len(starts) {
			return nil, false
		}
		offset = starts[season-1]
		if season < len(starts) {
			limit = starts[season]
		}
	}
	var out []int
	for _, n := range eps {
		if n < 1 || n+offset > limit {
			return nil, false
		}
		out = append(out, n+offset)
	}
	return out, len(out) > 0
}
