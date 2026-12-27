package decision

import "strings"

// Port de AggregateLanguages (Sonarr 4.0.20.3014 et Radarr 6.4.4.10685 : même algorithme).
// C'est ce qui détermine les langues vues par les formats personnalisés lors d'une vraie décision.

// LanguageInput regroupe les entrées de l'agrégation des langues.
type LanguageInput struct {
	Parsed                []int    // langues déduites du titre
	ReleaseLanguages      []int    // langues fournies par l'indexeur (ou saisies), vide sinon
	MediaKnown            bool     // la release est rattachée à une série / un film de la bibliothèque
	ReleaseTitle          string   // titre brut de la release (nécessaire au réglage multiLanguages)
	ReleaseTokens         string   // Sonarr : ReleaseTokens ou titre ; Radarr : SimpleReleaseTitle ou titre
	MediaTitles           []string // Sonarr : titres des épisodes ; Radarr : titre du film
	IndexerMultiLanguages []int    // réglage « multiLanguages » de l'indexeur
	OriginalLanguage      int      // langue originale de la série / du film
}

// LanguageFuncs injecte les fonctions de l'application concernée (Sonarr ou Radarr).
type LanguageFuncs struct {
	Parse       func(string) []int
	Normalize   func(string) string
	HasMultiple func(string) bool
}

func contains(l []int, v int) bool {
	for _, x := range l {
		if x == v {
			return true
		}
	}
	return false
}

// except reproduit Enumerable.Except : éléments de a absents de b, sans doublon, ordre conservé.
func except(a, b []int) []int {
	var out []int
	for _, x := range a {
		if !contains(b, x) && !contains(out, x) {
			out = append(out, x)
		}
	}
	return out
}

func isUnknownOnly(l []int) bool { return len(l) == 0 || (len(l) == 1 && l[0] == 0) }

// AggregateLanguages renvoie les langues finales d'une release.
func AggregateLanguages(in LanguageInput, fn LanguageFuncs) []int {
	languages := append([]int(nil), in.Parsed...)
	if !in.MediaKnown {
		if len(in.ReleaseLanguages) > 0 {
			return append([]int(nil), in.ReleaseLanguages...)
		}
		return languages
	}

	if len(in.ReleaseLanguages) > 0 {
		languages = append([]int(nil), in.ReleaseLanguages...)
	} else {
		tokens := []rune(in.ReleaseTokens)
		normalizedTokens := strings.ToLower(fn.Normalize(in.ReleaseTokens))
		var toRemove []int
		for _, title := range in.MediaTitles {
			titleLangs := fn.Parse(title)
			if contains(titleLangs, 0) {
				continue
			}
			normalizedTitle := fn.Normalize(title)
			idx := strings.Index(normalizedTokens, strings.ToLower(normalizedTitle))
			if idx >= 0 {
				// comme Sonarr/Radarr : l'index vient du texte normalisé, la suppression s'applique au texte d'origine
				start := min(len([]rune(normalizedTokens[:idx])), len(tokens))
				end := min(start+len([]rune(normalizedTitle)), len(tokens))
				tokens = append(tokens[:start:start], tokens[end:]...)
				toRemove = append(toRemove, titleLangs...)
			}
		}
		toRemove = except(toRemove, fn.Parse(string(tokens)))
		languages = except(languages, toRemove)
	}

	if in.ReleaseTitle != "" && len(in.IndexerMultiLanguages) > 0 && fn.HasMultiple(in.ReleaseTitle) {
		if isUnknownOnly(languages) {
			languages = append([]int(nil), in.IndexerMultiLanguages...)
		} else {
			languages = append(languages, except(in.IndexerMultiLanguages, languages)...)
		}
	}

	if isUnknownOnly(languages) {
		languages = []int{in.OriginalLanguage}
	}

	if contains(languages, LangOriginal) {
		var kept []int
		for _, l := range languages {
			if l != LangOriginal {
				kept = append(kept, l)
			}
		}
		languages = kept
		if !contains(languages, in.OriginalLanguage) {
			languages = append(languages, in.OriginalLanguage)
		} else {
			languages = append(languages, 0)
		}
	}
	return languages
}
