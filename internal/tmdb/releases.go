package tmdb

import (
	"context"
	"database/sql"
)

// RefreshReleases relit les dates de sortie des films surveillés qui n'en ont aucune ou n'ont pas encore de fichier :
// elles sont souvent annoncées, ou déplacées, après l'ajout. Renvoie le nombre de films mis à jour.
func RefreshReleases(ctx context.Context, db *sql.DB, c *Client) (updated, errs int, err error) {
	rows, err := db.QueryContext(ctx, `SELECT m.id, m.tmdb_id FROM media m WHERE m.kind='movie' AND m.monitored=1 AND m.tmdb_id>0 AND (
		NOT EXISTS (SELECT 1 FROM media_file f WHERE f.media_id=m.id)
		OR COALESCE(json_extract(m.raw,'$.inCinemas'), json_extract(m.raw,'$.digitalRelease'), json_extract(m.raw,'$.physicalRelease'), '')='')`)
	if err != nil {
		return 0, 0, err
	}
	type film struct {
		id   int64
		tmdb int
	}
	var films []film
	for rows.Next() {
		var f film
		if rows.Scan(&f.id, &f.tmdb) == nil {
			films = append(films, f)
		}
	}
	rows.Close() // la base n'a qu'une connexion
	for _, f := range films {
		if ctx.Err() != nil {
			return updated, errs, ctx.Err()
		}
		d, err := c.Details(ctx, "movie", f.tmdb)
		if err != nil {
			errs++
			continue
		}
		changed := false
		for field, date := range map[string]string{"$.inCinemas": d.InCinemas, "$.digitalRelease": d.Digital, "$.physicalRelease": d.Physical} {
			if date == "" { // TMDB ne sait pas : on garde ce qu'on a
				continue
			}
			res, err := db.ExecContext(ctx, `UPDATE media SET raw=json_set(raw, ?, ?) WHERE id=? AND substr(COALESCE(json_extract(raw, ?), ''), 1, 10)<>?`,
				field, date+"T00:00:00Z", f.id, field, date)
			if err != nil {
				return updated, errs, err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				changed = true
			}
		}
		if changed {
			updated++
		}
	}
	return updated, errs, nil
}
