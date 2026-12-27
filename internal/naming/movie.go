package naming

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Movie : ce que le nom de fichier d'un film peut reprendre.
type Movie struct {
	Title, Original string
	Year, TmdbID    int
	ImdbID          string
}

// DefaultMovieFormat : format d'origine de Radarr.
const DefaultMovieFormat = "{Movie Title} ({Release Year}) {Quality Full}"

// ColonFormat traduit le réglage de Radarr (texte) vers celui de Sonarr (nombre) utilisé par Config.
func ColonFormat(radarr string) int {
	switch strings.ToLower(radarr) {
	case "dash":
		return 1
	case "spacedash":
		return 2
	case "spacedashspace":
		return 3
	case "smart":
		return 4
	}
	return 0
}

// BuildMovie renvoie le nom de fichier d'un film (extension comprise) selon le format donné, façon Radarr.
// Un jeton inconnu est une erreur, jamais ignoré en silence.
func (c Config) BuildMovie(format string, m Movie, f File) (string, error) {
	if strings.TrimSpace(format) == "" {
		return "", fmt.Errorf("format de nommage vide")
	}
	var firstErr error
	out := tokenRe.ReplaceAllStringFunc(format, func(s string) string {
		sub := tokenRe.FindStringSubmatch(s)
		prefix, token, suffix := sub[1], strings.ToLower(sub[2]), sub[4]
		val, ok := movieValue(token, m, f)
		if !ok {
			if firstErr == nil {
				firstErr = fmt.Errorf("jeton de nommage non géré : {%s}", sub[2])
			}
			return ""
		}
		if val == "" {
			return ""
		}
		return prefix + val + suffix
	})
	if firstErr != nil {
		return "", firstErr
	}
	// « {edition-{Edition Tags}} » sans édition laisse « {edition-} » : l'enveloppe vide est retirée, avec le tiret qui
	// l'introduisait.
	out = danglingDash.ReplaceAllString(emptyTag.ReplaceAllString(out, ""), " $1")
	out = strings.TrimRight(strings.TrimSpace(multiSpace.ReplaceAllString(cleanFileName(out, c), " ")), " ._-")
	if out == "" {
		return "", fmt.Errorf("le format donne un nom vide")
	}
	return out + f.Extension, nil
}

var (
	emptyTag     = regexp.MustCompile(`\{[A-Za-z]+-\}`)
	danglingDash = regexp.MustCompile(`\s-\s+(\[|\{|$)`)
)

var threeDRe = regexp.MustCompile(`(?i)(?:^|[ ._-])(?:3D|H?-?SBS|H?-?OU|Half-?SBS|Half-?OU)(?:[ ._-]|$)`)

// titleThe : « The Matrix » → « Matrix, The » (classement sans l'article).
func titleThe(t string) string {
	for _, a := range []string{"The ", "A ", "An ", "Le ", "La ", "Les ", "L'"} {
		if len(t) > len(a) && strings.EqualFold(t[:len(a)], a) {
			return strings.TrimSpace(t[len(a):]) + ", " + strings.TrimSpace(t[:len(a)])
		}
	}
	return t
}

func movieValue(token string, m Movie, f File) (string, bool) {
	switch token {
	case "movie title":
		return m.Title, true
	case "movie cleantitle":
		return CleanTitle(m.Title), true
	case "movie titlethe":
		return titleThe(m.Title), true
	case "movie cleantitlethe":
		return CleanTitle(titleThe(m.Title)), true
	case "movie originaltitle":
		if m.Original != "" {
			return m.Original, true
		}
		return m.Title, true
	case "movie titlefirstcharacter":
		for _, r := range titleThe(m.Title) {
			if isWord(r) {
				return strings.ToUpper(string(r)), true
			}
		}
		return "_", true
	case "release year":
		if m.Year > 0 {
			return strconv.Itoa(m.Year), true
		}
		return "", true
	case "tmdbid":
		if m.TmdbID > 0 {
			return strconv.Itoa(m.TmdbID), true
		}
		return "", true
	case "imdbid":
		return m.ImdbID, true
	case "edition tags":
		return "", true
	case "original title":
		return f.SceneName, true
	case "custom formats":
		return strings.Join(f.CustomFormats, " "), true
	case "quality full":
		return qualityFull(f, false), true
	case "quality title":
		return f.QualityName, true
	case "release group":
		return f.ReleaseGroup, true
	case "mediainfo audiocodec":
		return f.MediaInfo.AudioCodec, true
	case "mediainfo audiochannels":
		return f.MediaInfo.AudioChannels, true
	case "mediainfo videocodec":
		return f.MediaInfo.VideoCodec, true
	case "mediainfo videodynamicrange":
		if f.MediaInfo.VideoDynamicRangeType != "" {
			return "HDR", true
		}
		return "", true
	case "mediainfo videodynamicrangetype":
		return f.MediaInfo.VideoDynamicRangeType, true
	case "mediainfo videobitdepth":
		if f.MediaInfo.VideoBitDepth > 0 {
			return strconv.Itoa(f.MediaInfo.VideoBitDepth), true
		}
		return "", true
	case "mediainfo audiolanguages":
		return audioLanguages(f.MediaInfo.AudioLanguages), true
	case "mediainfo 3d":
		// Radarr écrit « 3D » quand le fichier porte deux vues ; l'analyse du fichier ne le dit pas ici, le nom de la
		// release si (3D, SBS, OU).
		if threeDRe.MatchString(f.SceneName) {
			return "3D", true
		}
		return "", true
	case "mediainfo simple":
		return strings.TrimSpace(f.MediaInfo.VideoCodec + " " + f.MediaInfo.AudioCodec), true
	case "mediainfo full":
		return strings.TrimSpace(f.MediaInfo.VideoCodec + " " + f.MediaInfo.AudioCodec + " " + audioLanguages(f.MediaInfo.AudioLanguages)), true
	case "movie cleanoriginaltitle":
		if m.Original != "" {
			return CleanTitle(m.Original), true
		}
		return CleanTitle(m.Title), true
	case "original filename":
		return f.SceneName, true
	case "mediainfo subtitlelanguages", "movie collection", "movie certification":
		return "", true // jetons de Radarr sans donnée dans mediahub : vides, comme dans Radarr quand l'information manque
	}
	return "", false
}
