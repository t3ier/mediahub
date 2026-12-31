package grab

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"mediahub/internal/decision"
	"mediahub/internal/mediainfo"
	"mediahub/internal/observe"
)

// Comparaison, épisode par épisode, de ce qui arrive avec le fichier en place : un import ne remplace jamais un épisode
// mieux noté. Seule la fenêtre « Résoudre » permet de passer outre.

// owned : le fichier de la bibliothèque à ce chemin, réduit à ce que les comparaisons regardent.
func (s *Service) owned(mediaID int64, rel, kind string, media int) (observe.Candidate, bool) {
	var q, score int
	var from string
	if s.DB.QueryRow(`SELECT COALESCE(json_extract(f.raw,'$.quality.quality.id'),0), f.custom_format_score, `+observe.FileIndexer+`
		FROM media_file f JOIN media m ON m.id=f.media_id WHERE f.media_id=? AND f.relative_path=?`, mediaID, rel).Scan(&q, &score, &from) != nil {
		return observe.Candidate{}, false
	}
	return s.ranked(kind, media, q, score, from), true
}

func total(c observe.Candidate) int { return c.Result.Score + c.Result.Bonus }

// recommended : meilleur score, ou même score et meilleure qualité.
func (s *Service) recommended(next, cur observe.Candidate) bool {
	return total(next) > total(cur) || total(next) == total(cur) && s.quality(next, cur) > 0
}

// Judge donne le score du téléchargement (bonus compris) et la règle du bouton « Recommandé » face à un fichier en place.
func (s *Service) Judge(id int) (score int, better func(qualityID, total int) bool, ok bool) {
	var kind, indexer string
	var media, qid, sc int
	if s.DB.QueryRow(`SELECT kind, media_src_id, quality_id, score, indexer FROM download WHERE id=?`, id).Scan(&kind, &media, &qid, &sc, &indexer) != nil {
		return 0, nil, false
	}
	next := s.ranked(kind, media, qid, sc, indexer)
	return total(next), func(qualityID, points int) bool {
		r := *next.Result
		r.QualityID, r.Score, r.Bonus = qualityID, points, 0
		return s.recommended(next, observe.Candidate{Result: &r})
	}, true
}

// Gone : le fichier connu de la bibliothèque n'est plus sur le disque. Dossier du média absent (disque non monté) : on
// ne conclut rien.
func Gone(dir, rel string) bool {
	if _, err := os.Stat(dir); err != nil {
		return false
	}
	_, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel)))
	return errors.Is(err, fs.ErrNotExist)
}

// arrival : un téléchargement d'épisodes sur le point d'être importé.
type arrival struct {
	as     observe.Candidate
	pack   bool // aucun numéro d'épisode dans le titre : personne n'a visé cet épisode en particulier
	manual bool // choisi à la main dans la recherche
}

// yields : le fichier en place cur reste, la nouvelle version ne le vaut pas.
//   - Choix manuel : seul le score compte (puis la qualité à égalité), comme « Recommandé » dans « Résoudre » ; un score
//     plus bas ne remplace rien, même si le profil tolère une baisse.
//   - Pack : il doit surclasser le fichier.
//   - Épisode visé : à égalité il passe (REPACK, fichier à refaire), la recherche l'a voulu.
func (s *Service) yields(a arrival, cur observe.Candidate) bool {
	lower := total(a.as) < total(cur)
	switch {
	case a.manual && lower:
		return true
	case s.beats(a.as, cur) || a.manual && s.recommended(a.as, cur):
		return false
	case a.pack:
		return true
	}
	return lower || s.beats(cur, a.as)
}

// heard : le téléchargement noté d'après les pistes audio réelles de la vidéo, quand elles valent moins que son titre.
// Sans cela, un faux MULTi remplacerait un vrai avant que son score soit corrigé.
func (s *Service) heard(rules audioRules, a arrival, formats []int, path string) (arrival, []int) {
	if s.Probe == nil || rules.profile == nil {
		return a, formats
	}
	info, err := s.Probe(path, filepath.Base(path))
	if err != nil || info == nil {
		return a, formats
	}
	next := rules.apply(formats, *info)
	if score := rules.profile.Score(next); score < a.as.Result.Score {
		r := *a.as.Result
		r.Score, a.as.Result = score, &r
		return a, next
	}
	return a, formats
}

// audioRules : ce qu'il faut pour corriger les formats d'un fichier d'après ses pistes.
type audioRules struct {
	profile        *decision.Profile
	id             func(string) int
	french, sansFR bool
	vo             string
}

func newAudioRules(p *decision.Profile, original string, id func(string) int) audioRules {
	r := audioRules{profile: p, id: id, french: original == "French", sansFR: id(fmtSansFR) != 0 && p.Score([]int{id(fmtSansFR)}) != 0}
	// profil d'anime (il note le VOSTFR) : MULTi veut dire français et japonais ; ailleurs, français et une autre langue suffisent
	if original == "Japanese" && p.Score([]int{id(fmtVOSTFR)}) > 0 {
		r.vo = "jpn"
	}
	return r
}

func (r audioRules) apply(formats []int, info mediainfo.Info) []int {
	return vostfr(audioFormats(formats, info, r.french, r.sansFR, r.id, r.vo), formats, info.Subtitles, r.vo, r.id)
}

// seriesAudioRules lit le profil et les formats d'une série ; profile reste nil si le profil est introuvable.
func (s *Service) seriesAudioRules(mediaID int64) audioRules {
	var raw []byte
	var original string
	if s.DB.QueryRow(`SELECT p.raw, COALESCE(json_extract(m.raw,'$.originalLanguage.name'),'') FROM media m
		JOIN quality_profile p ON p.app='sonarr' AND p.src_id=m.quality_profile_id WHERE m.id=?`, mediaID).Scan(&raw, &original) != nil {
		return audioRules{}
	}
	p, err := decision.ParseProfile(raw)
	if err != nil {
		return audioRules{}
	}
	return newAudioRules(p, original, func(name string) (id int) {
		_ = s.DB.QueryRow(`SELECT src_id FROM custom_format WHERE app='sonarr' AND name=?`, name).Scan(&id)
		return id
	})
}

// dropWorse termine un téléchargement dont aucun épisode ne remplace le fichier en place. Choisi à la main et noté
// autrement que ces fichiers (differs), il attend une décision dans « Résoudre » ; sinon il sort de la file.
func (s *Service) dropWorse(id int, a arrival, differs bool, kind string, media int, title string, now time.Time) error {
	if !a.manual || !differs {
		return s.dropKept(id, kind, media, title, now)
	}
	const why = "non importé : les fichiers en place sont meilleurs ; cochez ceux à remplacer quand même"
	if _, err := s.DB.Exec(`UPDATE download SET state='quarantine', detail=? WHERE id=?`, why, id); err != nil {
		return err
	}
	s.event(now, kind, media, "quarantine", title, why)
	s.emit("manual_interaction", kind, media, title, fld("reason", "Raison", why))
	return nil
}
