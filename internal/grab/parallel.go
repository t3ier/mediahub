package grab

import (
	"encoding/json"
	"time"

	"mediahub/internal/decide"
	"mediahub/internal/observe"
)

// Plusieurs téléchargements d'un même film ou épisode tournent en parallèle quand chacun est meilleur que les
// précédents ; seul le meilleur est gardé dans la bibliothèque.

const live = `state IN ('grabbed','downloading','completed','quarantine')`

// noSource : détail d'un téléchargement resté à 0 % sans aucune source. Il continue, mais n'empêche plus d'en prendre un autre.
const noSource = "aucune source depuis 24 h : une autre release peut être prise"

const noSourceAfter = 24 * time.Hour

type liveDL struct {
	season       int
	eps, seasons []int
	as           observe.Candidate // qualité et score, pour la comparaison
}

func (d liveDL) covers(season, number int) bool {
	if len(d.seasons) > 0 {
		return contains(d.seasons, season)
	}
	return d.season == season && (len(d.eps) == 0 || contains(d.eps, number))
}

// ranked : un candidat réduit à ce que better et beats comparent, bonus de son indexeur compris.
func (s *Service) ranked(kind string, media, qualityID, score int, indexer string) observe.Candidate {
	var profile int
	_ = s.DB.QueryRow(`SELECT COALESCE(json_extract(raw,'$.qualityProfileId'),0) FROM media WHERE kind=? AND src_id=?`, kind, media).Scan(&profile)
	return observe.Candidate{Result: &decide.Result{Kind: kind, MediaID: media, ProfileID: profile, QualityID: qualityID, Score: score, Bonus: observe.Bonuses(s.DB)[indexer]}}
}

// overlap : tout ce que ce candidat apporte est déjà en cours de téléchargement, en au moins aussi bon.
func (s *Service) overlap(c observe.Candidate) string {
	kind, media := c.Result.Kind, c.Result.MediaID
	rows, err := s.DB.Query(`SELECT COALESCE(season,0), episodes, seasons, quality_id, score, indexer FROM download WHERE kind=? AND media_src_id=? AND `+live+`
		AND NOT (state='grabbed' AND detail=? AND title<>?)`, kind, media, noSource, c.Item.Title)
	if err != nil {
		return "téléchargements en cours illisibles"
	}
	var all []liveDL
	for rows.Next() {
		var d liveDL
		var eps, seasons, indexer string
		var qid, score int
		if rows.Scan(&d.season, &eps, &seasons, &qid, &score, &indexer) == nil {
			_ = json.Unmarshal([]byte(eps), &d.eps)
			_ = json.Unmarshal([]byte(seasons), &d.seasons)
			d.as.Result, d.as.Item.Indexer = &decide.Result{QualityID: qid, Score: score}, indexer
			all = append(all, d)
		}
	}
	rows.Close()
	if len(all) == 0 {
		return ""
	}
	for i, d := range all { // le profil se lit une fois la requête fermée : la base n'a qu'une connexion
		all[i].as = s.ranked(kind, media, d.as.Result.QualityID, d.as.Result.Score, d.as.Item.Indexer)
	}
	const why = "un téléchargement au moins aussi bon est déjà en cours"
	if kind == "movie" {
		for _, d := range all {
			if !s.improves(c, d.as) {
				return why
			}
		}
		return ""
	}
	wanted := s.candidateEpisodes(c)
	for _, e := range wanted {
		covered := false
		for _, d := range all {
			covered = covered || d.covers(e[0], e[1]) && !s.improves(c, d.as)
		}
		if !covered {
			return "" // au moins un épisode y gagne
		}
	}
	return why
}

// candidateEpisodes : les épisodes (saison, numéro) que le candidat apporte. Pour un pack, ceux qui n'ont pas encore
// de fichier ; s'il n'en manque aucun, tous.
func (s *Service) candidateEpisodes(c observe.Candidate) (out [][2]int) {
	seasons := c.Result.Seasons
	if len(seasons) == 0 {
		for _, n := range c.Result.Episodes {
			out = append(out, [2]int{c.Result.Season, n})
		}
		if len(out) > 0 {
			return out
		}
		seasons = []int{c.Result.Season}
	}
	var missing [][2]int
	for _, season := range seasons {
		rows, err := s.DB.Query(`SELECT number, file_src_id FROM episode WHERE media_id=(SELECT id FROM media WHERE kind='series' AND src_id=?)
			AND season=? AND monitored=1 AND (air_date='' OR air_date<=date('now'))`, c.Result.MediaID, season)
		if err != nil {
			continue
		}
		found := false
		for rows.Next() {
			var n int
			var file int64
			if rows.Scan(&n, &file) == nil {
				found = true
				out = append(out, [2]int{season, n})
				if file == 0 {
					missing = append(missing, [2]int{season, n})
				}
			}
		}
		rows.Close()
		if !found { // saison inconnue : traitée comme un tout
			missing = append(missing, [2]int{season, 0})
			out = append(out, [2]int{season, 0})
		}
	}
	if len(missing) > 0 {
		return missing
	}
	return out
}

// superseded : le fichier en place vient du téléchargement other, strictement meilleur que id et importé après que
// id a été lancé. Un choix fait ensuite à la main (id lancé après l'import de other) reste donc respecté.
func (s *Service) superseded(id, other int, kind string, media int) bool {
	var q1, s1, q2, s2 int
	var i1, i2 string
	if other == id || s.DB.QueryRow(`SELECT a.quality_id, a.score, a.indexer, b.quality_id, b.score, b.indexer FROM download a, download b
		WHERE a.id=? AND b.id=? AND a.imported_at<>'' AND a.imported_at>=b.grabbed_at`, other, id).Scan(&q1, &s1, &i1, &q2, &s2, &i2) != nil {
		return false
	}
	return s.beats(s.ranked(kind, media, q1, s1, i1), s.ranked(kind, media, q2, s2, i2))
}

// replacesFile : le téléchargement surclasse le fichier de la bibliothèque à ce chemin.
func (s *Service) replacesFile(mediaID int64, rel, kind string, media, qualityID, score int, indexer string) bool {
	var q, sc int
	var from string
	if s.DB.QueryRow(`SELECT COALESCE(json_extract(f.raw,'$.quality.quality.id'),0), f.custom_format_score, `+observe.FileIndexer+`
		FROM media_file f JOIN media m ON m.id=f.media_id WHERE f.media_id=? AND f.relative_path=?`, mediaID, rel).Scan(&q, &sc, &from) != nil {
		return false
	}
	return s.beats(s.ranked(kind, media, qualityID, score, indexer), s.ranked(kind, media, q, sc, from))
}

// dropKept termine un téléchargement qui n'apporte rien : suivi comme importé, le torrent finit son partage.
func (s *Service) dropKept(id int, kind string, media int, title string, now time.Time) error {
	const why = "non importé : un fichier au moins aussi bon est déjà en place"
	if _, err := s.DB.Exec(`UPDATE download SET state='imported', imported_at=?, detail=? WHERE id=?`, now.UTC().Format(time.RFC3339), why, id); err != nil {
		return err
	}
	s.event(now, kind, media, "duplicate_skipped", title, why)
	return nil
}

// dropSuperseded sort le téléchargement de la file sans rien importer. Il reste suivi comme importé : le torrent finit
// son partage, puis est retiré avec ses fichiers à la durée de l'indexeur.
func (s *Service) dropSuperseded(id int, kind string, media int, title string, now time.Time) error {
	const why = "non importé : un meilleur fichier est déjà en place"
	if _, err := s.DB.Exec(`UPDATE download SET state='imported', imported_at=?, detail=? WHERE id=?`, now.UTC().Format(time.RFC3339), why, id); err != nil {
		return err
	}
	s.event(now, kind, media, "duplicate_skipped", title, why)
	return nil
}
