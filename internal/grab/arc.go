package grab

import (
	"mediahub/internal/importer"
	"mediahub/internal/match"
	"mediahub/internal/parser"
)

// arcNumbering : pour un téléchargement d'arc (ou nommé par le titre d'une saison) rangé dans la bonne saison, les
// fichiers numérotent souvent à partir de l'arc (« Sennen Kessen-hen - 48 », « Thousand-Year Blood War S02E01 ») : ces numéros sont traduits dans la saison.
func (s *Service) arcNumbering(in *importer.EpisodeInput, mediaID int64, title string, season int) {
	var raw []byte
	var lib match.Library
	if s.DB.QueryRow(`SELECT raw FROM media WHERE id=?`, mediaID).Scan(&raw) != nil || lib.AddSeries(raw) != nil {
		return
	}
	series := lib.Series[0]
	air := map[int][]string{} // dates de diffusion de chaque saison, dans l'ordre : lues une fois, avant tout traitement
	rows, err := s.DB.Query(`SELECT season, air_date FROM episode WHERE media_id=? ORDER BY season, number`, mediaID)
	if err != nil {
		return
	}
	for rows.Next() {
		var n int
		var d string
		if rows.Scan(&n, &d) == nil {
			air[n] = append(air[n], d)
		}
	}
	rows.Close()
	// saison que désigne un nom : son arc, ou son titre alternatif propre à une saison (« Titre Rising - 05 »), comme la
	// décision l'a lu
	pick := func(name string, any bool) func(int, []int, []int) (int, []int, bool) {
		arc := match.ArcSeason(series.Arcs, name)
		if info := parser.ParseEpisode(name); arc == 0 && info != nil && info.SeasonNumber <= 1 {
			arc = series.SceneSeason(info.SeriesTitle)
		}
		if arc == 0 || arc != season && !(any && season == 0) {
			return nil
		}
		return func(season int, eps, abs []int) (int, []int, bool) {
			nums, ok := match.ArcNumbers(arc, season, eps, abs, air[arc])
			return arc, nums, ok
		}
	}
	if in.Renumber = pick(title, false); in.Renumber == nil {
		// le nom de la release ne dit rien (« Titre.S03.MULTi ») : chaque fichier est lu sous son propre nom
		in.RenumberName = func(name string) func(int, []int, []int) (int, []int, bool) { return pick(name, true) }
	}
}
