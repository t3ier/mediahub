package grab

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"mediahub/internal/importer"
	"mediahub/internal/observe"
	"mediahub/internal/renumber"
)

// numbering : ce qu'il faut pour rattacher des fichiers aux épisodes d'une série (import et aperçu de « Résoudre »).
func (s *Service) numbering(mediaID int64, title string, season int, anime bool) (importer.EpisodeInput, map[[2]int]epRow, error) {
	var in importer.EpisodeInput
	rows, err := s.DB.Query(`SELECT src_id, season, number, title, file_src_id, absolute FROM episode WHERE media_id=?`, mediaID)
	if err != nil {
		return in, nil, err
	}
	known := map[[2]int]epRow{}
	for rows.Next() {
		var e epRow
		if err := rows.Scan(&e.srcID, &e.season, &e.number, &e.title, &e.fileSrc, &e.absolute); err == nil {
			known[[2]int{e.season, e.number}] = e
		}
	}
	rows.Close()
	ref := func(e epRow) importer.EpisodeRef {
		return importer.EpisodeRef{Season: e.season, Number: e.number, Absolute: e.absolute, Title: e.title}
	}
	in.Series.Anime = anime
	in.Known = func(se, n int) (importer.EpisodeRef, bool) {
		e, ok := known[[2]int{se, n}]
		return ref(e), ok
	}
	in.KnownAbs = func(abs int) (importer.EpisodeRef, bool) {
		for _, e := range known {
			if e.absolute == abs && abs > 0 && e.season > 0 {
				return ref(e), true
			}
		}
		return importer.EpisodeRef{}, false
	}
	s.arcNumbering(&in, mediaID, title, season)
	arc := in.Renumber
	in.Renumber = func(se int, eps, abs []int) (int, []int, bool) {
		if arc != nil {
			if to, n, ok := arc(se, eps, abs); ok {
				return to, n, true
			}
		}
		return renumber.Translate(s.DB, mediaID, se, eps)
	}
	return in, known, nil
}

func manualKey(id int) string { return fmt.Sprintf("map:%d", id) }

var codeRe = regexp.MustCompile(`(?i)^\s*S(\d{1,3})\s*((?:E\d{1,4})+)\s*$`)

// ParseCode lit « S23E01 » (ou « S01E01E02 ») en couples {saison, épisode} ; rien si le texte est autre chose.
func ParseCode(code string) [][2]int {
	m := codeRe.FindStringSubmatch(code)
	if m == nil {
		return nil
	}
	se, _ := strconv.Atoi(m[1])
	var out [][2]int
	for _, n := range strings.Split(strings.ToUpper(m[2]), "E")[1:] {
		v, _ := strconv.Atoi(n)
		out = append(out, [2]int{se, v})
	}
	return out
}

// SetManual enregistre les correspondances choisies (nom de fichier vers code) pour le prochain import.
func (s *Service) SetManual(id int, codes map[string]string) error {
	b, err := json.Marshal(codes)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(`INSERT INTO setting(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, manualKey(id), string(b))
	return err
}

// choices : ce qui a été choisi dans « Résoudre » pour ce téléchargement (nom de fichier vers code) ; nil : rien.
func (s *Service) choices(id int) map[string]string {
	var v string
	codes := map[string]string{}
	if s.DB.QueryRow(`SELECT value FROM setting WHERE key=?`, manualKey(id)).Scan(&v) != nil || json.Unmarshal([]byte(v), &codes) != nil || len(codes) == 0 {
		return nil
	}
	return codes
}

func (s *Service) manual(id int) map[string][][2]int {
	codes := s.choices(id)
	if codes == nil {
		return nil
	}
	out := map[string][][2]int{}
	for name, code := range codes {
		if eps := ParseCode(code); eps != nil {
			out[name] = eps
		}
	}
	return out
}

// FileMatch : ce que l'import ferait d'un fichier du téléchargement.
type FileMatch struct {
	Code    string // « S23E01 » ; vide : non reconnu
	Current string // fichier en place pour cet épisode
	Note    string
	Import  bool // nouveau, ou meilleur que le fichier en place
}

// Preview dit, fichier par fichier, ce que mediahub a reconnu et ce qu'il remplacerait.
func (s *Service) Preview(id int, names []string) ([]FileMatch, error) {
	var media, qid, score int
	var title, indexer string
	var season sql.NullInt64
	if err := s.DB.QueryRow(`SELECT media_src_id, title, season, quality_id, score, indexer FROM download WHERE id=? AND kind='series'`, id).Scan(&media, &title, &season, &qid, &score, &indexer); err != nil {
		return nil, err
	}
	var mediaID int64
	var stype string
	if err := s.DB.QueryRow(`SELECT id, series_type FROM media WHERE kind='series' AND src_id=?`, media).Scan(&mediaID, &stype); err != nil {
		return nil, err
	}
	in, known, err := s.numbering(mediaID, title, int(season.Int64), stype == "anime")
	if err != nil {
		return nil, err
	}
	if season.Valid {
		in.Wanted = []importer.EpisodeRef{{Season: int(season.Int64)}}
	}
	bonus := observe.FileBonuses(s.DB, mediaID)
	out := make([]FileMatch, len(names))
	for i, name := range names {
		m := &out[i]
		se, numbers, err := importer.Identify(in, name)
		var q *importer.ErrQuarantine
		if errors.As(err, &q) {
			m.Note = strings.TrimSuffix(q.Reason, " : "+name)
			m.Note = strings.TrimSuffix(m.Note, " ("+name+")")
			continue
		}
		for _, n := range numbers {
			e, ok := known[[2]int{se, n}]
			m.Code += fmt.Sprintf("E%02d", n)
			if !ok {
				m.Note = "cet épisode n'existe pas dans la série"
				continue
			}
			var rel, quality string
			var sc int
			var fid int64
			if e.fileSrc == 0 || s.DB.QueryRow(`SELECT id, relative_path, quality, custom_format_score FROM media_file WHERE media_id=? AND src_id=?`, mediaID, e.fileSrc).Scan(&fid, &rel, &quality, &sc) != nil {
				m.Note, m.Import = "épisode sans fichier : il sera ajouté", true
				continue
			}
			m.Current = fmt.Sprintf("%s, score %d", quality, sc+bonus[fid])
			if s.replacesFile(mediaID, rel, "series", media, qid, score, indexer) {
				m.Note, m.Import = "remplacera le fichier en place", true
			} else {
				m.Note = "le fichier en place est au moins aussi bon"
			}
		}
		if m.Code != "" {
			m.Code = fmt.Sprintf("S%02d%s", se, m.Code)
		}
	}
	return out, nil
}
