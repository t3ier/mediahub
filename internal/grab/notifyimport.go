package grab

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"mediahub/internal/importer"
	"mediahub/internal/langue"
	"mediahub/internal/notify"
	"mediahub/internal/observe"
)

// Notification d'ajout à la bibliothèque : un seul message par import, avec l'affiche, le titre, l'épisode (séries),
// le type (ajout, upgrade de qualité, upgrade de score), la qualité, la taille et les langues.

// prevFile : le fichier que l'import remplace (has = faux pour un nouvel ajout).
type prevFile struct {
	has     bool
	quality string
	score   int // bonus de l'indexeur compris
}

// previousFile lit le fichier déjà en bibliothèque (avant son remplacement). srcIDs : fichiers des épisodes visés ;
// vide pour un film, dont le fichier est le seul du média.
func (s *Service) previousFile(mediaID int64, srcIDs ...int64) prevFile {
	var p prevFile
	var fid int64
	bonus := observe.FileBonuses(s.DB, mediaID)
	if len(srcIDs) == 0 {
		p.has = s.DB.QueryRow(`SELECT id, quality, custom_format_score FROM media_file WHERE media_id=? ORDER BY id LIMIT 1`, mediaID).Scan(&fid, &p.quality, &p.score) == nil
		p.score += bonus[fid]
		return p
	}
	for _, id := range srcIDs {
		if id != 0 && s.DB.QueryRow(`SELECT id, quality, custom_format_score FROM media_file WHERE media_id=? AND src_id=?`, mediaID, id).Scan(&fid, &p.quality, &p.score) == nil {
			p.has = true
			p.score += bonus[fid]
			return p
		}
	}
	return p
}

// LanguageLabel : languageLabel, pour les fiches.
func LanguageLabel(kind, raw string) string { return languageLabel(kind, raw) }

// languageLabel : « Français, Anglais » à partir de la liste d'identifiants stockée (JSON). Vide si inconnue.
func languageLabel(kind, raw string) string {
	var ids []int
	if json.Unmarshal([]byte(raw), &ids) != nil {
		return ""
	}
	var out []string
	for _, id := range ids {
		if n := langue.ParID(kind, id); n != "" {
			out = append(out, n)
		}
	}
	return strings.Join(out, ", ")
}

// episodeLabel : « S01E03 », « S01E01–E04 » (suite continue) ou « S01E01 S01E03 » ; au-delà de six épisodes, un décompte.
func episodeLabel(pl []importer.Placement) string {
	seen := map[[2]int]bool{}
	var eps [][2]int
	for _, p := range pl {
		for _, e := range p.Episodes {
			if k := [2]int{e.Season, e.Number}; !seen[k] {
				seen[k] = true
				eps = append(eps, k)
			}
		}
	}
	if len(eps) == 0 {
		return ""
	}
	sort.Slice(eps, func(i, j int) bool { return eps[i][0] < eps[j][0] || (eps[i][0] == eps[j][0] && eps[i][1] < eps[j][1]) })
	if len(eps) > 6 {
		seasons := map[int]bool{}
		for _, e := range eps {
			seasons[e[0]] = true
		}
		if len(seasons) == 1 {
			return fmt.Sprintf("S%02d - %d épisodes", eps[0][0], len(eps))
		}
		return fmt.Sprintf("%d épisodes", len(eps))
	}
	var out []string
	for i := 0; i < len(eps); {
		j := i
		for j+1 < len(eps) && eps[j+1][0] == eps[i][0] && eps[j+1][1] == eps[j][1]+1 {
			j++
		}
		if j > i {
			out = append(out, fmt.Sprintf("S%02dE%02d–E%02d", eps[i][0], eps[i][1], eps[j][1]))
		} else {
			out = append(out, fmt.Sprintf("S%02dE%02d", eps[i][0], eps[i][1]))
		}
		i = j + 1
	}
	return strings.Join(out, " ")
}

// emitImport publie la notification d'ajout (« import ») ou de mise à niveau (« import_upgrade »).
func (s *Service) emitImport(kind string, media int, release, episodes string, prev prevFile, quality string, score int, size int64, langs, audio, subs, indexer string) {
	if s.Emit == nil {
		return
	}
	title, poster := s.mediaLabel(kind, media)
	if title == "" {
		title = release
	}
	ev := "import"
	if prev.has {
		ev = "import_upgrade"
	}
	if episodes != "" {
		title += " - " + episodes
	}
	// Les pistes lues dans le fichier priment sur la langue déduite du nom de la release.
	voix := strings.Join(TrackLanguages(audio), ", ")
	if voix == "" {
		voix = languageLabel(kind, langs)
	}
	fields := []notify.Field{
		fld("quality", "Qualité", quality), fld("size", "Taille", humanSize(size)),
		fld("languages", "Langues", voix), fld("subtitles", "Sous-titres", SubtitleLabel(release, subs)),
	}
	if prev.has { // remplacement : score avant et après, bonus d'indexeur compris des deux côtés
		fields = append(fields, fld("score", "Score", fmt.Sprintf("%d → %d", prev.score, score+observe.Bonuses(s.DB)[indexer])))
	}
	s.Emit(notify.Message{Event: ev, Title: title, Thumbnail: poster, Fields: fields})
}

// TrackLanguages nomme les langues de pistes « fre/eng/hrv ». Une langue inconnue n'est pas citée.
func TrackLanguages(tracks string) []string {
	var out []string
	for _, c := range strings.Split(tracks, "/") {
		if n := langue.Nom(c); n != "" && !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// SubtitleLabel : « Français, Anglais ». Pistes réelles du fichier (codes ISO 639-2 séparés par « / », quand MediaInfo les a lues),
// sinon indications du nom de la release (VOSTFR, SUBFRENCH, ENG SUBS…). Vide s'il n'y en a pas.
func SubtitleLabel(release, tracks string) string {
	out := TrackLanguages(tracks)
	add := func(n string) {
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	if len(out) > 0 {
		return strings.Join(out, ", ")
	}
	r := strings.ToLower(release)
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(r, w) {
				return true
			}
		}
		return false
	}
	if has("vostfr", "subfrench", "sub french", "subfr", "vost.", "vost ") {
		add("Français")
	}
	if has("engsub", "eng sub", "english sub", "subbed", "vostang") {
		add("Anglais")
	}
	if len(out) == 0 && has("multisub", "multi-sub", "multi sub") {
		add("Multiples")
	}
	return strings.Join(out, ", ")
}
