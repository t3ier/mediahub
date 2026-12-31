// Package match rattache une release (titre analysé) à une série ou un film de la bibliothèque,
// comme ParsingService de Sonarr 4.0.20.3014 et Radarr 6.4.4.10685.
//
// Limites connues : les correspondances de scène (xem/tvdb) que Sonarr télécharge n'existent pas ici ;
// seuls les titres alternatifs des séries de la bibliothèque sont connus (champ alternateTitles de l'API).
// Les chiffres romains/arabes de Radarr et les traductions TMDB ne sont pas gérés.
package match

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	"mediahub/internal/parser"
)

// Type indique comment le média a été trouvé.
type Type string

const (
	ByTitle Type = "title"
	ByAlias Type = "alias"
	ByID    Type = "id"
)

// Series est une série de la bibliothèque.
type Series struct {
	ID        int // identifiant source (Sonarr)
	Title     string
	Clean     string
	Year      int
	TvdbID    int
	Runtime   int
	French    string         // titre français nettoyé, essayé en dernier
	Alias     map[string]int // titre alternatif nettoyé → saison de scène (-1 : toutes)
	Arcs      []Arc          // noms d'arcs qui désignent une saison
	ProfileID int
	Monitored bool
	Anime     bool
	OrigLang  int
}

// Movie est un film de la bibliothèque.
type Movie struct {
	ID            int
	Title         string
	Clean         string
	CleanOriginal string
	Year          int
	SecondaryYear int
	TmdbID        int
	ImdbID        string
	Runtime       int
	AltClean      map[string]bool
	ProfileID     int
	Monitored     bool
	OrigLang      int
}

// Library regroupe les séries et films rattachables.
type Library struct {
	Series []*Series
	Movies []*Movie
}

type langField struct {
	ID int `json:"id"`
}

// AddSeries ajoute une série à partir du JSON de l'API Sonarr.
func (l *Library) AddSeries(raw []byte) error {
	var in struct {
		ID              int       `json:"id"`
		Title           string    `json:"title"`
		TitleFR         string    `json:"titleFR"`
		CleanTitle      string    `json:"cleanTitle"`
		Year            int       `json:"year"`
		TvdbID          int       `json:"tvdbId"`
		Runtime         int       `json:"runtime"`
		ProfileID       int       `json:"qualityProfileId"`
		Monitored       bool      `json:"monitored"`
		SeriesType      string    `json:"seriesType"`
		OriginalLang    langField `json:"originalLanguage"`
		AlternateTitles []struct {
			Title       string `json:"title"`
			SceneSeason *int   `json:"sceneSeasonNumber"`
		} `json:"alternateTitles"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return err
	}
	s := &Series{ID: in.ID, Title: in.Title, Clean: in.CleanTitle, Year: in.Year, TvdbID: in.TvdbID, Runtime: in.Runtime,
		ProfileID: in.ProfileID, Monitored: in.Monitored, Anime: in.SeriesType == "anime", OrigLang: in.OriginalLang.ID,
		French: strings.ToLower(parser.CleanSeriesTitle(in.TitleFR)), Alias: map[string]int{}}
	for _, a := range in.AlternateTitles {
		season := -1
		if a.SceneSeason != nil {
			season = *a.SceneSeason
		}
		s.Alias[parser.CleanSeriesTitle(a.Title)] = season
		if phrase, ok := arcOf(in.Title, a.Title); ok && season > 0 {
			s.Arcs = append(s.Arcs, Arc{phrase, season})
		}
	}
	// Nom de saison (« Rising ») : ce qu'un titre alternatif propre à une saison ajoute à un titre de la série. Un
	// tracker l'accole aussi aux autres titres (« Fighting Spirit Rising ») : chaque combinaison devient un alias.
	bases := []string{words(in.Title)}
	for _, a := range in.AlternateTitles {
		if a.SceneSeason == nil || *a.SceneSeason < 0 {
			bases = append(bases, words(a.Title))
		}
	}
	names := map[string]int{}
	for _, a := range in.AlternateTitles {
		if a.SceneSeason == nil || *a.SceneSeason <= 0 {
			continue
		}
		for _, b := range bases {
			rest := strings.TrimPrefix(words(a.Title), b)
			if w := words(a.Title); len(b) > 2 && rest != w && strings.TrimSpace(rest) != "" && !strings.ContainsAny(rest, "0123456789") &&
				!strings.Contains(" "+rest, " season ") && !strings.Contains(" "+rest, " saison ") {
				names[rest] = *a.SceneSeason
			}
		}
	}
	for rest, season := range names {
		for _, b := range bases {
			if key := parser.CleanSeriesTitle(b + rest); len(b) > 2 {
				if _, ok := s.Alias[key]; !ok {
					s.Alias[key] = season
				}
			}
		}
	}
	l.Series = append(l.Series, s)
	return nil
}

// AddMovie ajoute un film à partir du JSON de l'API Radarr.
func (l *Library) AddMovie(raw []byte) error {
	var in struct {
		ID              int       `json:"id"`
		Title           string    `json:"title"`
		CleanTitle      string    `json:"cleanTitle"`
		OriginalTitle   string    `json:"originalTitle"`
		TitleFR         string    `json:"titleFR"`
		Year            int       `json:"year"`
		SecondaryYear   int       `json:"secondaryYear"`
		TmdbID          int       `json:"tmdbId"`
		ImdbID          string    `json:"imdbId"`
		Runtime         int       `json:"runtime"`
		ProfileID       int       `json:"qualityProfileId"`
		Monitored       bool      `json:"monitored"`
		OriginalLang    langField `json:"originalLanguage"`
		AlternateTitles []struct {
			Title string `json:"title"`
		} `json:"alternateTitles"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return err
	}
	m := &Movie{ID: in.ID, Title: in.Title, Clean: in.CleanTitle, Year: in.Year, SecondaryYear: in.SecondaryYear,
		TmdbID: in.TmdbID, ImdbID: in.ImdbID, Runtime: in.Runtime, ProfileID: in.ProfileID, Monitored: in.Monitored,
		OrigLang: in.OriginalLang.ID, AltClean: map[string]bool{}}
	if in.OriginalTitle != "" {
		m.CleanOriginal = parser.CleanMovieTitle(in.OriginalTitle)
	}
	for _, a := range in.AlternateTitles {
		m.AltClean[parser.CleanMovieTitle(a.Title)] = true
	}
	// le titre affiché : le titre nettoyé de la fiche peut être celui d'une autre langue
	for _, t := range []string{in.Title, in.TitleFR} {
		if c := parser.CleanMovieTitle(t); c != "" {
			m.AltClean[c] = true
		}
	}
	l.Movies = append(l.Movies, m)
	return nil
}

// SceneSeason : saison que désigne le titre lu dans une release, quand c'est un titre alternatif propre à une saison
// (« Titre S2 », « Titre Rising », avec ou sans année) ; 0 pour un titre de toute la série.
func (s *Series) SceneSeason(seriesTitle string) int {
	for _, t := range []string{seriesTitle, trailingYear.ReplaceAllString(seriesTitle, "$1")} {
		// « Tokyo Ghoul A », une fois nettoyé, n'est plus que le titre de la série : il ne désigne alors aucune saison
		if c := parser.CleanSeriesTitle(t); !strings.EqualFold(c, s.Clean) {
			if n := s.Alias[c]; n > 0 {
				return n
			}
		}
	}
	return 0
}

var trailingYear = regexp.MustCompile(`^(.+?)[\s._(\[-]+((?:19|20)\d{2})[)\]]?$`)

func atoi(v string) int {
	n, _ := strconv.Atoi(v)
	return n
}

// MatchSeries reproduit ParsingService.FindSeries (sans recherche, sans identifiants externes) :
// alias de la bibliothèque, puis titre nettoyé, puis titre sans année + année. Un résultat ambigu vaut « inconnu ».
func (l *Library) MatchSeries(seriesTitle string, titleWithoutYear string, year int) (*Series, Type) {
	clean := parser.CleanSeriesTitle(seriesTitle)
	if clean == "" {
		return nil, ""
	}
	var byAlias []*Series
	for _, s := range l.Series {
		if _, ok := s.Alias[clean]; ok {
			byAlias = append(byAlias, s)
		}
	}
	if len(byAlias) == 1 {
		return byAlias[0], ByAlias
	}
	if len(byAlias) > 1 {
		return nil, ""
	}
	var byTitle []*Series
	for _, s := range l.Series {
		if s.Clean == strings.ToLower(clean) {
			byTitle = append(byTitle, s)
		}
	}
	if len(byTitle) == 1 {
		return byTitle[0], ByTitle
	}
	if len(byTitle) > 1 {
		return nil, ""
	}
	// « House of the Dragon 2022 » : l'année suit le titre, sans que l'appelant l'ait séparée.
	if year == 0 {
		if m := trailingYear.FindStringSubmatch(seriesTitle); m != nil {
			titleWithoutYear, year = m[1], atoi(m[2])
		}
	}
	if year > 0 {
		c := strings.ToLower(parser.CleanSeriesTitle(titleWithoutYear))
		var found []*Series
		for _, s := range l.Series {
			if s.Clean == c && s.Year == year {
				found = append(found, s)
			}
		}
		if len(found) == 1 {
			return found[0], ByTitle
		}
		// « Titre.Alternatif.2013 » : l'année se retire aussi devant un titre alternatif. Celui d'une saison précise
		// porte l'année de cette saison, pas celle de la série.
		if len(found) == 0 {
			bare := parser.CleanSeriesTitle(titleWithoutYear)
			for _, s := range l.Series {
				if season, ok := s.Alias[bare]; ok && (s.Year == year || season > 0) {
					found = append(found, s)
				}
			}
			if len(found) == 1 {
				return found[0], ByAlias
			}
		}
	}
	// titre français, avec ou sans l'année (« L Attaque des Titans 2013 »)
	var french []*Series
	bare := strings.ToLower(parser.CleanSeriesTitle(titleWithoutYear))
	for _, s := range l.Series {
		if s.French != "" && (s.French == strings.ToLower(clean) || year > 0 && s.Year == year && s.French == bare) {
			french = append(french, s)
		}
	}
	if len(french) == 1 {
		return french[0], ByAlias
	}
	return nil, ""
}

func yearOK(m *Movie, year int) bool {
	return year <= 1800 || m.Year == year || m.SecondaryYear == year
}

// MatchMovie reproduit MovieService.FindByTitle : identifiants IMDb/TMDb si fournis, puis titres.
func (l *Library) MatchMovie(titles []string, year int, imdbID string, tmdbID int) (*Movie, Type) {
	if imdbID != "" && imdbID != "0" {
		for _, m := range l.Movies {
			if m.ImdbID == imdbID && yearOK(m, year) {
				return m, ByID
			}
		}
	}
	if tmdbID > 0 {
		for _, m := range l.Movies {
			if m.TmdbID == tmdbID && yearOK(m, year) {
				return m, ByID
			}
		}
	}
	clean := map[string]bool{}
	for _, t := range titles {
		clean[strings.ToLower(parser.CleanMovieTitle(t))] = true
	}
	pick := func(pred func(*Movie) bool) (*Movie, bool, bool) {
		var found []*Movie
		for _, m := range l.Movies {
			if yearOK(m, year) && pred(m) {
				found = append(found, m)
			}
		}
		return func() *Movie {
			if len(found) == 1 {
				return found[0]
			}
			return nil
		}(), len(found) > 0, len(found) == 1
	}
	if m, any, _ := pick(func(m *Movie) bool { return clean[m.Clean] || (m.CleanOriginal != "" && clean[m.CleanOriginal]) }); any {
		if m == nil {
			return nil, ""
		}
		return m, ByTitle
	}
	if m, any, _ := pick(func(m *Movie) bool {
		for c := range clean {
			if m.AltClean[c] {
				return true
			}
		}
		return false
	}); any {
		if m == nil {
			return nil, ""
		}
		return m, ByAlias
	}
	return nil, ""
}
