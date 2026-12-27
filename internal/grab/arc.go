package grab

import (
	"mediahub/internal/importer"
	"mediahub/internal/match"
)

// arcNumbering : pour un téléchargement d'arc rangé dans la bonne saison, les fichiers numérotent souvent à partir de
// l'arc (« Sennen Kessen-hen - 48 », « Thousand-Year Blood War S02E01 ») : ces numéros sont traduits dans la saison.
func (s *Service) arcNumbering(in *importer.EpisodeInput, mediaID int64, title string, season int) {
	var raw []byte
	var lib match.Library
	if s.DB.QueryRow(`SELECT raw FROM media WHERE id=?`, mediaID).Scan(&raw) != nil || lib.AddSeries(raw) != nil {
		return
	}
	arc := match.ArcSeason(lib.Series[0].Arcs, title)
	if arc == 0 || arc != season {
		return
	}
	var air []string
	rows, err := s.DB.Query(`SELECT air_date FROM episode WHERE media_id=? AND season=? ORDER BY number`, mediaID, arc)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var d string
		if rows.Scan(&d) == nil {
			air = append(air, d)
		}
	}
	in.Renumber = func(season int, eps, abs []int) (int, []int, bool) {
		nums, ok := match.ArcNumbers(arc, season, eps, abs, air)
		return arc, nums, ok
	}
}
