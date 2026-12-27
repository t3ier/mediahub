package web

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"mediahub/internal/fr"
	"mediahub/internal/store"
)

type dashData struct {
	Movies, Series                           int
	Missing                                  int
	FilmsHave, FilmsTotal, EpsHave, EpsTotal int
	FilmsPct, EpsPct                         int
	Storage                                  []storageGroup
	Next                                     []nextRow
	Heroes                                   []heroRow
	Films, SeriesRow                         []posterRow
}

// heroRow : la grande image en tête de l'accueil.
type heroRow struct {
	ID                int64
	Title, Image, Sub string
}

type posterRow struct {
	ID            int64
	Title, Poster string
}

const posterSQL = `COALESCE((SELECT json_extract(j.value,'$.remoteUrl') FROM json_each(m.raw,'$.images') j WHERE json_extract(j.value,'$.coverType')='poster' LIMIT 1),'')`
const fanartSQL = `COALESCE((SELECT json_extract(j.value,'$.remoteUrl') FROM json_each(m.raw,'$.images') j WHERE json_extract(j.value,'$.coverType')='fanart' LIMIT 1),'')`

// posterRow : une rangée de films ou de séries, dans un ordre qui change chaque jour.
func (s *Server) posterRows(ctx context.Context, kind string, day int) (out []posterRow) {
	rows, err := s.Store.DB.QueryContext(ctx, `SELECT m.id, m.title, `+posterSQL+` FROM media m
		WHERE m.kind=? AND EXISTS (SELECT 1 FROM media_file f WHERE f.media_id=m.id) ORDER BY (m.id*?)%1009, m.id LIMIT 18`, kind, day%997+2)
	if err != nil {
		return nil
	}
	defer rows.Close()
	for rows.Next() {
		var p posterRow
		if rows.Scan(&p.ID, &p.Title, &p.Poster) == nil {
			out = append(out, p)
		}
	}
	return out
}

// heroMax : nombre d'images du carrousel d'accueil.
const heroMax = 6

// heroes : d'abord les prochaines sorties qui ont une grande image (trois au plus), puis des médias de la bibliothèque,
// différents chaque jour. Un média n'apparaît qu'une fois.
func (s *Server) heroes(ctx context.Context, next []nextRow, day int) (out []heroRow) {
	db := s.Store.DB
	vus := map[int64]bool{}
	for _, n := range next {
		if len(out) == heroMax/2 {
			break
		}
		h := heroRow{ID: n.ID, Title: n.Title, Sub: fmt.Sprintf("Saison %d, épisode %d le %s", n.Season, n.Num, n.AirDay)}
		if !vus[n.ID] && db.QueryRowContext(ctx, `SELECT `+fanartSQL+` FROM media m WHERE m.id=?`, n.ID).Scan(&h.Image) == nil && h.Image != "" {
			vus[n.ID], out = true, append(out, h)
		}
	}
	rows, err := db.QueryContext(ctx, `SELECT m.id, m.title, COALESCE(m.year,0), `+fanartSQL+` AS img FROM media m
		WHERE img<>'' AND EXISTS (SELECT 1 FROM media_file f WHERE f.media_id=m.id) ORDER BY (m.id*?)%1009, m.id LIMIT ?`, day%997+2, heroMax*2)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() && len(out) < heroMax {
		var h heroRow
		var year int
		if rows.Scan(&h.ID, &h.Title, &year, &h.Image) != nil || vus[h.ID] {
			continue
		}
		if year > 0 {
			h.Sub = strconv.Itoa(year)
		}
		vus[h.ID], out = true, append(out, h)
	}
	return out
}

type nextRow struct {
	ID            int64
	Title, AirDay string
	Season, Num   int
	Poster        string
	Last          int // dernier épisode du même jour (0 : un seul)
	More          int // autres épisodes à venir de la même série
}

// eventStyle : icône et couleur de chaque type d'événement de l'historique.
var eventStyle = map[string][2]string{
	"grabbed": {"telecharger", "info"}, "imported": {"importe", "ok"}, "quarantine": {"attention", "warn"},
	"blocklisted": {"bloque", "err"}, "download_failed": {"erreur", "err"}, "grab_failed": {"erreur", "err"}, "duplicate_skipped": {"ok", "ok"},
	"dry_run_grab": {"telecharger", ""}, "dry_run_import": {"importe", ""}, "seed_done": {"ok", "ok"}, "removed": {"bloque", ""},
}

func pct(a, b int) int {
	if b == 0 {
		return 0
	}
	return 100 * a / b
}

func (s *Server) dashboard(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	var d dashData
	db := s.Store.DB
	ctx := r.Context()
	_ = db.QueryRowContext(ctx, `SELECT
		COALESCE(SUM(kind='movie'),0), COALESCE(SUM(kind='series'),0) FROM media`).
		Scan(&d.Movies, &d.Series)
	today := time.Now().In(fr.Paris).Format("2006-01-02")
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(file_src_id<>0),0) FROM episode e JOIN media m ON m.id=e.media_id
		WHERE m.monitored=1 AND e.monitored=1 AND e.season>0 AND e.air_date<>'' AND e.air_date<=?`, today).Scan(&d.EpsTotal, &d.EpsHave)
	_ = db.QueryRowContext(ctx, `SELECT COUNT(*), COALESCE(SUM(EXISTS(SELECT 1 FROM media_file f WHERE f.media_id=m.id)),0) FROM media m WHERE m.kind='movie' AND m.monitored=1`).Scan(&d.FilmsTotal, &d.FilmsHave)
	d.Missing = (d.EpsTotal - d.EpsHave) + (d.FilmsTotal - d.FilmsHave) // épisodes et films, comme l'onglet Manquants
	d.FilmsPct, d.EpsPct = pct(d.FilmsHave, d.FilmsTotal), pct(d.EpsHave, d.EpsTotal)
	d.Storage = s.storageGroups()
	if rows, err := db.QueryContext(ctx, `SELECT m.id, m.title, e.season, e.number, e.air_date,
		COALESCE((SELECT json_extract(j.value,'$.remoteUrl') FROM json_each(m.raw,'$.images') j WHERE json_extract(j.value,'$.coverType')='poster' LIMIT 1),'')
		FROM episode e JOIN media m ON m.id=e.media_id
		WHERE m.monitored=1 AND e.monitored=1 AND e.season>0 AND e.air_date>? ORDER BY e.air_date, m.sort_title, e.season, e.number LIMIT 200`, today); err == nil {
		at := map[int64]int{}
		for rows.Next() {
			var n nextRow
			if rows.Scan(&n.ID, &n.Title, &n.Season, &n.Num, &n.AirDay, &n.Poster) == nil {
				n.AirDay = fr.ISODate(n.AirDay)
				// une ligne par série : sa prochaine date (plusieurs épisodes le même jour regroupés), puis le nombre des suivants
				i, seen := at[n.ID]
				switch {
				case !seen && len(d.Next) < 12:
					at[n.ID] = len(d.Next)
					d.Next = append(d.Next, n)
				case seen && d.Next[i].Season == n.Season && d.Next[i].AirDay == n.AirDay:
					d.Next[i].Last = n.Num
				case seen:
					d.Next[i].More++
				}
			}
		}
		rows.Close()
	}
	day := time.Now().In(fr.Paris).YearDay()
	d.Heroes = s.heroes(ctx, d.Next, day)
	d.Films, d.SeriesRow = s.posterRows(ctx, "movie", day), s.posterRows(ctx, "series", day)
	s.render(w, "dashboard", http.StatusOK, view{Title: "Accueil", User: sess.UserName, CSRF: sess.CSRF, Data: d})
}
