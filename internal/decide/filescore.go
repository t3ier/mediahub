package decide

import (
	"strings"

	"mediahub/internal/decision"
	"mediahub/internal/parser"
)

// FileFormats : les formats que le titre d'une release reçoit pour un média connu, lus comme au moment de la
// décision. Sert à recalculer les fichiers en place après un changement de format ou de profil.
func (a *App) FileFormats(kind, title, mediaTitle string, origLang int, frenchIndexer bool, p *decision.Profile) []int {
	return a.proveFrench(title, frenchIndexer, a.titleFormats(kind, title, mediaTitle, origLang), p)
}

func (a *App) titleFormats(kind, title, mediaTitle string, origLang int) []int {
	if kind == "series" {
		q := parser.ParseQuality(title)
		langs := decision.AggregateLanguages(decision.LanguageInput{Parsed: parser.ParseLanguages(title), MediaKnown: true,
			ReleaseTitle: title, ReleaseTokens: title, MediaTitles: []string{mediaTitle}, OriginalLanguage: origLang}, sonarrLang)
		return a.Engine.Matching(decision.Release{Title: title, Group: parser.ParseReleaseGroup(title),
			Source: sonarrSources[strings.ToLower(q.Source)], Resolution: q.Resolution, Languages: langs, OriginalLanguage: origLang})
	}
	rp := parser.ParseRadarr(title)
	tokens := title
	if info := parser.ParseMovie(title); info != nil && info.SimpleReleaseTitle != "" {
		tokens = info.SimpleReleaseTitle
	}
	langs := decision.AggregateLanguages(decision.LanguageInput{Parsed: rp.Languages, MediaKnown: true,
		ReleaseTitle: title, ReleaseTokens: tokens, MediaTitles: []string{mediaTitle}, OriginalLanguage: origLang}, radarrLang)
	return a.Engine.Matching(decision.Release{Title: title, Group: rp.Group, Source: radarrSources[strings.ToLower(rp.Quality.Source)],
		Resolution: rp.Quality.Resolution, Modifier: radarrModifiers[strings.ToLower(rp.Quality.Modifier)], Languages: langs, OriginalLanguage: origLang})
}
