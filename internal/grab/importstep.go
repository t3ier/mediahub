package grab

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"mediahub/internal/importer"
	"mediahub/internal/naming"
	"mediahub/internal/parser"
	"mediahub/internal/rename"
)

// Import : modes ModeOff (n'importe rien), ModeDryRun (journalise le plan sans toucher aux fichiers) et ModeLive.
// Réglage distinct de Mode : on peut télécharger pour de vrai sans encore écrire dans la bibliothèque.

// enCours : les imports en train de se faire et leur avancement en %, pour l'écran Activité.
var enCours sync.Map

// Importing dit si le téléchargement est en cours d'import, et où il en est (0 à 100).
func Importing(id int) (pct int, ok bool) {
	v, ok := enCours.Load(id)
	pct, _ = v.(int)
	return pct, ok
}

// step note l'avancement de l'import : « done » sur « total » de la tranche from-to.
func step(id, from, to, done, total int) {
	if total > 0 {
		enCours.Store(id, from+(to-from)*min(done, total)/total)
	}
}

func (s *Service) importOne(id int, contentPath string, now time.Time) error {
	enCours.Store(id, 0)
	defer enCours.Delete(id)
	if s.ImportMode == "" || s.ImportMode == ModeOff {
		return nil
	}
	var kind, title, quality, formats, langs, indexer string
	var media, qid, score int
	var size int64
	err := s.DB.QueryRow(`SELECT kind, media_src_id, title, quality, quality_id, formats, languages, score, size, indexer FROM download WHERE id=?`, id).
		Scan(&kind, &media, &title, &quality, &qid, &formats, &langs, &score, &size, &indexer)
	if err != nil {
		return err
	}
	if s.ImportMode == ModeLive {
		if name := s.withoutFrench(id, kind, media, contentPath); name != "" {
			why := "aucune piste audio française : " + name
			_, _ = s.DB.Exec(`UPDATE download SET state='quarantine', detail=? WHERE id=?`, why, id)
			s.event(now, kind, media, "quarantine", title, why)
			s.emit("manual_interaction", kind, media, title, fld("reason", "Raison", why))
			return nil
		}
	}
	if kind == "series" {
		if s.waits(id) { // épisode qui surclasse un pack : importé après lui, au prochain passage
			return nil
		}
		return s.importSeries(id, media, title, quality, formats, langs, indexer, qid, score, size, contentPath, now)
	}
	if kind != "movie" {
		return nil
	}
	var mediaID int64
	var mpath string
	if err := s.DB.QueryRow(`SELECT id, path FROM media WHERE kind='movie' AND src_id=?`, media).Scan(&mediaID, &mpath); err != nil {
		return fmt.Errorf("import %s: média introuvable", title)
	}
	var current int
	if s.DB.QueryRow(`SELECT src_id FROM media_file WHERE media_id=? AND src_id<0 LIMIT 1`, mediaID).Scan(&current) == nil && s.superseded(id, -current, kind, media) && s.choices(id) == nil {
		return s.dropSuperseded(id, kind, media, title, now)
	}
	var old []string
	rows, err := s.DB.Query(`SELECT relative_path FROM media_file WHERE media_id=?`, mediaID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var rel string
		if err := rows.Scan(&rel); err == nil {
			old = append(old, filepath.Join(mpath, filepath.FromSlash(rel)))
		}
	}
	rows.Close()

	in := importer.MovieInput{
		ContentPath: contentPath, MovieDir: mpath, OldFiles: old,
		StagingDir: s.StagingDir,
		MinBytes:   100 << 20, DryRun: s.ImportMode == ModeDryRun,
	}
	if s.MinVideoBytes > 0 {
		in.MinBytes = s.MinVideoBytes
	}
	in.SameName = func(old string) bool {
		rel, err := filepath.Rel(mpath, old)
		return err == nil && s.replacesFile(mediaID, filepath.ToSlash(rel), kind, media, qid, score, indexer)
	}
	if mc := rename.LoadMovieConfig(s.DB); mc.Rename { // réglage « Renommer les films » (Réglages › Nommage des fichiers)
		in.Name = func(video string) string { return s.movieName(mc, mediaID, video, title, quality, formats) }
	}
	for name := range s.choices(id) { // fichier désigné dans « Résoudre »
		in.Choice = name
	}
	in.Progress = func(done, total int) { step(id, 30, 70, done, total) }
	enCours.Store(id, 10)
	res, err := importer.ImportMovie(in)
	var q *importer.ErrQuarantine
	switch {
	case errors.As(err, &q):
		_, _ = s.DB.Exec(`UPDATE download SET state='quarantine', detail=? WHERE id=?`, q.Reason, id)
		s.event(now, kind, media, "quarantine", title, q.Reason)
		s.emit("manual_interaction", kind, media, title, fld("reason", "Raison", q.Reason))
		return nil
	case errors.Is(err, importer.ErrKept):
		return s.dropKept(id, kind, media, title, now)
	case errors.Is(err, importer.ErrNoVideo):
		s.fail(now, id, kind, media, title, "", "", "aucune vidéo exploitable dans le téléchargement")
		return nil
	case err != nil:
		return fmt.Errorf("import %s: %w", title, err)
	}
	if s.ImportMode == ModeDryRun {
		var n int
		_ = s.DB.QueryRow(`SELECT COUNT(*) FROM history WHERE event='dry_run_import' AND title=?`, title).Scan(&n)
		if n == 0 {
			s.event(now, kind, media, "dry_run_import", title, fmt.Sprintf("destination=%s remplace=%d", res.Dest, len(res.Replaced)))
		}
		return nil
	}

	// Base : remplacer les fichiers connus du film par le nouveau, dans une seule transaction.
	rel, err := filepath.Rel(mpath, res.Dest)
	if err != nil {
		rel = filepath.Base(res.Dest)
	}
	raw := fmt.Sprintf(`{"quality":{"quality":{"id":%d},"revision":{"version":1,"real":0}},"customFormats":%s}`, qid, customFormatsJSON(formats))
	enCours.Store(id, 70)
	prev := s.previousFile(mediaID)
	var mi, audio, subs string // pistes réelles du film : fiche et notification
	if s.Probe != nil {
		if info, err := s.Probe(res.Dest, title); err == nil && info != nil {
			mi, audio, subs = infoJSON(info), info.AudioLanguages, info.Subtitles
		} else {
			s.log().Warn("mediainfo indisponible", "fichier", filepath.Base(res.Dest), "erreur", err)
		}
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM media_file WHERE media_id=?`, mediaID); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO media_file(media_id, src_id, relative_path, size, quality, release_group, scene_name, custom_format_score, languages, media_info, added_at, raw)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, mediaID, -id, filepath.ToSlash(rel), size, quality, "", title, score, langs, mi, now.UTC().Format(time.RFC3339), raw); err != nil {
		return err
	}
	if st, e := os.Stat(res.Dest); e == nil {
		size = st.Size()
	}
	if _, err := tx.Exec(`UPDATE media SET size_on_disk=? WHERE id=?`, size, mediaID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE download SET state='imported', imported_at=?, detail=? WHERE id=?`, now.UTC().Format(time.RFC3339),
		importDetail(res), id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	enCours.Store(id, 90)
	_, _ = s.DB.Exec(`DELETE FROM setting WHERE key=?`, manualKey(id))
	s.checkAudio(mediaID)
	s.event(now, kind, media, "imported", title, importDetail(res))
	s.emitImport(kind, media, title, "", prev, quality, score, size, langs, audio, subs, indexer)
	return nil
}

func importDetail(r *importer.MovieResult) string {
	mode := "copie"
	if r.Linked || r.Already {
		mode = "hardlink"
	}
	return fmt.Sprintf("%s; %d sous-titre(s); %d fichier(s) remplacé(s) supprimé(s)", mode, len(r.Subs), len(r.Replaced))
}

func customFormatsJSON(ids string) string {
	ids = strings.TrimSpace(ids)
	if !strings.HasPrefix(ids, "[") {
		return "[]"
	}
	inner := strings.Trim(ids, "[]")
	if inner == "" {
		return "[]"
	}
	var parts []string
	for _, p := range strings.Split(inner, ",") {
		parts = append(parts, `{"id":`+strings.TrimSpace(p)+`}`)
	}
	return "[" + strings.Join(parts, ",") + "]"
}

// movieName construit le nom de fichier d'un film à l'import (sans extension) selon le format de nommage des films.
// En cas d'erreur de format, le nom d'origine est gardé : un import n'échoue jamais à cause du nommage.
func (s *Service) movieName(mc rename.MovieConfig, mediaID int64, video, scene, quality, formats string) string {
	var m naming.Movie
	var year, tmdb sql.NullInt64
	var imdb sql.NullString
	var raw string
	if s.DB.QueryRow(`SELECT title, year, tmdb_id, imdb_id, raw FROM media WHERE id=?`, mediaID).Scan(&m.Title, &year, &tmdb, &imdb, &raw) != nil {
		return ""
	}
	m.Year, m.TmdbID, m.ImdbID = int(year.Int64), int(tmdb.Int64), imdb.String
	var o struct {
		Original string `json:"originalTitle"`
	}
	_ = json.Unmarshal([]byte(raw), &o)
	m.Original = o.Original
	f := naming.File{QualityName: quality, Version: 1, ReleaseGroup: parser.ParseReleaseGroup(scene), SceneName: scene}
	include := rename.MovieFormats(s.DB)
	var ids []int
	_ = json.Unmarshal([]byte(strings.TrimSpace(formats)), &ids)
	for _, id := range ids {
		if n, ok := include[id]; ok {
			f.CustomFormats = append(f.CustomFormats, n)
		}
	}
	if s.Probe != nil {
		if mi, err := s.Probe(video, scene); err == nil && mi != nil {
			f.MediaInfo = naming.MediaInfo{AudioCodec: mi.AudioCodec, AudioChannels: mi.AudioChannels, VideoCodec: mi.VideoCodec,
				VideoBitDepth: mi.VideoBitDepth, VideoDynamicRangeType: mi.VideoDynamicRangeType, AudioLanguages: mi.AudioLanguages}
		}
	}
	name, err := mc.Naming.BuildMovie(mc.Format, m, f)
	if err != nil {
		s.log().Warn("nommage du film : nom d'origine gardé", "titre", m.Title, "err", err)
		return ""
	}
	return name
}
