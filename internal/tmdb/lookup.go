package tmdb

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
)

// Hit : un résultat de recherche.
type Hit struct {
	Backdrop string // grande image (Recent seulement)
	ID       int
	Title    string
	Original string
	Year     int
	Overview string
	Poster   string // URL complète ou ""
	Kind     string
	Lang     string
}

const imgBase = "https://image.tmdb.org/t/p/w342"

type hitRaw struct {
	ID           int    `json:"id"`
	Title        string `json:"title"`
	Name         string `json:"name"`
	OrigTitle    string `json:"original_title"`
	OrigName     string `json:"original_name"`
	ReleaseDate  string `json:"release_date"`
	FirstAirDate string `json:"first_air_date"`
	Overview     string `json:"overview"`
	PosterPath   string `json:"poster_path"`
	BackdropPath string `json:"backdrop_path"`
	OriginalLang string `json:"original_language"`
}

func year(d string) int {
	var y int
	if len(d) >= 4 {
		fmt.Sscanf(d[:4], "%d", &y)
	}
	return y
}

// Recent : films populaires sortis en numérique ou en disque en France entre from et to (donc trouvables), titres en
// français, avec leur grande image.
func (c *Client) Recent(ctx context.Context, from, to string) ([]Hit, error) {
	var hits []Hit
	for _, page := range []string{"1", "2"} {
		var out struct {
			Results []hitRaw `json:"results"`
		}
		if err := c.getQ(ctx, "/discover/movie", "fr-FR", url.Values{"region": {"FR"}, "with_release_type": {"4|5"}, "release_date.gte": {from},
			"release_date.lte": {to}, "sort_by": {"popularity.desc"}, "vote_count.gte": {"100"}, "include_adult": {"false"}, "page": {page}}, &out); err != nil {
			return hits, err
		}
		for _, r := range out.Results {
			if r.BackdropPath != "" {
				hits = append(hits, Hit{ID: r.ID, Kind: "movie", Title: r.Title, Year: year(r.ReleaseDate), Backdrop: "https://image.tmdb.org/t/p/original" + r.BackdropPath})
			}
		}
	}
	return hits, nil
}

// Popular : titres les plus populaires d'un genre (kind « movie » ou « series »), avec leur affiche.
func (c *Client) Popular(ctx context.Context, kind string, genre int) ([]Hit, error) {
	path, votes := "/discover/movie", "500"
	if kind == "series" {
		path, votes = "/discover/tv", "300"
	}
	var out struct {
		Results []hitRaw `json:"results"`
	}
	if err := c.getQ(ctx, path, "fr-FR", url.Values{"with_genres": {fmt.Sprint(genre)}, "sort_by": {"popularity.desc"}, "vote_count.gte": {votes}, "include_adult": {"false"}}, &out); err != nil {
		return nil, err
	}
	var hits []Hit
	for _, r := range out.Results {
		h := Hit{ID: r.ID, Kind: kind, Title: r.Title}
		if kind == "series" {
			h.Title = r.Name
		}
		if r.PosterPath != "" && h.Title != "" {
			h.Poster = imgBase + r.PosterPath
			hits = append(hits, h)
		}
	}
	return hits, nil
}

// Search cherche un film (kind "movie") ou une série (kind "series"), titres en français.
func (c *Client) Search(ctx context.Context, kind, query string) ([]Hit, error) {
	path := "/search/movie"
	if kind == "series" {
		path = "/search/tv"
	}
	var out struct {
		Results []hitRaw `json:"results"`
	}
	if err := c.getQ(ctx, path, "fr-FR", url.Values{"query": {query}, "include_adult": {"false"}}, &out); err != nil {
		return nil, err
	}
	var hits []Hit
	for i, r := range out.Results {
		if i >= 20 {
			break
		}
		h := Hit{ID: r.ID, Overview: r.Overview, Kind: kind, Lang: r.OriginalLang}
		if kind == "series" {
			h.Title, h.Original, h.Year = r.Name, r.OrigName, year(r.FirstAirDate)
		} else {
			h.Title, h.Original, h.Year = r.Title, r.OrigTitle, year(r.ReleaseDate)
		}
		if r.PosterPath != "" {
			h.Poster = imgBase + r.PosterPath
		}
		hits = append(hits, h)
	}
	return hits, nil
}

// Details : ce qu'il faut pour créer un média.
type Details struct {
	ID         int
	Kind       string
	Title      string // français
	TitleEN    string // anglais (dossier, correspondance des releases)
	Original   string
	Year       int
	Overview   string
	Poster     string
	Backdrop   string // grande image de fond (URL complète ou "")
	Runtime    int
	Status     string // « released », « continuing », « ended »…
	ImdbID     string
	TvdbID     int
	OrigLang   string
	Genres     []string
	Alternates []string
	Release    string // date de sortie / première diffusion
	// films : sorties en salles, numérique et sur disque (AAAA-MM-JJ, vide si inconnue)
	InCinemas, Digital, Physical string
}

type detailRaw struct {
	hitRaw
	Runtime   int    `json:"runtime"`
	EpisodeRT []int  `json:"episode_run_time"`
	Status    string `json:"status"`
	ImdbID    string `json:"imdb_id"`
	Releases  struct {
		Results []releaseCountry `json:"results"`
	} `json:"release_dates"`
	Genres      []struct{ Name string } `json:"genres"`
	ExternalIDs struct {
		ImdbID string `json:"imdb_id"`
		TvdbID int    `json:"tvdb_id"`
	} `json:"external_ids"`
	AltTitles struct {
		Titles  []struct{ Title string } `json:"titles"`
		Results []struct{ Title string } `json:"results"`
	} `json:"alternative_titles"`
}

// Details lit la fiche en français et en anglais, avec identifiants externes et titres alternatifs.
func (c *Client) Details(ctx context.Context, kind string, id int) (*Details, error) {
	path := fmt.Sprintf("/movie/%d", id)
	app := "alternative_titles,release_dates"
	if kind == "series" {
		path = fmt.Sprintf("/tv/%d", id)
		app = "alternative_titles,external_ids"
	}
	var fr, en detailRaw
	if err := c.getQ(ctx, path, "fr-FR", url.Values{"append_to_response": {app}}, &fr); err != nil {
		return nil, err
	}
	if err := c.getQ(ctx, path, "en-US", nil, &en); err != nil {
		return nil, err
	}
	d := &Details{ID: id, Kind: kind, Overview: fr.Overview, Status: fr.Status, ImdbID: fr.ImdbID}
	if strings.TrimSpace(d.Overview) == "" { // pas de résumé français : on garde l'anglais
		d.Overview = en.Overview
	}
	return fill(d, &fr, &en), nil
}

func fill(d *Details, fr, en *detailRaw) *Details {
	if d.Kind == "series" {
		d.Title, d.TitleEN, d.Original = fr.Name, en.Name, fr.OrigName
		d.Release = fr.FirstAirDate
		d.ImdbID, d.TvdbID = fr.ExternalIDs.ImdbID, fr.ExternalIDs.TvdbID
		if len(fr.EpisodeRT) > 0 {
			d.Runtime = fr.EpisodeRT[0]
		}
		switch fr.Status {
		case "Ended", "Canceled":
			d.Status = "ended"
		default:
			d.Status = "continuing"
		}
	} else {
		d.Title, d.TitleEN, d.Original = fr.Title, en.Title, fr.OrigTitle
		d.Release = fr.ReleaseDate
		d.InCinemas, d.Digital, d.Physical = releaseDate(fr.Releases.Results, 2, 3), releaseDate(fr.Releases.Results, 4), releaseDate(fr.Releases.Results, 5)
		d.Runtime = fr.Runtime
		d.Status = "released"
		if fr.Status != "Released" {
			d.Status = "announced"
		}
	}
	d.Year = year(d.Release)
	d.OrigLang = fr.OriginalLang
	if fr.PosterPath != "" {
		d.Poster = imgBase + fr.PosterPath
	}
	if fr.BackdropPath != "" {
		d.Backdrop = imgBase + fr.BackdropPath
	}
	for _, g := range fr.Genres {
		d.Genres = append(d.Genres, g.Name)
	}
	seen := map[string]bool{strings.ToLower(d.Title): true}
	add := func(t string) {
		if t != "" && !seen[strings.ToLower(t)] {
			seen[strings.ToLower(t)] = true
			d.Alternates = append(d.Alternates, t)
		}
	}
	add(d.TitleEN)
	add(d.Original)
	for _, a := range fr.AltTitles.Titles {
		add(a.Title)
	}
	for _, a := range fr.AltTitles.Results {
		add(a.Title)
	}
	return d
}

type releaseCountry struct {
	Country string `json:"iso_3166_1"`
	Dates   []struct {
		Type int    `json:"type"`
		Date string `json:"release_date"`
	} `json:"release_dates"`
}

// releaseDate : la première sortie d'un des types voulus, en France, à défaut aux États-Unis, à défaut ailleurs.
func releaseDate(countries []releaseCountry, types ...int) string {
	best, rank := "", 3
	for _, c := range countries {
		r := 2
		switch c.Country {
		case "FR":
			r = 0
		case "US":
			r = 1
		}
		for _, d := range c.Dates {
			if len(d.Date) < 10 || !slices.Contains(types, d.Type) {
				continue
			}
			if day := d.Date[:10]; r < rank || r == rank && day < best {
				best, rank = day, r
			}
		}
	}
	return best
}

// Episode : un épisode TMDB.
type Episode struct {
	ID, Season, Number, Runtime int
	Title, AirDate              string
}

// Episodes lit tous les épisodes (saison 0 = spéciaux comprise) en anglais, comme les titres de Sonarr.
func (c *Client) Episodes(ctx context.Context, tvID int) ([]Episode, error) {
	var tv tvDetails
	if err := c.get(ctx, fmt.Sprintf("/tv/%d", tvID), &tv); err != nil {
		return nil, err
	}
	var out []Episode
	for _, s := range tv.Seasons {
		var sd seasonDetails
		if err := c.get(ctx, fmt.Sprintf("/tv/%d/season/%d", tvID, s.SeasonNumber), &sd); err != nil {
			return nil, err
		}
		for _, e := range sd.Episodes {
			out = append(out, Episode{ID: e.ID, Season: s.SeasonNumber, Number: e.Number, Runtime: e.Runtime, Title: e.Name, AirDate: e.AirDate})
		}
	}
	return out, nil
}

// TitleFR lit le titre français d'un film ou d'une série : celui que portent les releases des trackers français.
func (c *Client) TitleFR(ctx context.Context, kind string, id int) (string, error) {
	path := fmt.Sprintf("/movie/%d", id)
	if kind == "series" {
		path = fmt.Sprintf("/tv/%d", id)
	}
	var d struct{ Title, Name string }
	if err := c.getQ(ctx, path, "fr-FR", nil, &d); err != nil {
		return "", err
	}
	return strings.TrimSpace(d.Title + d.Name), nil
}

// OverviewFR lit le résumé en français d'un film ou d'une série. tmdbID nul : la série est retrouvée par son
// identifiant TVDB. Une chaîne vide veut dire « pas de résumé français sur TMDB ».
func (c *Client) OverviewFR(ctx context.Context, kind string, tmdbID, tvdbID int) (string, error) {
	var d struct {
		Overview  string `json:"overview"`
		TVResults []struct {
			Overview string `json:"overview"`
		} `json:"tv_results"`
	}
	switch {
	case tmdbID > 0 && kind == "series":
		if err := c.getQ(ctx, fmt.Sprintf("/tv/%d", tmdbID), "fr-FR", nil, &d); err != nil {
			return "", err
		}
	case tmdbID > 0:
		if err := c.getQ(ctx, fmt.Sprintf("/movie/%d", tmdbID), "fr-FR", nil, &d); err != nil {
			return "", err
		}
	case tvdbID > 0 && kind == "series":
		if err := c.getQ(ctx, fmt.Sprintf("/find/%d", tvdbID), "fr-FR", url.Values{"external_source": {"tvdb_id"}}, &d); err != nil {
			return "", err
		}
		if len(d.TVResults) > 0 {
			d.Overview = d.TVResults[0].Overview
		}
	}
	return strings.TrimSpace(d.Overview), nil
}
