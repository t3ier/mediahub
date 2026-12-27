package rename

import (
	"database/sql"
	"encoding/json"
	"path"
	"path/filepath"
	"strings"

	"mediahub/internal/naming"
	"mediahub/internal/parser"
)

// MovieConfig : nommage des films (config_naming de Radarr). Rename : renommer à l'import.
type MovieConfig struct {
	Naming naming.Config
	Format string
	Rename bool
}

// ParseMovieConfig lit le JSON de nommage de Radarr. Un JSON vide donne les valeurs d'origine de Radarr.
func ParseMovieConfig(raw string) MovieConfig {
	var c struct {
		Rename  bool   `json:"renameMovies"`
		Replace *bool  `json:"replaceIllegalCharacters"`
		Colon   string `json:"colonReplacementFormat"`
		Format  string `json:"standardMovieFormat"`
	}
	_ = json.Unmarshal([]byte(raw), &c)
	out := MovieConfig{Format: c.Format, Rename: c.Rename, Naming: naming.Config{ColonReplacementFormat: naming.ColonFormat(c.Colon), ReplaceIllegalCharacters: true}}
	if c.Replace != nil {
		out.Naming.ReplaceIllegalCharacters = *c.Replace
	}
	if strings.TrimSpace(out.Format) == "" {
		out.Format = naming.DefaultMovieFormat
	}
	return out
}

// LoadMovieConfig lit le nommage des films en base (valeurs d'origine si rien n'est enregistré).
func LoadMovieConfig(db *sql.DB) MovieConfig {
	var raw string
	_ = db.QueryRow(`SELECT json FROM arr_config WHERE app='radarr' AND name='config_naming'`).Scan(&raw)
	return ParseMovieConfig(raw)
}

// MovieFormats : noms des formats personnalisés de Radarr à reprendre dans le nom de fichier (par identifiant).
func MovieFormats(db *sql.DB) map[int]string {
	include := map[int]string{}
	cr, err := db.Query(`SELECT src_id, name, raw FROM custom_format WHERE app='radarr'`)
	if err != nil {
		return include
	}
	defer cr.Close()
	for cr.Next() {
		var id int
		var name, raw string
		var o struct {
			Include bool `json:"includeCustomFormatWhenRenaming"`
		}
		if cr.Scan(&id, &name, &raw) == nil && json.Unmarshal([]byte(raw), &o) == nil && o.Include {
			include[id] = name
		}
	}
	return include
}

// planMovie calcule le renommage des fichiers d'un film (dans son dossier, sans sous-dossier).
func planMovie(db *sql.DB, mediaID int64) ([]Move, error) {
	cfg := LoadMovieConfig(db)
	var m naming.Movie
	var year, tmdb sql.NullInt64
	var imdb sql.NullString
	var dir, raw string
	if err := db.QueryRow(`SELECT title, year, tmdb_id, imdb_id, path, raw FROM media WHERE id=? AND kind='movie'`, mediaID).Scan(&m.Title, &year, &tmdb, &imdb, &dir, &raw); err != nil {
		return nil, err
	}
	m.Year, m.TmdbID, m.ImdbID = int(year.Int64), int(tmdb.Int64), imdb.String
	var o struct {
		Original string `json:"originalTitle"`
	}
	_ = json.Unmarshal([]byte(raw), &o)
	m.Original = o.Original
	include := MovieFormats(db)
	fr, err := db.Query(`SELECT id, relative_path, quality, release_group, scene_name, media_info, raw FROM media_file WHERE media_id=? ORDER BY relative_path`, mediaID)
	if err != nil {
		return nil, err
	}
	defer fr.Close()
	var moves []Move
	taken := map[string]bool{}
	for fr.Next() {
		var id int64
		var rel, quality, group, scene, mi, fraw string
		if fr.Scan(&id, &rel, &quality, &group, &scene, &mi, &fraw) != nil {
			continue
		}
		f := fileFor(rel, quality, group, scene, mi, fraw, include, false)
		name, err := cfg.Naming.BuildMovie(cfg.Format, m, f)
		if err != nil {
			moves = append(moves, Move{FileID: id, Old: rel, Conflict: err.Error()})
			continue
		}
		got := name
		if d := path.Dir(rel); d != "." {
			got = d + "/" + name
		}
		if got == rel {
			continue
		}
		mv := Move{FileID: id, Old: rel, New: got}
		switch {
		case taken[strings.ToLower(got)]:
			mv.Conflict = "deux fichiers auraient le même nom"
		case exists(filepath.Join(dir, filepath.FromSlash(got))):
			mv.Conflict = "un fichier de ce nom existe déjà"
		}
		taken[strings.ToLower(got)] = true
		moves = append(moves, mv)
	}
	return moves, nil
}

// fileFor reconstruit les caractéristiques d'un fichier de la bibliothèque utiles au nommage.
func fileFor(rel, quality, group, scene, mi, raw string, include map[int]string, anime bool) naming.File {
	var m struct {
		AudioCodec     string `json:"audioCodec"`
		AudioChannels  any    `json:"audioChannels"`
		AudioLanguages string `json:"audioLanguages"`
		VideoCodec     string `json:"videoCodec"`
		VideoBitDepth  int    `json:"videoBitDepth"`
		DynamicRange   string `json:"videoDynamicRangeType"`
	}
	_ = json.Unmarshal([]byte(mi), &m)
	var q struct {
		Revision struct{ Version, Real int } `json:"revision"`
		Quality  struct {
			Revision struct{ Version, Real int } `json:"revision"`
		} `json:"quality"`
		CF []struct {
			ID int `json:"id"`
		} `json:"customFormats"`
	}
	_ = json.Unmarshal([]byte(raw), &q)
	if q.Revision.Version == 0 {
		q.Revision = q.Quality.Revision
	}
	f := naming.File{QualityName: quality, Version: q.Revision.Version, Real: q.Revision.Real, ReleaseGroup: group, SceneName: scene,
		Extension: strings.ToLower(filepath.Ext(rel)), IsAnimeRelease: anime,
		MediaInfo: naming.MediaInfo{AudioCodec: m.AudioCodec, AudioChannels: channels(m.AudioChannels), VideoCodec: m.VideoCodec,
			VideoBitDepth: m.VideoBitDepth, VideoDynamicRangeType: m.DynamicRange, AudioLanguages: m.AudioLanguages}}
	for _, c := range q.CF {
		if n, ok := include[c.ID]; ok {
			f.CustomFormats = append(f.CustomFormats, n)
		}
	}
	if f.ReleaseGroup == "" {
		f.ReleaseGroup = parser.ParseReleaseGroup(scene)
	}
	return f
}
