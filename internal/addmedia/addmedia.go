// Package addmedia : ajout d'un film ou d'une série depuis TMDB (équivalent de « Ajouter » dans Radarr/Sonarr).
// Le média appartient à mediahub dès sa création. L'identifiant source est -(identifiant TMDB) : il ne peut pas
// entrer en collision avec ceux de Sonarr/Radarr (positifs).
package addmedia

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"sort"
	"strings"
	"time"

	"mediahub/internal/parser"
	"mediahub/internal/renumber"
	"mediahub/internal/tmdb"
)

// Lookup : la partie de TMDB utilisée (remplaçable dans les tests).
type Lookup interface {
	Details(ctx context.Context, kind string, id int) (*tmdb.Details, error)
	Episodes(ctx context.Context, tvID int) ([]tmdb.Episode, error)
}

type Options struct {
	ProfileID  int    // identifiant source du profil de qualité (Radarr pour un film, Sonarr pour une série)
	RootFolder string // dossier racine (doit figurer dans la configuration importée)
	Monitored  bool
	// Séries : « all » (tous), « future » (épisodes à venir seulement), « none ».
	Monitor    string
	SeriesType string // standard | anime | daily
	// Films : annoncé, inCinemas, released.
	MinAvailability string
	Now             time.Time
}

var ErrExists = errors.New("déjà dans la bibliothèque")

var langIDs = map[string]struct {
	ID   int
	Name string
}{"en": {1, "English"}, "fr": {2, "French"}, "es": {3, "Spanish"}, "de": {4, "German"}, "it": {5, "Italian"}, "da": {6, "Danish"},
	"nl": {7, "Dutch"}, "ja": {8, "Japanese"}, "is": {9, "Icelandic"}, "zh": {10, "Chinese"}, "ru": {11, "Russian"}, "pl": {12, "Polish"},
	"vi": {13, "Vietnamese"}, "sv": {14, "Swedish"}, "no": {15, "Norwegian"}, "nb": {15, "Norwegian"}, "fi": {16, "Finnish"}, "tr": {17, "Turkish"},
	"pt": {18, "Portuguese"}, "el": {20, "Greek"}, "ko": {21, "Korean"}, "hu": {22, "Hungarian"}, "he": {23, "Hebrew"}, "cs": {25, "Czech"}, "hi": {26, "Hindi"}}

// FolderName : « Titre (Année) {tmdb-ID} », sans caractères interdits (deux-points « intelligents » comme Sonarr/Radarr).
func FolderName(title string, year, tmdbID int) string {
	t := strings.ReplaceAll(title, ": ", " ")
	t = strings.ReplaceAll(t, ":", "")
	t = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`\/*?"<>|`, r) {
			return -1
		}
		return r
	}, t)
	t = strings.TrimRight(strings.TrimSpace(t), ". ")
	if year > 0 {
		return fmt.Sprintf("%s (%d) {tmdb-%d}", t, year, tmdbID)
	}
	return fmt.Sprintf("%s {tmdb-%d}", t, tmdbID)
}

func rawJSON(d *tmdb.Details, srcID int, o Options, folder string) (string, error) {
	lang := langIDs[d.OrigLang]
	alts := []map[string]any{}
	for _, a := range d.Alternates {
		alts = append(alts, map[string]any{"title": a})
	}
	clean := parser.CleanMovieTitle(d.Title)
	if d.Kind == "series" {
		clean = parser.CleanSeriesTitle(d.TitleEN)
	}
	m := map[string]any{
		"id": srcID, "title": d.Title, "cleanTitle": clean, "sortTitle": strings.ToLower(d.Title), "originalTitle": d.Original, "titleFR": d.Title, "year": d.Year,
		"tmdbId": d.ID, "imdbId": d.ImdbID, "runtime": d.Runtime, "overview": d.Overview, "genres": d.Genres, "status": d.Status,
		"alternateTitles": alts, "qualityProfileId": o.ProfileID, "monitored": o.Monitored, "path": folder, "folderName": folder,
		"rootFolderPath": o.RootFolder, "originalLanguage": map[string]any{"id": lang.ID, "name": lang.Name},
		"added": o.Now.UTC().Format(time.RFC3339), "tags": []int{}, "images": []any{},
	}
	images := []any{}
	if d.Poster != "" {
		images = append(images, map[string]any{"coverType": "poster", "remoteUrl": d.Poster})
	}
	if d.Backdrop != "" {
		images = append(images, map[string]any{"coverType": "fanart", "remoteUrl": d.Backdrop})
	}
	m["images"] = images
	if d.Kind == "series" {
		m["title"] = d.TitleEN
		m["sortTitle"] = strings.ToLower(d.TitleEN)
		m["tvdbId"] = d.TvdbID
		m["seriesType"] = o.SeriesType
		m["seasonFolder"] = true
	} else {
		m["minimumAvailability"] = o.MinAvailability
		for k, date := range map[string]string{"inCinemas": d.InCinemas, "digitalRelease": d.Digital, "physicalRelease": d.Physical} {
			if date != "" {
				m[k] = date + "T00:00:00Z"
			}
		}
	}
	b, err := json.Marshal(m)
	return string(b), err
}

// Add crée le média (et ses épisodes pour une série). Renvoie l'identifiant interne.
func Add(ctx context.Context, db *sql.DB, lk Lookup, kind string, tmdbID int, o Options) (int64, error) {
	if kind != "movie" && kind != "series" {
		return 0, errors.New("type inconnu")
	}
	if o.Now.IsZero() {
		o.Now = time.Now()
	}
	var exists int
	_ = db.QueryRow(`SELECT COUNT(*) FROM media WHERE kind=? AND tmdb_id=?`, kind, tmdbID).Scan(&exists)
	if exists > 0 {
		return 0, ErrExists
	}
	var prof int
	app := "radarr"
	if kind == "series" {
		app = "sonarr"
	}
	if err := db.QueryRow(`SELECT COUNT(*) FROM quality_profile WHERE app=? AND src_id=?`, app, o.ProfileID).Scan(&prof); err != nil || prof == 0 {
		return 0, errors.New("profil de qualité inconnu")
	}
	if !rootAllowed(db, o.RootFolder) {
		return 0, errors.New("dossier racine inconnu")
	}
	d, err := lk.Details(ctx, kind, tmdbID)
	if err != nil {
		return 0, fmt.Errorf("lecture TMDB: %w", err)
	}
	if kind == "series" {
		if o.SeriesType == "" {
			o.SeriesType = "standard"
		}
		if o.Monitor == "" {
			o.Monitor = "all"
		}
	} else if o.MinAvailability == "" {
		o.MinAvailability = "released"
	}
	srcID := -tmdbID
	folderTitle := d.TitleEN
	if folderTitle == "" {
		folderTitle = d.Title
	}
	folder := path.Join(strings.TrimRight(o.RootFolder, "/"), FolderName(folderTitle, d.Year, tmdbID))
	raw, err := rawJSON(d, srcID, o, folder)
	if err != nil {
		return 0, err
	}
	title, sortTitle := d.Title, strings.ToLower(d.Title)
	if kind == "series" {
		title, sortTitle = d.TitleEN, strings.ToLower(d.TitleEN)
	}
	var eps []tmdb.Episode
	if kind == "series" {
		if eps, err = lk.Episodes(ctx, tmdbID); err != nil {
			return 0, fmt.Errorf("épisodes TMDB: %w", err)
		}
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var tvdb any
	if d.TvdbID > 0 {
		tvdb = d.TvdbID
	}
	seriesType := ""
	if kind == "series" {
		seriesType = o.SeriesType
	}
	mon := 0
	if o.Monitored {
		mon = 1
	}
	res, err := tx.Exec(`INSERT INTO media(kind,src_id,title,sort_title,year,tmdb_id,tvdb_id,imdb_id,path,root_folder,monitored,status,series_type,quality_profile_id,size_on_disk,added_at,overview,raw)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,0,?,?,?)`, kind, srcID, title, sortTitle, d.Year, tmdbID, tvdb, d.ImdbID, folder, o.RootFolder, mon, d.Status,
		seriesType, o.ProfileID, o.Now.UTC().Format(time.RFC3339), d.Overview, raw)
	if err != nil {
		return 0, err
	}
	id, _ := res.LastInsertId()
	today := o.Now.Format("2006-01-02")
	for _, e := range eps {
		m := 0
		if o.Monitored && e.Season > 0 {
			switch o.Monitor {
			case "all":
				m = 1
			case "future":
				if e.AirDate == "" || e.AirDate > today {
					m = 1
				}
			}
		}
		if _, err := tx.Exec(`INSERT INTO episode(media_id,src_id,season,number,title,air_date,monitored,runtime) VALUES(?,?,?,?,?,?,?,?)`,
			id, -e.ID, e.Season, e.Number, e.Title, e.AirDate, m, e.Runtime); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	if src, ok := lk.(renumber.Source); ok && kind == "series" {
		_, _ = renumber.Align(ctx, db, src, id) // numérotation du dossier ; un échec est repris par l'actualisation quotidienne
	}
	return id, nil
}

// Roots : les dossiers racines, communs à tous les types de média. Ils restent enregistrés dans les deux listes
// héritées (séries et films), lues ensemble.
func Roots(db *sql.DB) []string {
	var out []string
	seen := map[string]bool{}
	for _, app := range []string{"sonarr", "radarr"} {
		var raw string
		if db.QueryRow(`SELECT json FROM arr_config WHERE app=? AND name='rootfolder'`, app).Scan(&raw) != nil {
			continue
		}
		var rs []struct {
			Path string `json:"path"`
		}
		_ = json.Unmarshal([]byte(raw), &rs)
		for _, r := range rs {
			p := strings.TrimRight(r.Path, "/")
			if p != "" && !seen[p] {
				seen[p], out = true, append(out, p)
			}
		}
	}
	return out
}

// RootsFor : les mêmes dossiers, celui qui range le plus de médias de ce type en tête (proposé par défaut à l'ajout).
func RootsFor(db *sql.DB, kind string) []string {
	out, n := Roots(db), map[string]int{}
	for _, p := range out {
		var c int
		_ = db.QueryRow(`SELECT COUNT(*) FROM media WHERE kind=? AND path LIKE ? || '/%'`, kind, p).Scan(&c)
		n[p] = c
	}
	sort.SliceStable(out, func(i, j int) bool { return n[out[i]] > n[out[j]] })
	return out
}

func rootAllowed(db *sql.DB, root string) bool {
	return slices.Contains(Roots(db), strings.TrimRight(root, "/"))
}

// Profile : un profil de qualité proposé à l'ajout.
type Profile struct {
	ID   int
	Name string
}

func Profiles(db *sql.DB, kind string) []Profile {
	app := "radarr"
	if kind == "series" {
		app = "sonarr"
	}
	rows, err := db.Query(`SELECT src_id, name FROM quality_profile WHERE app=? ORDER BY name`, app)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []Profile
	for rows.Next() {
		var p Profile
		if rows.Scan(&p.ID, &p.Name) == nil {
			out = append(out, p)
		}
	}
	return out
}
