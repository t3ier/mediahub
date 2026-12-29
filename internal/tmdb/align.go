package tmdb

// Alignement par les dates de diffusion, pour les séries que TMDB ne découpe pas comme la bibliothèque (saisons
// passées d'une autre longueur, numérotation continue…). Seule la saison en cours compte : si ses dates concordent
// avec celles d'une saison TMDB, les épisodes qui suivent sont ajoutés.

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

type ep struct {
	season, number int
	air            string
}

func lowest(sd *seasonDetails) (n int) {
	for _, e := range sd.Episodes {
		if n == 0 || e.Number < n {
			n = e.Number
		}
	}
	return n
}

// longBreak : plus de quatre mois séparent les deux diffusions.
func longBreak(a, b string) bool {
	x, err1 := time.Parse("2006-01-02", a)
	y, err2 := time.Parse("2006-01-02", b)
	return err1 == nil && err2 == nil && y.Sub(x) > 120*24*time.Hour
}

// sameDay : mêmes dates à un jour près (fuseau du diffuseur).
func sameDay(a, b string) bool {
	x, err1 := time.Parse("2006-01-02", a)
	y, err2 := time.Parse("2006-01-02", b)
	d := x.Sub(y)
	return err1 == nil && err2 == nil && d >= -24*time.Hour && d <= 24*time.Hour
}

func distinct(m map[int]string) int {
	seen := map[string]bool{}
	for _, d := range m {
		seen[d] = true
	}
	return len(seen)
}

// matches : nos épisodes datés (ours, numéro → date) se retrouvent-ils dans la saison TMDB sd, décalés de k ?
// Aucune date ne doit contredire, et un épisode déjà diffusé chez nous doit exister chez TMDB.
func matches(ours map[int]string, sd *seasonDetails, k int, today string) (dates int, ok bool) {
	theirs := map[int]string{}
	for _, e := range sd.Episodes {
		theirs[e.Number] = e.AirDate
	}
	seen := map[string]bool{}
	for n, air := range ours {
		t, found := theirs[n+k]
		switch {
		case found && t != "" && !sameDay(air, t):
			return 0, false
		case found && t != "":
			seen[air] = true
		case !found && air <= today:
			return 0, false
		}
	}
	return len(seen), len(seen) > 0
}

// alignByDates ajoute les épisodes qui suivent la saison en cours. ok : false quand aucune saison TMDB ne concorde.
func alignByDates(ctx context.Context, db *sql.DB, c *Client, mediaID int64, tmdbID, monitored int, tv tvDetails) (added int, ok bool, err error) {
	rows, err := db.QueryContext(ctx, `SELECT season, number, air_date FROM episode WHERE media_id=? AND season>=1`, mediaID)
	if err != nil {
		return 0, false, err
	}
	var all []ep
	ref, lastDate := 0, ""
	for rows.Next() {
		var e ep
		if rows.Scan(&e.season, &e.number, &e.air) == nil {
			all = append(all, e)
			if e.air != "" {
				ref, lastDate = max(ref, e.season), max(lastDate, e.air)
			}
		}
	}
	rows.Close()
	ours, known, first := map[int]string{}, map[[2]int]bool{}, 0
	announced, lastNumber := false, 0 // saison suivante annoncée sans date ; dernier numéro de la saison en cours
	for _, e := range all {
		if e.season == ref+1 {
			announced = true
		}
		if e.season == ref {
			lastNumber = max(lastNumber, e.number)
		}
		known[[2]int{e.season, e.number}] = true
		if e.season == ref && e.air != "" {
			ours[e.number] = e.air
			if first == 0 || e.number < first {
				first = e.number
			}
		}
	}
	if len(ours) == 0 {
		return 0, false, nil
	}
	season := func(n int) (*seasonDetails, error) {
		var sd seasonDetails
		return &sd, c.get(ctx, fmt.Sprintf("/tv/%d/season/%d", tmdbID, n), &sd)
	}
	// saisons TMDB à essayer : la même d'abord, puis les autres de la plus récente à la plus ancienne
	var order []int
	maxTmdb := 0
	for _, s := range tv.Seasons {
		maxTmdb = max(maxTmdb, s.SeasonNumber)
		if s.SeasonNumber == ref {
			order = append(order, ref)
		}
	}
	for i := len(tv.Seasons) - 1; i >= 0; i-- {
		if n := tv.Seasons[i].SeasonNumber; n >= 1 && n != ref {
			order = append(order, n)
		}
	}
	today := time.Now().Format("2006-01-02")
	match, shift := 0, 0
	for _, t := range order {
		sd, err := season(t)
		if err != nil {
			return 0, false, err
		}
		if _, good := matches(ours, sd, 0, today); good && t == ref {
			match, shift = t, 0
			break
		}
		// numérotation décalée : trois dates différentes, ou toutes les nôtres quand la saison débute
		for _, e := range sd.Episodes {
			if !sameDay(e.AirDate, ours[first]) {
				continue
			}
			if n, good := matches(ours, sd, e.Number-first, today); good && n >= min(3, distinct(ours)) {
				match, shift = t, e.Number-first
				break
			}
		}
		if match != 0 {
			break
		}
	}
	if match == 0 {
		return 0, false, nil
	}
	var seasons []*seasonDetails
	for t := match; t <= maxTmdb; t++ {
		sd, err := season(t)
		if err != nil {
			return 0, false, err
		}
		seasons = append(seasons, sd)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, false, err
	}
	defer tx.Rollback()
	var maxAbs int
	_ = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(absolute),0) FROM episode WHERE media_id=? AND season>0`, mediaID).Scan(&maxAbs)
	// TMDB prolonge parfois la saison précédente là où la bibliothèque en a annoncé une nouvelle : après une longue
	// pause, la suite va dans celle-ci, à partir de 1.
	next := 0 // numéro TMDB qui devient l'épisode 1 de la saison annoncée
	for i, sd := range seasons {
		low := lowest(sd)
		for _, e := range sd.Episodes {
			mine, number := ref+i, e.Number
			if i == 0 {
				number -= shift
			} else if shift != 0 && low > 1 {
				number -= low - 1 // TMDB numérote en continu : la nouvelle saison repart à 1 chez nous
			}
			if number < 1 || (e.AirDate != "" && e.AirDate <= lastDate) || (e.AirDate == "" && i == 0 && (announced || number <= lastNumber)) {
				continue // déjà dans la bibliothèque, peut-être sous un autre numéro
			}
			if i == 0 && announced {
				if next == 0 && longBreak(lastDate, e.AirDate) {
					next = e.Number
				}
				if next != 0 {
					mine, number = ref+1, e.Number-next+1
				}
			}
			if known[[2]int{mine, number}] {
				if err := fillDate(ctx, tx, mediaID, mine, number, e.Name, e.AirDate); err != nil {
					return 0, false, err
				}
				continue
			}
			abs := 0
			if maxAbs > 0 {
				maxAbs++
				abs = maxAbs
			}
			if _, err := tx.ExecContext(ctx, `INSERT INTO episode(media_id,src_id,season,number,title,air_date,monitored,runtime,absolute) VALUES(?,?,?,?,?,?,?,?,?)`,
				mediaID, -e.ID, mine, number, e.Name, e.AirDate, monitored, e.Runtime, abs); err != nil {
				return 0, false, err
			}
			added++
		}
	}
	return added, true, tx.Commit()
}

// fillDate complète un épisode annoncé sans date (rien d'autre n'est jamais modifié).
func fillDate(ctx context.Context, tx *sql.Tx, mediaID int64, season, number int, title, air string) error {
	if air == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, `UPDATE episode SET air_date=?, title=? WHERE media_id=? AND season=? AND number=? AND (air_date='' OR air_date>date('now'))`, air, title, mediaID, season, number)
	return err
}
