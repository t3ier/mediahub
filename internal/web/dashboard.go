package web

import (
	"context"
	"fmt"
	"net/http"
	"slices"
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
	Themes                                   []themeRow
}

// heroRow : la grande image en tête de l'accueil.
type heroRow struct {
	ID                int64
	Title, Image, Sub string
	Href              string
}

type posterRow struct {
	ID            int64
	Title, Poster string
	Add           string // titre absent de la bibliothèque : lien pour l'ajouter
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

// heroes : les films et séries de la bibliothèque sortis le plus récemment (pour une série, son dernier épisode
// diffusé qu'on possède), avec une grande image.
func (s *Server) heroes(ctx context.Context, today string) (out []heroRow) {
	rows, err := s.Store.DB.QueryContext(ctx, `SELECT m.id, m.title, `+fanartSQL+` AS img,
			substr(COALESCE(json_extract(m.raw,'$.digitalRelease'), json_extract(m.raw,'$.physicalRelease'), json_extract(m.raw,'$.inCinemas'), ''),1,10) AS sortie, 0, 0
		FROM media m WHERE m.kind='movie' AND img<>'' AND sortie<>'' AND sortie<=?1 AND EXISTS (SELECT 1 FROM media_file f WHERE f.media_id=m.id)
		UNION ALL
		SELECT m.id, m.title, `+fanartSQL+` AS img, e.air_date AS sortie, e.season, MAX(e.number)
		FROM media m JOIN episode e ON e.media_id=m.id AND e.file_src_id<>0 AND e.season>0 AND e.air_date<>'' AND e.air_date<=?1
			AND e.air_date=(SELECT MAX(x.air_date) FROM episode x WHERE x.media_id=m.id AND x.file_src_id<>0 AND x.season>0 AND x.air_date<=?1)
		WHERE m.kind='series' AND img<>'' GROUP BY m.id
		ORDER BY sortie DESC, 1 LIMIT ?2`, today, heroMax)
	if err != nil {
		return nil
	}
	defer rows.Close()
	for rows.Next() {
		var h heroRow
		var date string
		var season, num int
		if rows.Scan(&h.ID, &h.Title, &h.Image, &date, &season, &num) != nil {
			continue
		}
		if season > 0 {
			h.Sub = fmt.Sprintf("Saison %d, épisode %d, le %s", season, num, fr.ISODate(date))
		} else {
			h.Sub = "Sorti le " + fr.ISODate(date)
		}
		h.Href = "/media/" + strconv.FormatInt(h.ID, 10)
		out = append(out, h)
	}
	return out
}

// themeNames : les genres de la bibliothèque, dans l'ordre et le nom sous lesquels l'accueil les propose.
var themeNames = [][2]string{{"Action", "Action"}, {"Comedy", "Comédies"}, {"Thriller", "Thrillers"}, {"Science Fiction", "Science-fiction"},
	{"Adventure", "Aventure"}, {"Crime", "Policier"}, {"Animation", "Animation"}, {"Fantasy", "Fantastique"}, {"Drama", "Drames"},
	{"War", "Guerre"}, {"History", "Histoire"}, {"Horror", "Horreur"}, {"Romance", "Romance"}, {"Mystery", "Mystère"}, {"Western", "Westerns"}}

type themeRow struct {
	Title string
	Items []posterRow
}

// themeRows : neuf thèmes, qui changent chaque jour (Romance toujours), films et séries mêlés ; un thème trop maigre (moins de 8 titres)
// est passé, et un titre n'apparaît que dans une rangée.
func (s *Server) themeRows(ctx context.Context, day int) (out []themeRow) {
	tmdb, stop := context.WithTimeout(ctx, 4*time.Second) // l'accueil n'attend pas TMDB plus longtemps
	defer stop()
	vus, proposes := map[int64]bool{}, map[string]bool{}
	var order [][2]string
	for i := range themeNames {
		if t := themeNames[(day*3+i)%len(themeNames)]; t[0] != "Romance" {
			order = append(order, t)
		}
	}
	order = slices.Insert(order, 2, [2]string{"Romance", "Romance"})
	for i := 0; i < len(order) && len(out) < 9; i++ {
		t := order[i]
		rows, err := s.Store.DB.QueryContext(ctx, `SELECT m.id, m.title, `+posterSQL+` FROM media m
			WHERE EXISTS (SELECT 1 FROM json_each(m.raw,'$.genres') g WHERE g.value=?) AND EXISTS (SELECT 1 FROM media_file f WHERE f.media_id=m.id)
			ORDER BY (m.id*?)%1009, m.id LIMIT 60`, t[0], day%997+2)
		if err != nil {
			return out
		}
		row := themeRow{Title: t[1]}
		for rows.Next() && len(row.Items) < 18 {
			var p posterRow
			if rows.Scan(&p.ID, &p.Title, &p.Poster) == nil && !vus[p.ID] {
				row.Items = append(row.Items, p)
			}
		}
		rows.Close()
		// ce que la bibliothèque n'a pas encore, pour compléter la rangée
		var news []posterRow
		for _, p := range s.discover(tmdb, t[0], max(6, 14-len(row.Items)), day) {
			if !proposes[p.Add] {
				news = append(news, p)
			}
		}
		if len(row.Items)+len(news) >= 8 {
			for _, p := range row.Items {
				vus[p.ID] = true
			}
			// un titre à ajouter tous les trois, pour qu'on les voie sans faire défiler
			for i, p := range news {
				proposes[p.Add] = true
				row.Items = slices.Insert(row.Items, min(3*i+2, len(row.Items)), p)
			}
			out = append(out, row)
		}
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
	tmdbCtx, stop := context.WithTimeout(ctx, 4*time.Second) // l'accueil n'attend pas TMDB plus longtemps
	defer stop()
	d.Heroes = mixHeroes(s.heroes(ctx, today), s.recommended(tmdbCtx, heroMax/2, day))
	d.Films, d.SeriesRow = s.posterRows(ctx, "movie", day), s.posterRows(ctx, "series", day)
	d.Themes = s.themeRows(ctx, day)
	s.render(w, "dashboard", http.StatusOK, view{Title: "Accueil", User: sess.UserName, CSRF: sess.CSRF, Data: d})
}
