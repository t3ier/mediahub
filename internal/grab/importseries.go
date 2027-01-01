package grab

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"mediahub/internal/importer"
	"mediahub/internal/mediainfo"
	"mediahub/internal/naming"
	"mediahub/internal/observe"
	"mediahub/internal/parser"
)

// keepNames : « renommer les épisodes » est décoché dans le nommage (les fichiers gardent le nom de la release).
func keepNames(db *sql.DB) bool {
	var raw string
	var c struct {
		Rename *bool `json:"renameEpisodes"`
	}
	if db.QueryRow(`SELECT json FROM arr_config WHERE app='sonarr' AND name='config_naming'`).Scan(&raw) != nil || json.Unmarshal([]byte(raw), &c) != nil {
		return false
	}
	return c.Rename != nil && !*c.Rename
}

// loadNaming lit le format de nommage de Sonarr importé (table arr_config).
func loadNaming(db *sql.DB) (naming.Config, error) {
	var raw string
	if err := db.QueryRow(`SELECT json FROM arr_config WHERE app='sonarr' AND name='config_naming'`).Scan(&raw); err != nil {
		return naming.Config{}, fmt.Errorf("format de nommage des séries introuvable : %w", err)
	}
	var c struct {
		ColonReplacementFormat       int    `json:"colonReplacementFormat"`
		CustomColonReplacementFormat string `json:"customColonReplacementFormat"`
		MultiEpisodeStyle            int    `json:"multiEpisodeStyle"`
		ReplaceIllegalCharacters     bool   `json:"replaceIllegalCharacters"`
		StandardEpisodeFormat        string `json:"standardEpisodeFormat"`
		AnimeEpisodeFormat           string `json:"animeEpisodeFormat"`
		SeasonFolderFormat           string `json:"seasonFolderFormat"`
		SpecialsFolderFormat         string `json:"specialsFolderFormat"`
	}
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		return naming.Config{}, err
	}
	return naming.Config{ColonReplacementFormat: c.ColonReplacementFormat, CustomColonReplacementFormat: c.CustomColonReplacementFormat,
		MultiEpisodeStyle: c.MultiEpisodeStyle, ReplaceIllegalCharacters: c.ReplaceIllegalCharacters, StandardEpisodeFormat: c.StandardEpisodeFormat,
		AnimeEpisodeFormat: c.AnimeEpisodeFormat, SeasonFolderFormat: c.SeasonFolderFormat, SpecialsFolderFormat: c.SpecialsFolderFormat}, nil
}

// renamingFormats : noms des formats personnalisés à inclure dans le nom de fichier (includeCustomFormatWhenRenaming).
func (s *Service) renamingFormats(idsJSON string) []string {
	var ids []int
	if json.Unmarshal([]byte(idsJSON), &ids) != nil {
		return nil
	}
	var out []string
	for _, id := range ids {
		var name, raw string
		if s.DB.QueryRow(`SELECT name, raw FROM custom_format WHERE app='sonarr' AND src_id=?`, id).Scan(&name, &raw) != nil {
			continue
		}
		var o struct {
			Include bool `json:"includeCustomFormatWhenRenaming"`
		}
		if json.Unmarshal([]byte(raw), &o) == nil && o.Include {
			out = append(out, name)
		}
	}
	return out
}

type epRow struct {
	srcID                    int64
	season, number, absolute int
	title                    string
	fileSrc                  int64
}

func (s *Service) importSeries(id int, media int, title, quality, formats, langs, indexer string, qid, score int, size int64, contentPath string, now time.Time) error {
	const kind = "series"
	var seasonN sql.NullInt64
	var epsJSON, seasonsJSON string
	var picked bool
	if err := s.DB.QueryRow(`SELECT season, episodes, seasons, manual FROM download WHERE id=?`, id).Scan(&seasonN, &epsJSON, &seasonsJSON, &picked); err != nil {
		return err
	}
	var packSeasons []int // pack de plusieurs saisons : seules ces saisons sont visées
	_ = json.Unmarshal([]byte(seasonsJSON), &packSeasons)
	var mediaID int64
	var mtitle, mpath, stype string
	var year sql.NullInt64
	if err := s.DB.QueryRow(`SELECT id, title, year, path, series_type FROM media WHERE kind='series' AND src_id=?`, media).Scan(&mediaID, &mtitle, &year, &mpath, &stype); err != nil {
		return fmt.Errorf("import %s: série introuvable", title)
	}
	cfg, err := loadNaming(s.DB)
	if err != nil {
		return err
	}
	// épisodes de la série
	num, known, err := s.numbering(mediaID, title, int(seasonN.Int64), stype == "anime")
	if err != nil {
		return err
	}
	manual := s.manual(id) // correspondances choisies dans « Résoudre » : elles priment sur les règles de remplacement
	var nums []int
	_ = json.Unmarshal([]byte(epsJSON), &nums)
	var wanted []importer.EpisodeRef
	for k, e := range known {
		if (!seasonN.Valid || int(seasonN.Int64) == k[0]) && (len(packSeasons) == 0 || contains(packSeasons, k[0])) && (len(nums) == 0 || contains(nums, k[1])) {
			wanted = append(wanted, importer.EpisodeRef{Season: e.season, Number: e.number, Absolute: e.absolute, Title: e.title})
		}
	}
	// un épisode déjà servi mieux entre-temps n'est pas remplacé ; s'il ne reste rien, rien n'est importé
	if manual != nil {
		wanted = wanted[:0]
		for _, eps := range manual {
			for _, e := range eps {
				if k, ok := known[e]; ok {
					wanted = append(wanted, importer.EpisodeRef{Season: k.season, Number: k.number, Absolute: k.absolute, Title: k.title})
				}
			}
		}
	}
	aimed := len(wanted)
	settled := map[[2]int]bool{} // épisodes visés au départ ; ceux qui restent à importer en sont retirés plus bas
	for _, w := range wanted {
		settled[[2]int{w.Season, w.Number}] = true
	}
	wanted = slices.DeleteFunc(wanted, func(w importer.EpisodeRef) bool {
		src := known[[2]int{w.Season, w.Number}].fileSrc
		return manual == nil && src < 0 && s.superseded(id, int(-src/1000), kind, media)
	})
	if aimed > 0 && len(wanted) == 0 {
		return s.dropSuperseded(id, kind, media, title, now)
	}
	// un fichier en place mieux noté ne bouge pas (voir yields)
	next := arrival{as: s.ranked(kind, media, qid, score, indexer), pack: len(nums) == 0, manual: picked}
	left := map[[2]int]bool{} // épisodes dont le fichier en place reste
	differs := false          // l'un d'eux a un autre score que le téléchargement
	stays := func(season, number int, a arrival) bool {
		src := known[[2]int{season, number}].fileSrc
		var rel string
		if src == 0 || s.DB.QueryRow(`SELECT relative_path FROM media_file WHERE media_id=? AND src_id=?`, mediaID, src).Scan(&rel) != nil || Gone(mpath, rel) {
			return false
		}
		cur, ok := s.owned(mediaID, rel, kind, media)
		if !ok || !s.yields(a, cur) {
			return false
		}
		left[[2]int{season, number}] = true
		differs = differs || total(a.as) != total(cur)
		return true
	}
	if manual == nil {
		wanted = slices.DeleteFunc(wanted, func(w importer.EpisodeRef) bool { return stays(w.Season, w.Number, next) })
		if aimed > 0 && len(wanted) == 0 {
			return s.dropWorse(id, next, differs, kind, media, title, now)
		}
	}
	for _, w := range wanted {
		delete(settled, [2]int{w.Season, w.Number})
	}
	// fichiers actuels des épisodes visés
	existing := map[[2]int][]string{}
	for _, w := range wanted {
		e := known[[2]int{w.Season, w.Number}]
		if e.fileSrc == 0 {
			continue
		}
		var rel string
		if s.DB.QueryRow(`SELECT relative_path FROM media_file WHERE media_id=? AND src_id=?`, mediaID, e.fileSrc).Scan(&rel) == nil {
			existing[[2]int{w.Season, w.Number}] = []string{filepath.Join(mpath, filepath.FromSlash(rel))}
		}
	}
	// tous les épisodes que porte chaque fichier actuel, visés ou non
	covers := map[string][][2]int{}
	for k, e := range known {
		var rel string
		if e.fileSrc != 0 && s.DB.QueryRow(`SELECT relative_path FROM media_file WHERE media_id=? AND src_id=?`, mediaID, e.fileSrc).Scan(&rel) == nil {
			p := filepath.Join(mpath, filepath.FromSlash(rel))
			covers[p] = append(covers[p], k)
		}
	}
	var oldSrc []int64
	for _, w := range wanted {
		oldSrc = append(oldSrc, known[[2]int{w.Season, w.Number}].fileSrc)
	}
	prev := s.previousFile(mediaID, oldSrc...)
	anime := stype == "anime"
	file := naming.File{QualityName: quality, Version: 1, ReleaseGroup: parser.ParseReleaseGroup(title), CustomFormats: s.renamingFormats(formats), IsAnimeRelease: anime}
	var infos = map[string]*mediainfo.Info{}
	in := importer.EpisodeInput{
		ContentPath: contentPath, SeriesDir: mpath, Wanted: wanted,
		Known: num.Known, KnownAbs: num.KnownAbs, Manual: manual,
		Series: naming.Series{Title: mtitle, Year: int(year.Int64), Anime: anime}, Naming: cfg, KeepNames: keepNames(s.DB), File: file, Existing: existing, Covers: covers,
		StagingDir: s.StagingDir, MinBytes: 100 << 20, DryRun: s.ImportMode == ModeDryRun, SkipUnknown: s.skipUnknown(id),
	}
	// pack plus court que la saison, dont tous les épisodes sont déjà en place : rien à importer, et rien à résoudre
	in.Settled = func(season, number int) bool { return settled[[2]int{season, number}] }
	if s.MinVideoBytes > 0 {
		in.MinBytes = s.MinVideoBytes
	}
	in.SameName = func(old string) bool {
		rel, err := filepath.Rel(mpath, old)
		return manual != nil || err == nil && s.replacesFile(mediaID, filepath.ToSlash(rel), kind, media, qid, score, indexer)
	}
	var fmts, heardFmts []int
	_ = json.Unmarshal([]byte(formats), &fmts)
	heardScore := score // le plus bas score d'une vidéo laissée à cause de ses pistes
	if manual == nil {
		rules := s.seriesAudioRules(mediaID)
		in.Keep = func(path string, eps []importer.EpisodeRef) bool {
			if !slices.ContainsFunc(eps, func(e importer.EpisodeRef) bool { return known[[2]int{e.Season, e.Number}].fileSrc != 0 }) {
				return false
			}
			a, f := s.heard(rules, next, fmts, path)
			keep := false
			for _, e := range eps { // un fichier double ne passe que si aucun de ses épisodes n'y perd
				keep = stays(e.Season, e.Number, a) || keep
			}
			if keep && a.as.Result.Score < heardScore {
				heardScore, heardFmts = a.as.Result.Score, f
			}
			return keep
		}
	}
	read := 0 // fichiers dont les pistes ont été lues
	in.Progress = func(done, total int) { step(id, 70, 90, done, total) }
	if s.Probe != nil {
		in.MediaInfo = func(path, scene string) naming.MediaInfo {
			mi, err := s.Probe(path, scene)
			read++
			step(id, 5, 70, read, len(wanted))
			if err != nil || mi == nil {
				s.log().Warn("mediainfo indisponible, le nom de fichier n'aura pas ces champs", "fichier", filepath.Base(path), "erreur", err)
				return naming.MediaInfo{}
			}
			infos[path] = mi
			return naming.MediaInfo{AudioCodec: mi.AudioCodec, AudioChannels: mi.AudioChannels, VideoCodec: mi.VideoCodec,
				VideoDynamicRangeType: mi.VideoDynamicRangeType, AudioLanguages: mi.AudioLanguages, VideoBitDepth: mi.VideoBitDepth}
		}
	}
	in.Renumber, in.RenumberName = num.Renumber, num.RenumberName
	enCours.Store(id, 5)
	res, err := importer.ImportEpisodes(in)
	var q *importer.ErrQuarantine
	switch {
	case errors.As(err, &q) && q.SameName && len(wanted) == 1 && prev.has && prev.quality == quality && prev.score >= score+observe.Bonuses(s.DB)[indexer]:
		// Doublon (release relancée après son remplacement) : rien à décider. Suivi comme un importé, le torrent finit son
		// partage puis est retiré avec ses données ; la bibliothèque n'est pas touchée.
		const why = "non importé : un fichier au moins aussi bon est déjà en place"
		if _, err := s.DB.Exec(`UPDATE download SET state='imported', imported_at=?, detail=? WHERE id=?`, now.UTC().Format(time.RFC3339), why, id); err != nil {
			return err
		}
		s.event(now, kind, media, "duplicate_skipped", title, why)
		return nil
	case errors.As(err, &q):
		_, _ = s.DB.Exec(`UPDATE download SET state='quarantine', detail=? WHERE id=?`, q.Reason, id)
		s.event(now, kind, media, "quarantine", title, q.Reason)
		s.emit("manual_interaction", kind, media, title, fld("reason", "Raison", q.Reason))
		return nil
	case errors.Is(err, importer.ErrKept):
		if heardFmts != nil { // « Résoudre » montre le score réel, pas celui que le titre annonçait
			if _, err := s.DB.Exec(`UPDATE download SET score=?, formats=? WHERE id=?`, heardScore, ints(heardFmts), id); err != nil {
				return err
			}
		}
		return s.dropWorse(id, next, differs, kind, media, title, now)
	case errors.Is(err, importer.ErrNoVideo):
		s.fail(now, id, kind, media, title, "", "", "aucune vidéo exploitable dans le téléchargement")
		return nil
	case err != nil:
		return fmt.Errorf("import %s: %w", title, err)
	}
	var dests, replaced []string
	for _, p := range res.Placed {
		dests = append(dests, p.Dest)
		replaced = append(replaced, p.Replaced...)
	}
	detail := fmt.Sprintf("%d fichier(s); %d remplacé(s) supprimé(s); %d ignoré(s)", len(res.Placed), len(replaced), len(res.Skipped))
	if len(left) > 0 {
		detail += fmt.Sprintf("; %d épisode(s) laissé(s) : fichier en place au moins aussi bon", len(left))
	}
	if s.ImportMode == ModeDryRun {
		var n int
		_ = s.DB.QueryRow(`SELECT COUNT(*) FROM history WHERE event='dry_run_import' AND title=?`, title).Scan(&n)
		if n == 0 {
			s.event(now, kind, media, "dry_run_import", title, detail)
		}
		return nil
	}
	enCours.Store(id, 90)
	if err := s.recordSeriesImport(id, mediaID, mpath, res, infos, quality, formats, langs, score, title, qid, now, detail); err != nil {
		return err
	}
	_, _ = s.DB.Exec(`DELETE FROM setting WHERE key=?`, manualKey(id))
	s.event(now, kind, media, "imported", title, detail)
	s.emitImport(kind, media, title, episodeLabel(res.Placed), prev, quality, score, size, langs, tracks(infos, func(i *mediainfo.Info) string { return i.AudioLanguages }), tracks(infos, func(i *mediainfo.Info) string { return i.Subtitles }), indexer)
	return nil
}

// skipUnknown : demandé depuis la file d'attente (« Importer les épisodes reconnus ») pour ce téléchargement.
func (s *Service) skipUnknown(id int) bool {
	var v string
	_ = s.DB.QueryRow(`SELECT value FROM setting WHERE key=?`, fmt.Sprintf("skip-unknown:%d", id)).Scan(&v)
	return v == "1"
}

func contains(l []int, n int) bool {
	for _, x := range l {
		if x == n {
			return true
		}
	}
	return false
}

// recordSeriesImport met la base à jour en une transaction : nouveaux fichiers, épisodes rattachés,
// anciens fichiers retirés, taille sur disque recalculée.
func (s *Service) recordSeriesImport(id int, mediaID int64, mpath string, res *importer.EpisodeResult, infos map[string]*mediainfo.Info,
	quality, formats, langs string, score int, title string, qid int, now time.Time, detail string) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	ts := now.UTC().Format(time.RFC3339)
	raw := fmt.Sprintf(`{"quality":{"quality":{"id":%d},"revision":{"version":1,"real":0}},"customFormats":%s}`, qid, customFormatsJSON(formats))
	var olds []int64 // fichiers que portaient les épisodes importés
	// un second import du même téléchargement (épisodes forcés depuis « Résoudre ») continue la numérotation du premier
	var low int64
	_ = tx.QueryRow(`SELECT COALESCE(MIN(src_id),0) FROM media_file WHERE media_id=? AND src_id<? AND src_id>?`, mediaID, -int64(id)*1000, -int64(id+1)*1000).Scan(&low)
	first := 0
	if low != 0 {
		first = int(-low - int64(id)*1000)
	}
	for i, p := range res.Placed {
		rel, err := filepath.Rel(mpath, p.Dest)
		if err != nil {
			rel = filepath.Base(p.Dest)
		}
		var sz int64
		if st, e := os.Stat(p.Dest); e == nil {
			sz = st.Size()
		}
		mi := ""
		if info := infos[p.Src]; info != nil {
			mi = infoJSON(info)
		}
		fileSrc := -int64(id)*1000 - int64(first+i+1)
		// note les anciens fichiers des épisodes couverts, puis insère le nouveau
		for _, e := range p.Episodes {
			var old int64
			if tx.QueryRow(`SELECT file_src_id FROM episode WHERE media_id=? AND season=? AND number=?`, mediaID, e.Season, e.Number).Scan(&old) == nil && old != 0 {
				olds = append(olds, old)
			}
		}
		if _, err := tx.Exec(`DELETE FROM media_file WHERE media_id=? AND relative_path=?`, mediaID, filepath.ToSlash(rel)); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO media_file(media_id, src_id, relative_path, size, quality, release_group, scene_name, custom_format_score, languages, media_info, added_at, raw)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, mediaID, fileSrc, filepath.ToSlash(rel), sz, quality, parser.ParseReleaseGroup(title), title, score, langs, mi, ts, raw); err != nil {
			return err
		}
		for _, e := range p.Episodes {
			if _, err := tx.Exec(`UPDATE episode SET file_src_id=? WHERE media_id=? AND season=? AND number=?`, fileSrc, mediaID, e.Season, e.Number); err != nil {
				return err
			}
		}
	}
	// un ancien fichier multi-épisodes qui porte encore un épisode non importé reste en bibliothèque
	for _, old := range olds {
		if _, err := tx.Exec(`DELETE FROM media_file WHERE media_id=? AND src_id=? AND NOT EXISTS (SELECT 1 FROM episode WHERE media_id=? AND file_src_id=?)`, mediaID, old, mediaID, old); err != nil {
			return err
		}
	}
	// un épisode dont le fichier a disparu (même chemin réécrit) redevient manquant
	if _, err := tx.Exec(`UPDATE episode SET file_src_id=0 WHERE media_id=? AND file_src_id<>0 AND file_src_id NOT IN (SELECT src_id FROM media_file WHERE media_id=?)`, mediaID, mediaID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE media SET size_on_disk=(SELECT COALESCE(SUM(size),0) FROM media_file WHERE media_id=?) WHERE id=?`, mediaID, mediaID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE download SET state='imported', imported_at=?, detail=? WHERE id=?`, ts, detail, id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	s.checkAudio(mediaID)
	return nil
}

// infoJSON : le relevé MediaInfo tel qu'il est gardé avec le fichier.
func infoJSON(i *mediainfo.Info) string {
	b, _ := json.Marshal(map[string]any{"audioCodec": i.AudioCodec, "audioChannels": i.AudioChannels, "audioLanguages": i.AudioLanguages, "audioUntagged": i.AudioUntagged,
		"videoCodec": i.VideoCodec, "videoBitDepth": i.VideoBitDepth, "videoDynamicRangeType": i.VideoDynamicRangeType,
		"resolution": i.Resolution, "runTime": i.RunTime, "subtitles": i.Subtitles})
	return string(b)
}

// tracks : langues des pistes lues dans les fichiers importés (codes séparés par « / », sans doublon, dans leur ordre).
func tracks(infos map[string]*mediainfo.Info, of func(*mediainfo.Info) string) string {
	paths := make([]string, 0, len(infos))
	for p := range infos {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	seen := map[string]bool{}
	var out []string
	for _, p := range paths {
		if infos[p] == nil {
			continue
		}
		for _, c := range strings.Split(of(infos[p]), "/") {
			if c != "" && !seen[c] {
				seen[c] = true
				out = append(out, c)
			}
		}
	}
	return strings.Join(out, "/")
}
