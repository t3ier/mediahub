// Package rename : renommage des épisodes existants d'une série selon le format de nommage (aperçu puis application).
// Rien n'est écrasé : si la destination existe, le fichier est signalé et laissé tel quel.
package rename

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"mediahub/internal/importer"
	"mediahub/internal/naming"
	"mediahub/internal/parser"
)

type Move struct {
	FileID   int64
	Old, New string // chemins relatifs au dossier de la série (séparateur « / »)
	Conflict string // non vide : renommage impossible (raison)
}

func channels(v any) string {
	switch x := v.(type) {
	case float64:
		if x == float64(int(x)) {
			return fmt.Sprintf("%d.0", int(x))
		}
		return fmt.Sprintf("%.1f", x)
	case string:
		if x != "" && !strings.Contains(x, ".") {
			return x + ".0"
		}
		return x
	}
	return ""
}

func loadConfig(db *sql.DB) (naming.Config, error) {
	var raw string
	if err := db.QueryRow(`SELECT json FROM arr_config WHERE app='sonarr' AND name='config_naming'`).Scan(&raw); err != nil {
		return naming.Config{}, fmt.Errorf("format de nommage introuvable: %w", err)
	}
	var c struct {
		Colon       int    `json:"colonReplacementFormat"`
		CustomColon string `json:"customColonReplacementFormat"`
		Multi       int    `json:"multiEpisodeStyle"`
		Replace     bool   `json:"replaceIllegalCharacters"`
		Std         string `json:"standardEpisodeFormat"`
		Anime       string `json:"animeEpisodeFormat"`
		Season      string `json:"seasonFolderFormat"`
		Specials    string `json:"specialsFolderFormat"`
	}
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return naming.Config{}, err
	}
	return naming.Config{ColonReplacementFormat: c.Colon, CustomColonReplacementFormat: c.CustomColon, MultiEpisodeStyle: c.Multi, ReplaceIllegalCharacters: c.Replace,
		StandardEpisodeFormat: c.Std, AnimeEpisodeFormat: c.Anime, SeasonFolderFormat: c.Season, SpecialsFolderFormat: c.Specials}, nil
}

// Plan calcule les renommages d'une série (aucune écriture).
func Plan(db *sql.DB, mediaID int64) ([]Move, error) {
	var kind string
	if db.QueryRow(`SELECT kind FROM media WHERE id=?`, mediaID).Scan(&kind) == nil && kind == "movie" {
		return planMovie(db, mediaID)
	}
	cfg, err := loadConfig(db)
	if err != nil {
		return nil, err
	}
	var title, seriesType, dir string
	var year sql.NullInt64
	if err := db.QueryRow(`SELECT title, year, series_type, path FROM media WHERE id=? AND kind='series'`, mediaID).Scan(&title, &year, &seriesType, &dir); err != nil {
		return nil, err
	}
	series := naming.Series{Title: title, Year: int(year.Int64), Anime: seriesType == "anime"}
	include := map[int]string{}
	cr, err := db.Query(`SELECT src_id, name, raw FROM custom_format WHERE app='sonarr'`)
	if err == nil {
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
		cr.Close()
	}
	eps := map[int64][]naming.Episode{}
	er, err := db.Query(`SELECT file_src_id, season, number, absolute, title FROM episode WHERE media_id=? AND file_src_id<>0`, mediaID)
	if err != nil {
		return nil, err
	}
	for er.Next() {
		var f int64
		var e naming.Episode
		if er.Scan(&f, &e.Season, &e.Number, &e.Absolute, &e.Title) == nil {
			eps[f] = append(eps[f], e)
		}
	}
	er.Close()
	fr, err := db.Query(`SELECT id, src_id, relative_path, quality, release_group, scene_name, media_info, raw FROM media_file WHERE media_id=? ORDER BY relative_path`, mediaID)
	if err != nil {
		return nil, err
	}
	defer fr.Close()
	var moves []Move
	taken := map[string]bool{}
	for fr.Next() {
		var id, src int64
		var rel, quality, group, scene, mi, raw string
		if fr.Scan(&id, &src, &rel, &quality, &group, &scene, &mi, &raw) != nil {
			continue
		}
		list := eps[src]
		if len(list) == 0 {
			continue // fichier non rattaché à un épisode : on n'y touche pas
		}
		sort.Slice(list, func(i, j int) bool { return list[i].Number < list[j].Number })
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
			Quality struct {
				ID int `json:"id"`
			} `json:"quality"`
			Revision struct{ Version, Real int } `json:"revision"`
			CF       []struct {
				ID int `json:"id"`
			} `json:"customFormats"`
		}
		_ = json.Unmarshal([]byte(raw), &q)
		f := naming.File{QualityName: quality, Version: q.Revision.Version, Real: q.Revision.Real, ReleaseGroup: group, SceneName: scene,
			Extension: strings.ToLower(filepath.Ext(rel)), IsAnimeRelease: series.Anime,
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
		got, err := cfg.Build(series, list, f)
		if err != nil {
			moves = append(moves, Move{FileID: id, Old: rel, Conflict: err.Error()})
			continue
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

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

// Apply exécute les renommages sans conflit. Les sous-titres voisins (même nom de base) suivent. Renvoie le nombre de fichiers renommés.
func Apply(db *sql.DB, mediaID int64) (done int, errs []error) {
	moves, err := Plan(db, mediaID)
	if err != nil {
		return 0, []error{err}
	}
	var dir string
	if db.QueryRow(`SELECT path FROM media WHERE id=?`, mediaID).Scan(&dir) != nil {
		return 0, []error{fmt.Errorf("série introuvable")}
	}
	for _, mv := range moves {
		if mv.Conflict != "" || mv.New == "" {
			continue
		}
		oldAbs, newAbs := filepath.Join(dir, filepath.FromSlash(mv.Old)), filepath.Join(dir, filepath.FromSlash(mv.New))
		if !exists(oldAbs) {
			errs = append(errs, fmt.Errorf("%s : fichier absent du disque", mv.Old))
			continue
		}
		if err := os.MkdirAll(filepath.Dir(newAbs), 0o775); err != nil {
			errs = append(errs, err)
			continue
		}
		if err := os.Rename(oldAbs, newAbs); err != nil {
			errs = append(errs, fmt.Errorf("%s : %w", mv.Old, err))
			continue
		}
		// sous-titres voisins
		oldStem := strings.TrimSuffix(oldAbs, filepath.Ext(oldAbs))
		newStem := strings.TrimSuffix(newAbs, filepath.Ext(newAbs))
		if subs, _ := filepath.Glob(escapeGlob(oldStem) + ".*"); len(subs) > 0 {
			for _, s := range subs {
				if strings.EqualFold(filepath.Ext(s), ".srt") && !exists(newStem+strings.TrimPrefix(s, oldStem)) {
					_ = os.Rename(s, newStem+strings.TrimPrefix(s, oldStem))
				}
			}
		}
		if _, err := db.Exec(`UPDATE media_file SET relative_path=? WHERE id=?`, mv.New, mv.FileID); err != nil {
			errs = append(errs, err)
			continue
		}
		done++
	}
	if done > 0 {
		importer.PruneEmpty(dir)
	}
	return done, errs
}

func escapeGlob(s string) string {
	return strings.NewReplacer(`[`, `\[`, `]`, `\]`, `*`, `\*`, `?`, `\?`).Replace(s)
}
