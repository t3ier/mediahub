package web

import (
	"net/http"
	"strconv"

	"mediahub/internal/notify"
	"mediahub/internal/store"
)

const prefsKey = "notify.prefs"

// LoadPrefs lit les réglages de notification (valeurs par défaut du catalogue si rien n'est enregistré).
func LoadPrefs(st *store.Store) notify.Prefs {
	raw, _, _ := st.Setting(prefsKey)
	return notify.ParsePrefs(raw)
}

type evRow struct {
	Def     notify.EventDef
	Enabled bool
}
type catRow struct {
	Name   string
	Events []evRow
}
type notifData struct {
	Prefs      notify.Prefs
	Cats       []catRow
	Configured bool
}

func (s *Server) notifications(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	p := LoadPrefs(s.Store)
	d := notifData{Prefs: p, Configured: s.Notify.Enabled()}
	for _, cat := range notify.Categories {
		c := catRow{Name: cat}
		for _, e := range notify.Catalog {
			if e.Category != cat {
				continue
			}
			ep := p.Events[e.ID]
			row := evRow{Def: e, Enabled: ep.Enabled}
			c.Events = append(c.Events, row)
		}
		d.Cats = append(d.Cats, c)
	}
	v := view{Title: "Notifications", User: sess.UserName, CSRF: sess.CSRF, Data: d}
	switch r.URL.Query().Get("n") {
	case "saved":
		v.Flash = "Réglages enregistrés."
	case "ok":
		v.Flash = "Notification de test envoyée sur Discord."
	case "ko":
		v.Flash = "Échec de l'envoi du test (voir les journaux)."
	}
	s.render(w, "notifications", http.StatusOK, v)
}

// notificationsEvent : l'interrupteur d'un événement.
func (s *Server) notificationsEvent(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	id := r.PostFormValue("event")
	_, ok := notify.Def(id)
	if !ok {
		http.Error(w, "événement inconnu", http.StatusBadRequest)
		return
	}
	p, f := LoadPrefs(s.Store), r.PostForm
	if p.Events == nil {
		p.Events = map[string]notify.EventPref{}
	}
	ep := p.Events[id]
	ep.Enabled = f.Get("ev."+id+".on") == "1"
	p.Events[id] = ep
	if err := s.Store.SetSetting(prefsKey, p.JSON()); err != nil {
		s.fail(w, err)
		return
	}
	http.Redirect(w, r, "/notifications?n=saved", http.StatusSeeOther)
}

// notificationsGeneral enregistre les heures calmes (popup), sans toucher aux événements.
func (s *Server) notificationsGeneral(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	p, f := LoadPrefs(s.Store), r.PostForm
	hour := func(k string, def int) int {
		n, err := strconv.Atoi(f.Get(k))
		if err != nil || n < 0 || n > 23 {
			return def
		}
		return n
	}
	p.Quiet = notify.Quiet{Enabled: f.Get("quiet") == "1", From: hour("quiet_from", 23), To: hour("quiet_to", 7), AllowErrors: f.Get("quiet_errors") == "1"}
	if err := s.Store.SetSetting(prefsKey, p.JSON()); err != nil {
		s.fail(w, err)
		return
	}
	http.Redirect(w, r, "/notifications?n=saved", http.StatusSeeOther)
}
