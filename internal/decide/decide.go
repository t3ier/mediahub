// Package decide calcule la décision de mediahub pour une release : rattachement à la bibliothèque,
// qualité, langues, formats personnalisés, score, puis les spécifications (qualité voulue, score minimum,
// taille, comparaison avec le fichier existant, seeders). Mode observation : rien n'est téléchargé.
package decide

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"mediahub/internal/decision"
	"mediahub/internal/feed"
	"mediahub/internal/match"
	"mediahub/internal/parser"
)

// FileRef est un fichier existant (qualité et formats déjà évalués).
type FileRef struct {
	QualityID int
	Version   int
	Real      int
	Formats   []int
	Bonus     int // score bonus de l'indexeur d'où vient le fichier
}

// EpisodeRef décrit un épisode concerné par une release.
type EpisodeRef struct {
	Title   string
	Runtime int
	File    *FileRef
	AirDate string // renseigné par Seasons seulement
}

// App regroupe la configuration d'une application (Sonarr ou Radarr).
type App struct {
	Profiles map[int]*decision.Profile
	Engine   *decision.Engine
	QualityN map[string]int // nom de qualité → identifiant (issu des définitions de qualité)
	QualityI map[int]string // identifiant → nom
	Formats  map[int]string // identifiant de format → nom
}

// Env est tout ce dont la décision a besoin.
type Env struct {
	Lib      *match.Library
	Sonarr   *App
	Radarr   *App
	Episodes func(seriesID, season int, numbers []int) []EpisodeRef
	// Seasons : épisodes connus de la série, par saison (saisons > 0 dont au moins un épisode est diffusé). Sert aux packs
	// de plusieurs saisons ; nil : ces packs ne sont pas reconnus.
	Seasons func(seriesID int) map[int][]EpisodeRef
	// Absolute traduit des numéros absolus (animes) en (saison, numéros) ; ok=false si inconnu ou à cheval sur plusieurs saisons.
	Absolute func(seriesID int, abs []int) (season int, numbers []int, ok bool)
	// Alias lit un numéro d'avant la migration TMDB (peut être nil).
	Alias func(seriesID, season int, numbers []int) (int, []int, bool)
	// Ambiguous : ce numéro désignait un autre épisode avant la migration TMDB (peut être nil). Sans effet sur une
	// release en numérotation absolue.
	Ambiguous func(seriesID, season int, numbers []int) bool
	MovieFile func(movieID int) *FileRef
	Settings  decision.Settings
	// ProveFrench : « MULTi » ne compte que si le français est prouvé (écart voulu avec Sonarr/Radarr, voir french.go).
	ProveFrench bool
	// Réglages par indexeur (clés : nom de l'indexeur)
	MinSeeders map[string]int
	MultiLang  map[string][]int
	Bonus      map[string]int // points ajoutés au score au moment de choisir entre deux releases
}

// Result est la décision calculée.
type Result struct {
	Detail     []string // apport de chaque format au score, « Nom - +900 » (affiché au survol du score)
	Kind       string   // "series", "movie" ou "" (inconnu)
	MediaID    int      // identifiant source
	Season     int
	Seasons    []int // pack de plusieurs saisons : les saisons couvertes (Season vaut alors 0, Episodes est vide)
	Episodes   []int
	Quality    string
	QualityID  int // identifiant de qualité (définitions de l'application)
	ProfileID  int // profil de qualité du média
	Score      int // score du profil, sans le bonus de l'indexeur : le seul enregistré
	Bonus      int // score bonus de l'indexeur : compte comme un format personnalisé dans toutes les comparaisons
	Formats    []int
	Languages  []int
	Rejections []decision.Rejection
}

// Approved : aucune spécification n'a rejeté la release.
func (r *Result) Approved() bool { return len(r.Rejections) == 0 }

func (r *Result) add(rej *decision.Rejection) {
	if rej != nil {
		r.Rejections = append(r.Rejections, *rej)
	}
}

var (
	sonarrSources   = map[string]int{"unknown": 0, "television": 1, "televisionraw": 2, "web": 3, "webrip": 4, "dvd": 5, "bluray": 6, "blurayraw": 7}
	radarrSources   = map[string]int{"unknown": 0, "cam": 1, "telesync": 2, "telecine": 3, "workprint": 4, "dvd": 5, "tv": 6, "webdl": 7, "webrip": 8, "bluray": 9}
	radarrModifiers = map[string]int{"none": 0, "regional": 1, "screener": 2, "rawhd": 3, "brdisk": 4, "remux": 5}

	sonarrLang = decision.LanguageFuncs{Parse: parser.ParseLanguages, Normalize: parser.NormalizeEpisodeTitle, HasMultiple: parser.HasMultipleLanguages}
	radarrLang = decision.LanguageFuncs{Parse: parser.ParseRadarrLanguages, Normalize: parser.NormalizeMovieTitle, HasMultiple: parser.HasMultipleLanguages}
)

func formatNames(a *App, ids []int) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, a.Formats[id])
	}
	return out
}

func (e *Env) seeders(it feed.Item) *decision.Rejection {
	min := e.MinSeeders[it.Indexer]
	if min > 0 && it.Seeders != nil && *it.Seeders < min {
		return &decision.Rejection{Code: "MinimumSeeders",
			Message: "Not enough seeders: " + strconv.Itoa(*it.Seeders) + ". Minimum seeders: " + strconv.Itoa(min)}
	}
	return nil
}

func diskFiles(p *decision.Profile, refs []*FileRef) []decision.DiskFile {
	var out []decision.DiskFile
	for _, f := range refs {
		if f != nil {
			out = append(out, decision.DiskFile{
				Quality: decision.QualityModel{ID: f.QualityID, Revision: decision.Revision{Version: f.Version, Real: f.Real}},
				Score:   p.Score(f.Formats) + f.Bonus})
		}
	}
	return out
}

// Decide évalue une release : d'abord comme épisode, puis, faute de série correspondante, comme film.
func (e *Env) Decide(it feed.Item) *Result {
	if res := e.DecideSeries(it); res != nil {
		return res
	}
	if res := e.DecideMovie(it); res != nil {
		return res
	}
	return &Result{Rejections: []decision.Rejection{{Code: "UnknownMedia", Message: "Unknown Series or Movie"}}}
}

func (e *Env) DecideSeries(it feed.Item) *Result {
	// Pack de plusieurs saisons : le titre est relu comme un pack de saison (norm), les saisons couvertes sont gardées à part.
	var multi []int
	var bySeason map[int][]EpisodeRef
	parsed := it.Title
	mSeasons, mAll, norm, isMulti := multiSeason(it.Title)
	if isMulti && e.Seasons != nil {
		parsed = norm
	} else {
		isMulti = false
	}
	info := parser.ParseEpisode(parsed)
	if info == nil {
		return nil
	}
	series, _ := e.Lib.MatchSeries(info.SeriesTitle, "", 0)
	if series == nil {
		return nil
	}
	a := e.Sonarr
	if isMulti {
		bySeason = e.Seasons(series.ID)
		if mAll {
			for n := range bySeason {
				mSeasons = append(mSeasons, n)
			}
			sort.Ints(mSeasons)
		}
		switch {
		case len(mSeasons) == 1: // « Intégrale » d'une série d'une seule saison : un pack de saison ordinaire
			info.SeasonNumber, isMulti = mSeasons[0], false
		case len(mSeasons) == 0:
			res := &Result{Kind: "series", MediaID: series.ID}
			res.Rejections = append(res.Rejections, decision.Rejection{Code: "UnknownEpisode", Message: "Multi-season pack for a series without any aired season in mediahub's library"})
			return res
		default:
			multi = mSeasons
			info.SeasonNumber, info.EpisodeNumbers, info.AbsoluteEpisodeNumbers = 0, nil, nil
		}
	}
	// Saison désignée par le nom lui-même : un arc nommé, ou un titre alternatif propre à une saison (« Titre S2 - 05 »
	// est le cinquième épisode de la saison 2, pas le numéro absolu 5). Une release qui annonce elle-même une saison
	// au-delà de la première garde la sienne.
	arc := match.ArcSeason(series.Arcs, it.Title)
	if arc == 0 && info.SeasonNumber <= 1 && !isMulti {
		arc = series.SceneSeason(info.SeriesTitle)
	}
	if arc > 0 && e.Seasons != nil {
		var air []string
		for _, ep := range e.Seasons(series.ID)[arc] {
			air = append(air, ep.AirDate)
		}
		nums, ok := e.arcNumbers(series.ID, arc, info.SeasonNumber, info.EpisodeNumbers, info.AbsoluteEpisodeNumbers, air)
		full := info.SeasonNumber == arc && len(info.EpisodeNumbers) == 0 && len(info.AbsoluteEpisodeNumbers) == 0
		switch {
		case isMulti || (!ok && !full):
			res := &Result{Kind: "series", MediaID: series.ID}
			res.Rejections = append(res.Rejections, decision.Rejection{Code: "UnknownEpisode", Message: "Story arc release whose numbering cannot be mapped to the library"})
			return res
		case ok:
			info.SeasonNumber, info.EpisodeNumbers, info.AbsoluteEpisodeNumbers = arc, nums, nil
		}
	}
	absolu := len(info.AbsoluteEpisodeNumbers) > 0 // lu avant conversion : sans ambiguïté
	if len(info.EpisodeNumbers) == 0 && len(info.AbsoluteEpisodeNumbers) > 0 && e.Absolute != nil {
		if season, nums, ok := e.Absolute(series.ID, info.AbsoluteEpisodeNumbers); ok {
			info.SeasonNumber, info.EpisodeNumbers = season, nums
		} else {
			res := &Result{Kind: "series", MediaID: series.ID}
			res.Rejections = append(res.Rejections, decision.Rejection{Code: "UnknownEpisode", Message: "Episode is not in mediahub's library (absolute number unknown)"})
			return res
		}
	}
	// un pack (saison entière ou plusieurs) contient tout quel que soit l'ordre des numéros : seules les releases qui
	// nomment des épisodes précis sont à vérifier
	ambigu := len(multi) == 0 && len(info.EpisodeNumbers) > 0 && e.Ambiguous != nil && !absolu && e.Ambiguous(series.ID, info.SeasonNumber, info.EpisodeNumbers)
	if e.Alias != nil {
		if season, nums, ok := e.Alias(series.ID, info.SeasonNumber, info.EpisodeNumbers); ok {
			info.SeasonNumber, info.EpisodeNumbers = season, nums
		}
	}
	// Anime, mêmes règles qu'à l'import. « Titre.175 », lu saison 1 épisode 75, est le numéro absolu 175 quand il existe.
	// « S01E1173 » est un numéro absolu écrit sous la saison 1, quand elle n'a aucun de ces numéros et qu'ils existent
	// tous en absolu.
	if series.Anime && len(multi) == 0 && len(info.EpisodeNumbers) > 0 && e.Absolute != nil {
		if n := parser.CompactAbsolute(it.Title, info); n > 0 {
			if season, nums, ok := e.Absolute(series.ID, []int{n}); ok {
				info.SeasonNumber, info.EpisodeNumbers = season, nums
			}
		} else if info.SeasonNumber == 1 && parser.ExplicitSeason(it.Title) && len(e.Episodes(series.ID, 1, info.EpisodeNumbers)) == 0 {
			if season, nums, ok := e.Absolute(series.ID, info.EpisodeNumbers); ok {
				info.SeasonNumber, info.EpisodeNumbers = season, nums
			}
		}
	}
	res := &Result{Kind: "series", MediaID: series.ID, Season: info.SeasonNumber, Seasons: multi, Episodes: info.EpisodeNumbers}
	if ambigu {
		res.Rejections = append(res.Rejections, decision.Rejection{Code: "UnknownEpisode", Message: "Numéro ambigu depuis le passage à TMDB : à vérifier avant de télécharger"})
		return res
	}
	q := parser.ParseQuality(it.Title)
	res.Quality = q.Name
	qid := a.QualityN[q.Name]
	res.QualityID, res.ProfileID = qid, series.ProfileID
	eps := e.Episodes(series.ID, info.SeasonNumber, info.EpisodeNumbers)
	// une release qui contient un épisode inconnu ne pourrait pas être importée : le motif dit lequel
	if n := len(info.EpisodeNumbers); n > 0 && len(eps) < n {
		var absent []string
		for _, nb := range info.EpisodeNumbers {
			if len(e.Episodes(series.ID, info.SeasonNumber, []int{nb})) == 0 {
				absent = append(absent, fmt.Sprintf("S%02dE%02d", info.SeasonNumber, nb))
			}
		}
		res.Rejections = append(res.Rejections, decision.Rejection{Code: "UnknownEpisode", Message: "Episode is not in mediahub's library: " + strings.Join(absent, ", ")})
		return res
	}

	var titles []string
	var runtimes []int
	var refs []*FileRef
	for _, ep := range eps {
		titles = append(titles, ep.Title)
		runtimes = append(runtimes, ep.Runtime)
		refs = append(refs, ep.File)
	}
	if len(multi) > 0 { // taille jugée sur tous les épisodes des saisons couvertes
		for _, n := range multi {
			eps, known := bySeason[n]
			if !known {
				res.Rejections = append(res.Rejections, decision.Rejection{Code: "UnknownEpisode", Message: "Multi-season pack covers season " + strconv.Itoa(n) + ", which is not in mediahub's library (or not aired yet)"})
				return res
			}
			for _, ep := range eps {
				titles = append(titles, ep.Title)
				runtimes = append(runtimes, ep.Runtime)
			}
		}
	}
	// Pack d'une saison (aucun numéro d'épisode dans le titre) : la taille se juge sur tous les épisodes de la saison,
	// et non sur un seul.
	if len(multi) == 0 && len(info.EpisodeNumbers) == 0 && info.SeasonNumber > 0 && !info.Special {
		if bySeason == nil && e.Seasons != nil {
			bySeason = e.Seasons(series.ID)
		}
		for _, ep := range bySeason[info.SeasonNumber] {
			runtimes = append(runtimes, ep.Runtime)
		}
	}
	if len(runtimes) == 0 {
		runtimes = []int{0}
	}
	res.Languages = decision.AggregateLanguages(decision.LanguageInput{Parsed: parser.ParseLanguages(info.ReleaseTokens), MediaKnown: true,
		ReleaseTitle: it.Title, ReleaseTokens: info.ReleaseTokens, MediaTitles: titles,
		IndexerMultiLanguages: e.MultiLang[it.Indexer], OriginalLanguage: series.OrigLang}, sonarrLang)
	res.Formats = a.Engine.Matching(decision.Release{Title: it.Title, Group: parser.ParseReleaseGroup(it.Title),
		Source: sonarrSources[strings.ToLower(q.Source)], Resolution: q.Resolution,
		Languages: res.Languages, OriginalLanguage: series.OrigLang})

	prof := a.Profiles[series.ProfileID]
	if prof == nil {
		res.Rejections = append(res.Rejections, decision.Rejection{Code: "NoProfile", Message: "Quality profile not found"})
		return res
	}
	if e.ProveFrench {
		res.Formats = a.proveFrench(it.Title, e.frenchIndexer(it.Indexer), res.Formats, prof)
	}
	res.Score, res.Bonus = prof.Score(res.Formats), e.Bonus[it.Indexer]
	res.Detail = scoreDetail(prof, formatNames(a, res.Formats), res.Formats)
	res.add(prof.CheckQualityAllowed(qid, q.Name))
	res.add(prof.CheckMinimumScore(res.Score+res.Bonus, formatNames(a, res.Formats), "Series"))
	res.add(decision.SonarrSize(it.Size, info.Special, series.Runtime, runtimes))
	next := decision.QualityModel{ID: qid, Revision: decision.Revision{Version: 1}}
	res.add(prof.CheckDiskUpgrade(e.Settings, diskFiles(prof, refs), next, res.Score+res.Bonus, func(id int) string { return a.QualityI[id] }))
	res.add(e.seeders(it))
	return res
}

func (e *Env) DecideMovie(it feed.Item) *Result {
	info := parser.ParseMovie(it.Title)
	if info == nil {
		return nil
	}
	movie, _ := e.Lib.MatchMovie(info.MovieTitles, info.Year, info.ImdbId, info.TmdbId)
	if movie == nil {
		return nil
	}
	a := e.Radarr
	res := &Result{Kind: "movie", MediaID: movie.ID}
	rp := parser.ParseRadarr(it.Title)
	res.Quality = rp.Quality.Name
	qid := a.QualityN[rp.Quality.Name]
	res.QualityID, res.ProfileID = qid, movie.ProfileID
	tokens := info.SimpleReleaseTitle
	if tokens == "" {
		tokens = it.Title
	}
	res.Languages = decision.AggregateLanguages(decision.LanguageInput{Parsed: rp.Languages, MediaKnown: true,
		ReleaseTitle: it.Title, ReleaseTokens: tokens, MediaTitles: []string{movie.Title},
		IndexerMultiLanguages: e.MultiLang[it.Indexer], OriginalLanguage: movie.OrigLang}, radarrLang)
	res.Formats = a.Engine.Matching(decision.Release{Title: it.Title, Group: rp.Group,
		Source: radarrSources[strings.ToLower(rp.Quality.Source)], Resolution: rp.Quality.Resolution,
		Modifier: radarrModifiers[strings.ToLower(rp.Quality.Modifier)], Languages: res.Languages, OriginalLanguage: movie.OrigLang})
	prof := a.Profiles[movie.ProfileID]
	if prof == nil {
		res.Rejections = append(res.Rejections, decision.Rejection{Code: "NoProfile", Message: "Quality profile not found"})
		return res
	}
	if e.ProveFrench {
		res.Formats = a.proveFrench(it.Title, e.frenchIndexer(it.Indexer), res.Formats, prof)
	}
	res.Score, res.Bonus = prof.Score(res.Formats), e.Bonus[it.Indexer]
	res.Detail = scoreDetail(prof, formatNames(a, res.Formats), res.Formats)
	res.add(prof.CheckQualityAllowed(qid, rp.Quality.Name))
	res.add(prof.CheckMinimumScore(res.Score+res.Bonus, formatNames(a, res.Formats), "Movie's"))
	res.add(decision.RadarrSize(it.Size, movie.Runtime, movie.Title))
	next := decision.QualityModel{ID: qid, Revision: decision.Revision{Version: 1}}
	refs := []*FileRef{e.MovieFile(movie.ID)}
	res.add(prof.CheckDiskUpgrade(e.Settings, diskFiles(prof, refs), next, res.Score+res.Bonus, func(id int) string { return a.QualityI[id] }))
	res.add(e.seeders(it))
	return res
}

// arcNumbers lit la numérotation d'une release d'arc ; à défaut, un vrai numéro absolu au-delà de la longueur
// de l'arc est accepté s'il tombe bien dans sa saison.
func (e *Env) arcNumbers(seriesID, arc, season int, eps, abs []int, air []string) ([]int, bool) {
	nums, ok := match.ArcNumbers(arc, season, eps, abs, air)
	if ok || len(eps) > 0 || len(abs) == 0 || e.Absolute == nil {
		return nums, ok
	}
	if s, n, found := e.Absolute(seriesID, abs); found && s == arc {
		return n, true
	}
	return nil, false
}

// scoreDetail : ce que chaque format reconnu ajoute ou retire ; ceux qui ne comptent pas ne sont pas listés.
func scoreDetail(p *decision.Profile, names []string, ids []int) []string {
	type part struct {
		name  string
		score int
	}
	var parts []part
	for i, id := range ids {
		if v := p.Score([]int{id}); v != 0 && i < len(names) {
			parts = append(parts, part{names[i], v})
		}
	}
	sort.SliceStable(parts, func(i, j int) bool { return parts[i].score > parts[j].score })
	out := make([]string, len(parts))
	for i, x := range parts {
		out[i] = fmt.Sprintf("%s %+d", x.name, x.score)
	}
	return out
}
