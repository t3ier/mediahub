package parser

import (
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Titres « nettoyés » servant à rattacher une release à une série ou à un film :
// ports de CleanSeriesTitle (Sonarr 4.0.20.3014) et CleanMovieTitle (Radarr 6.4.4.10685).

var (
	sonarrNormalizeRe = mustRe(`((?:\b|_)(?<!^)([aà](?!$)|an|the|and|or|of)(?!$)(?:\b|_))|\W|_`, ic)
	radarrNormalizeRe = mustRe(`((?:\b|_)(?<!^|[^a-zA-Z0-9_']\w[^a-zA-Z0-9_'])([aà](?!$|[^a-zA-Z0-9_']\w[^a-zA-Z0-9_'])|an|the|and|or|of)(?!$)(?:\b|_))|\W|_`, ic)
	percentRe         = mustRe(`(?<=\b\d+)%`, 0)
)

// removeAccent : décomposition NFD puis suppression des marques non espaçantes (StringExtensions.RemoveAccent).
func removeAccent(s string) string {
	var b strings.Builder
	for _, r := range norm.NFD.String(s) {
		if !unicode.Is(unicode.Mn, r) {
			b.WriteRune(r)
		}
	}
	return norm.NFC.String(b.String())
}

func isInteger(s string) bool {
	_, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return err == nil
}

// CleanSeriesTitle reproduit Parser.CleanSeriesTitle de Sonarr.
func CleanSeriesTitle(title string) string {
	if strings.TrimSpace(title) == "" || isInteger(title) {
		return title
	}
	title = replaceAll(percentRe, title, "percent")
	return removeAccent(strings.ToLower(replaceAll(sonarrNormalizeRe, title, "")))
}

var umlauts = strings.NewReplacer("ä", "ae", "ö", "oe", "ü", "ue", "Ä", "Ae", "Ö", "Oe", "Ü", "Ue", "ß", "ss")

// CleanMovieTitle reproduit Parser.CleanMovieTitle de Radarr.
func CleanMovieTitle(title string) string {
	if strings.TrimSpace(title) == "" || isInteger(title) {
		return title
	}
	return removeAccent(umlauts.Replace(strings.ToLower(replaceAll(radarrNormalizeRe, title, ""))))
}
