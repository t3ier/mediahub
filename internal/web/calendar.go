package web

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"time"

	"mediahub/internal/fr"
	"mediahub/internal/store"
)

type calEvent struct {
	Date    string // AAAA-MM-JJ
	Label   string // titre de la série ou du film
	Code    string // « S01E02 » (séries)
	Sub     string
	MediaID int64
	Have    bool
	Film    bool
	State   string // present, manquant, avenir
	Poster  string
	Image   string // grande image ; à défaut, l'affiche
}

// calState : fichier présent, manquant (déjà sorti) ou à venir.
func calState(date string, have bool, today string) string {
	switch {
	case have:
		return "present"
	case date > today:
		return "avenir"
	}
	return "manquant"
}

type calDay struct {
	Date    time.Time
	Jour    string // « Jeudi »
	Ecart   string // « Aujourd'hui », « Dans 12 jours »
	Events  []calEvent
	Periode string // intertitre : « Cette semaine », « Août 2027 » ; vide si le jour précédent le porte déjà
	Mois    string // « juil. »
}

var jours = [...]string{"Dimanche", "Lundi", "Mardi", "Mercredi", "Jeudi", "Vendredi", "Samedi"}

// ecartJours dit à quelle distance d'aujourd'hui se trouve une date (dates « AAAA-MM-JJ », comptées en jours pleins).
var moisCourts = []string{"janv.", "févr.", "mars", "avr.", "mai", "juin", "juil.", "août", "sept.", "oct.", "nov.", "déc."}
var moisLongs = []string{"Janvier", "Février", "Mars", "Avril", "Mai", "Juin", "Juillet", "Août", "Septembre", "Octobre", "Novembre", "Décembre"}

// periode : l'intertitre de l'agenda pour une date à venir.
func periode(t time.Time, today string) string {
	now, err := time.ParseInLocation("2006-01-02", today, t.Location())
	if err != nil {
		return ""
	}
	switch n := int(t.Sub(now).Hours()+12) / 24; {
	case n <= 0:
		return "Aujourd'hui"
	case n < 7:
		return "Cette semaine"
	case t.Year() == now.Year() && t.Month() == now.Month():
		return "Ce mois-ci"
	}
	return fmt.Sprintf("%s %d", moisLongs[t.Month()-1], t.Year())
}

func ecartJours(date, today string) string {
	a, err1 := time.Parse("2006-01-02", date)
	b, err2 := time.Parse("2006-01-02", today)
	if err1 != nil || err2 != nil {
		return ""
	}
	switch n := int(a.Sub(b).Hours() / 24); {
	case n == 0:
		return "Aujourd'hui"
	case n == 1:
		return "Demain"
	case n == -1:
		return "Hier"
	case n < 0:
		return fmt.Sprintf("Il y a %d jours", -n)
	default:
		return fmt.Sprintf("Dans %d jours", n)
	}
}

type calData struct {
	Days []calDay
}

func (s *Server) calendarEvents(from, to string) ([]calEvent, error) {
	var out []calEvent
	today := time.Now().In(fr.Paris).Format("2006-01-02")
	rows, err := s.Store.DB.Query(`SELECT m.id, m.title, e.season, e.number, e.title, e.air_date, e.file_src_id<>0,
		COALESCE((SELECT json_extract(j.value,'$.remoteUrl') FROM json_each(m.raw,'$.images') j WHERE json_extract(j.value,'$.coverType')='poster' LIMIT 1),'')
,
		COALESCE((SELECT json_extract(j.value,'$.remoteUrl') FROM json_each(m.raw,'$.images') j WHERE json_extract(j.value,'$.coverType')='fanart' LIMIT 1),'')
		FROM episode e JOIN media m ON m.id=e.media_id WHERE m.monitored=1 AND e.monitored=1 AND e.season>0 AND e.air_date>=? AND e.air_date<=? ORDER BY e.air_date, m.sort_title, e.number`, from, to)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var ev calEvent
		var t, et string
		var se, n int
		if rows.Scan(&ev.MediaID, &t, &se, &n, &et, &ev.Date, &ev.Have, &ev.Poster, &ev.Image) == nil {
			ev.State = calState(ev.Date, ev.Have, today)
			ev.Label, ev.Code = t, fmt.Sprintf("S%02dE%02d", se, n)
			if et == "TBA" { // nom provisoire des bases de séries
				et = "Titre à venir"
			}
			ev.Sub = et
			out = append(out, ev)
		}
	}
	rows.Close()
	mr, err := s.Store.DB.Query(`SELECT m.id, m.title, m.raw, EXISTS(SELECT 1 FROM media_file f WHERE f.media_id=m.id) FROM media m WHERE m.kind='movie' AND m.monitored=1`)
	if err != nil {
		return nil, err
	}
	defer mr.Close()
	for mr.Next() {
		var id int64
		var t, raw string
		var have bool
		if mr.Scan(&id, &t, &raw, &have) != nil {
			continue
		}
		var d struct {
			InCinemas, DigitalRelease, PhysicalRelease string
			Images                                     []struct{ CoverType, RemoteURL string }
		}
		if json.Unmarshal([]byte(raw), &d) != nil {
			continue
		}
		poster, image := "", ""
		for _, im := range d.Images {
			switch {
			case im.CoverType == "poster" && poster == "":
				poster = im.RemoteURL
			case im.CoverType == "fanart" && image == "":
				image = im.RemoteURL
			}
		}
		for _, x := range []struct{ date, what string }{{d.InCinemas, "sortie en salles"}, {d.DigitalRelease, "sortie numérique"}, {d.PhysicalRelease, "sortie physique"}} {
			if len(x.date) >= 10 && x.date[:10] >= from && x.date[:10] <= to {
				out = append(out, calEvent{Date: x.date[:10], Label: t, Sub: x.what, MediaID: id, Have: have, Film: true, State: calState(x.date[:10], have, today), Poster: poster, Image: image})
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Date < out[j].Date })
	return out, nil
}

func (s *Server) calendar(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	today := time.Now().In(fr.Paris).Format("2006-01-02")
	evs, err := s.calendarEvents(today, "9999-12-31") // toutes les sorties annoncées, la plus proche d'abord
	if err != nil {
		s.fail(w, err)
		return
	}
	var d calData
	avant := ""
	for i := 0; i < len(evs); {
		j := i
		for j < len(evs) && evs[j].Date == evs[i].Date {
			j++
		}
		if t, err := time.ParseInLocation("2006-01-02", evs[i].Date, fr.Paris); err == nil {
			jour := calDay{Date: t, Jour: jours[t.Weekday()], Ecart: ecartJours(evs[i].Date, today), Events: evs[i:j], Mois: moisCourts[t.Month()-1]}
			if p := periode(t, today); p != avant {
				jour.Periode, avant = p, p
			}
			d.Days = append(d.Days, jour)
		}
		i = j
	}
	s.render(w, "calendrier", http.StatusOK, calViewOf(sess, d))
}

func calViewOf(sess *store.Session, d calData) view {
	return view{Title: "Agenda", User: sess.UserName, CSRF: sess.CSRF, Data: d}
}
