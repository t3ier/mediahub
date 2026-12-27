// Package arr importe un export JSON (lecture seule) de Sonarr/Radarr dans la base mediahub.
package arrfixture

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"mediahub/internal/store"
)

// Summary résume ce qui a été importé, pour contrôle contre les chiffres de Sonarr/Radarr.
type Summary struct {
	Series, Episodes, SeriesFiles, Movies, MovieFiles int
	Profiles, CustomFormats, Configs                  int
}

type obj = map[string]any

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func str(o obj, k string) string {
	if s, ok := o[k].(string); ok {
		return s
	}
	return ""
}

func num(o obj, k string) int64 {
	if f, ok := o[k].(float64); ok {
		return int64(f)
	}
	return 0
}

func boolInt(o obj, k string) int {
	if b, _ := o[k].(bool); b {
		return 1
	}
	return 0
}

func nullable(o obj, k string) any {
	if n := num(o, k); n != 0 {
		return n
	}
	return nil
}

func raw(o obj) string { b, _ := json.Marshal(o); return string(b) }

func nameList(o obj, k string) string {
	var names []string
	if l, ok := o[k].([]any); ok {
		for _, x := range l {
			if m, ok := x.(obj); ok {
				names = append(names, str(m, "name"))
			}
		}
	}
	return strings.Join(names, ", ")
}

func qualityName(o obj) string {
	if q, ok := o["quality"].(obj); ok {
		if qq, ok := q["quality"].(obj); ok {
			return str(qq, "name")
		}
	}
	return ""
}

func mediaInfo(o obj) string {
	if m, ok := o["mediaInfo"]; ok && m != nil {
		b, _ := json.Marshal(m)
		return string(b)
	}
	return ""
}

// Import remplace la bibliothèque importée par le contenu de dir (dossier d'export).
func Import(st *store.Store, dir string) (Summary, error) {
	var sum Summary
	if v, ok, _ := st.Setting("config.edited"); ok && v != "" {
		return sum, errors.New("la configuration (profils, formats, tailles, nommage) a été modifiée dans mediahub le " + v + " : import refusé pour ne pas écraser ces modifications")
	}
	tx, err := st.DB.Begin()
	if err != nil {
		return sum, err
	}
	defer tx.Rollback()
	// Les décisions de mediahub dépendent de la bibliothèque importée : elles sont recalculées après un import.
	if _, err := tx.Exec("DELETE FROM decision WHERE source = 'mediahub'"); err != nil {
		return sum, err
	}
	for _, t := range []string{"episode", "media_file", "media", "quality_profile", "custom_format", "arr_config"} {
		if _, err := tx.Exec("DELETE FROM " + t); err != nil {
			return sum, err
		}
	}
	for _, app := range []string{"sonarr", "radarr"} {
		if err := importCommon(tx, dir, app, &sum); err != nil {
			return sum, fmt.Errorf("%s: %w", app, err)
		}
	}
	if err := importSeries(tx, dir, &sum); err != nil {
		return sum, fmt.Errorf("sonarr: %w", err)
	}
	if err := importMovies(tx, dir, &sum); err != nil {
		return sum, fmt.Errorf("radarr: %w", err)
	}
	return sum, tx.Commit()
}

func importCommon(tx *sql.Tx, dir, app string, sum *Summary) error {
	var profiles, formats []obj
	if err := readJSON(filepath.Join(dir, app, "qualityprofile.json"), &profiles); err != nil {
		return err
	}
	for _, p := range profiles {
		if _, err := tx.Exec(`INSERT INTO quality_profile(app,src_id,name,cutoff,cutoff_format_score,min_format_score,min_upgrade_format_score,upgrade_allowed,raw)
			VALUES(?,?,?,?,?,?,?,?,?)`, app, num(p, "id"), str(p, "name"), num(p, "cutoff"), num(p, "cutoffFormatScore"),
			num(p, "minFormatScore"), num(p, "minUpgradeFormatScore"), boolInt(p, "upgradeAllowed"), raw(p)); err != nil {
			return err
		}
		sum.Profiles++
	}
	if err := readJSON(filepath.Join(dir, app, "customformat.json"), &formats); err != nil {
		return err
	}
	for _, f := range formats {
		if _, err := tx.Exec(`INSERT INTO custom_format(app,src_id,name,raw) VALUES(?,?,?,?)`,
			app, num(f, "id"), str(f, "name"), raw(f)); err != nil {
			return err
		}
		sum.CustomFormats++
	}
	for _, name := range []string{"config_naming", "config_mediamanagement", "config_indexer", "config_downloadclient",
		"indexer", "downloadclient", "rootfolder", "tag", "delayprofile", "qualitydefinition", "releaseprofile",
		"remotepathmapping", "languageprofile", "system_status"} {
		b, err := os.ReadFile(filepath.Join(dir, app, name+".json"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO arr_config(app,name,json) VALUES(?,?,?)`, app, name, string(b)); err != nil {
			return err
		}
		sum.Configs++
	}
	return nil
}

func insertMedia(tx *sql.Tx, kind string, o obj) (int64, error) {
	r, err := tx.Exec(`INSERT INTO media(kind,src_id,title,sort_title,year,tmdb_id,tvdb_id,imdb_id,path,root_folder,monitored,
		status,series_type,quality_profile_id,size_on_disk,added_at,overview,raw) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		kind, num(o, "id"), str(o, "title"), str(o, "sortTitle"), nullable(o, "year"), nullable(o, "tmdbId"),
		nullable(o, "tvdbId"), str(o, "imdbId"), str(o, "path"), str(o, "rootFolderPath"), boolInt(o, "monitored"),
		str(o, "status"), str(o, "seriesType"), nullable(o, "qualityProfileId"), sizeOnDisk(o), str(o, "added"),
		str(o, "overview"), raw(o))
	if err != nil {
		return 0, err
	}
	return r.LastInsertId()
}

func sizeOnDisk(o obj) int64 {
	if n := num(o, "sizeOnDisk"); n != 0 {
		return n
	}
	if s, ok := o["statistics"].(obj); ok {
		return num(s, "sizeOnDisk")
	}
	return 0
}

func insertFile(tx *sql.Tx, mediaID int64, f obj) error {
	_, err := tx.Exec(`INSERT INTO media_file(media_id,src_id,relative_path,size,quality,release_group,scene_name,custom_format_score,
		languages,media_info,added_at,raw) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, mediaID, num(f, "id"), str(f, "relativePath"),
		num(f, "size"), qualityName(f), str(f, "releaseGroup"), str(f, "sceneName"), num(f, "customFormatScore"),
		nameList(f, "languages"), mediaInfo(f), str(f, "dateAdded"), raw(f))
	return err
}

func importSeries(tx *sql.Tx, dir string, sum *Summary) error {
	var series []obj
	if err := readJSON(filepath.Join(dir, "sonarr", "series.json"), &series); err != nil {
		return err
	}
	for _, s := range series {
		mid, err := insertMedia(tx, "series", s)
		if err != nil {
			return err
		}
		sum.Series++
		sid := fmt.Sprint(num(s, "id"))
		var eps, files []obj
		if err := readJSON(filepath.Join(dir, "sonarr", "episodes", sid+".json"), &eps); err != nil {
			return err
		}
		for _, e := range eps {
			if _, err := tx.Exec(`INSERT INTO episode(media_id,src_id,season,number,title,air_date,monitored,file_src_id,tvdb_id,runtime,absolute)
				VALUES(?,?,?,?,?,?,?,?,?,?,?)`, mid, num(e, "id"), num(e, "seasonNumber"), num(e, "episodeNumber"), str(e, "title"),
				str(e, "airDate"), boolInt(e, "monitored"), num(e, "episodeFileId"), nullable(e, "tvdbId"), num(e, "runtime"), num(e, "absoluteEpisodeNumber")); err != nil {
				return err
			}
			sum.Episodes++
		}
		if err := readJSON(filepath.Join(dir, "sonarr", "episodefiles", sid+".json"), &files); err != nil {
			return err
		}
		for _, f := range files {
			if err := insertFile(tx, mid, f); err != nil {
				return err
			}
			sum.SeriesFiles++
		}
	}
	return nil
}

func importMovies(tx *sql.Tx, dir string, sum *Summary) error {
	var movies []obj
	if err := readJSON(filepath.Join(dir, "radarr", "movie.json"), &movies); err != nil {
		return err
	}
	for _, m := range movies {
		mid, err := insertMedia(tx, "movie", m)
		if err != nil {
			return err
		}
		sum.Movies++
		if f, ok := m["movieFile"].(obj); ok {
			if err := insertFile(tx, mid, f); err != nil {
				return err
			}
			sum.MovieFiles++
		}
	}
	return nil
}
