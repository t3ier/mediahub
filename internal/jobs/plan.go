package jobs

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"mediahub/internal/config"
	"mediahub/internal/fr"
	"mediahub/internal/store"
)

// TaskState : planification d'une tâche. Deux façons de la répéter, toujours aux jours cochés :
//   - Every > 0 : toutes les Every minutes, si besoin seulement entre From et To ;
//   - Every = 0 : aux heures précises de Times.
//
// Les heures sont en minutes depuis minuit, heure française.
type TaskState struct {
	Enabled bool      `json:"active"`
	Every   int       `json:"minutes,omitempty"`
	Days    []int     `json:"jours,omitempty"` // 1 (lundi) à 7 (dimanche) ; vide : tous
	Times   []int     `json:"heures,omitempty"`
	From    int       `json:"de,omitempty"`
	To      int       `json:"a,omitempty"` // From = To : toute la journée ; To < From : la plage passe minuit
	Since   time.Time `json:"depuis,omitzero"`
}

// Days : jours de la semaine, dans l'ordre (1 = lundi).
var Days = []string{"lundi", "mardi", "mercredi", "jeudi", "vendredi", "samedi", "dimanche"}

// MaxTimes : heures précises au plus par jour.
const MaxTimes = 8

func at(h, m int) int { return h*60 + m }

// Clock affiche une heure en minutes depuis minuit : « 06:30 ».
func Clock(m int) string { return fmt.Sprintf("%02d:%02d", m/60, m%60) }

// ParseClock lit « 06:30 » ; faux si ce n'est pas une heure.
func ParseClock(s string) (int, bool) {
	t, err := time.Parse("15:04", strings.TrimSpace(s))
	return at(t.Hour(), t.Minute()), err == nil
}

// taskDefault : planification d'origine. Les heures s'enchaînent : meilleures versions (longue) après minuit, sauvegarde
// avant l'entretien de Plex (2 h à 6 h), dates TMDB puis affiches au réveil, manquants juste après, avec des dates à jour.
// Le soir, une seconde recherche avant l'heure de regarder. Les nouveautés, elles, arrivent par les flux, jour et nuit.
func taskDefault(cfg *config.Config, key string) TaskState {
	s := TaskState{Enabled: true}
	switch key {
	case "feeds":
		s.Every = 30
		if cfg != nil && cfg.Feeds.IntervalMinutes > 0 {
			s.Every = cfg.Feeds.IntervalMinutes
		}
	case "downloads":
		s.Every = 1
	case "missing":
		s.Times = []int{at(7, 0), at(19, 0)}
	case "upgrades-recent":
		s.Times = []int{at(8, 0), at(20, 0)}
	case "upgrades-old":
		s.Days, s.Times = []int{1}, []int{at(0, 30)}
	case "backup":
		s.Times = []int{at(1, 45)}
	case "episodes":
		s.Times = []int{at(6, 15)}
	case "posters":
		s.Times = []int{at(6, 45)}
	case "update":
		s.Every, s.From, s.To = 60, at(8, 0), at(23, 0)
	}
	return s
}

// MinEvery : plus petite fréquence permise, en minutes, pour ménager les indexeurs et GitHub.
func MinEvery(key string) int {
	switch key {
	case "downloads":
		return 1
	case "feeds":
		return 5
	}
	return 15
}

// LoadTask lit la planification d'une tâche : celle enregistrée depuis l'interface, sinon celle d'origine.
func LoadTask(st *store.Store, cfg *config.Config, key string) TaskState {
	if v, ok, _ := st.Setting("task." + key + ".plan"); ok {
		var s TaskState
		if json.Unmarshal([]byte(v), &s) == nil && s.check(key) == nil {
			return s
		}
	}
	s := taskDefault(cfg, key)
	if v, ok, _ := st.Setting("task." + key + ".off"); ok && v == "1" { // désactivée avant la version à jours et heures
		s.Enabled = false
	}
	return s
}

func (s TaskState) check(key string) error {
	for _, d := range s.Days {
		if d < 1 || d > 7 {
			return errors.New("jour inconnu")
		}
	}
	for _, m := range append([]int{s.From, s.To}, s.Times...) {
		if m < 0 || m >= 24*60 {
			return errors.New("heure inconnue")
		}
	}
	if s.Every == 0 {
		if len(s.Times) == 0 {
			return errors.New("choisis au moins une heure")
		}
		if len(s.Times) > MaxTimes {
			return fmt.Errorf("pas plus de %d heures par jour", MaxTimes)
		}
		return nil
	}
	if lo := MinEvery(key); s.Every < lo || s.Every > 24*60 {
		return fmt.Errorf("la fréquence doit être comprise entre %d et 1440 minutes", lo)
	}
	return nil
}

// SaveTask enregistre la planification d'une tâche après validation. Une heure déjà passée aujourd'hui attend son
// prochain tour : enregistrer ne lance rien.
func SaveTask(st *store.Store, key string, s TaskState, now time.Time) error {
	if _, ok := taskByKey(key); !ok {
		return errors.New("tâche inconnue")
	}
	slices.Sort(s.Days)
	slices.Sort(s.Times)
	s.Days, s.Times, s.Since = slices.Compact(s.Days), slices.Compact(s.Times), now.UTC()
	if s.Every > 0 {
		s.Times = nil
	} else {
		s.From, s.To = 0, 0
	}
	if err := s.check(key); err != nil {
		return err
	}
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return st.SetSetting("task."+key+".plan", string(b))
}

// HasDay : la tâche tourne ce jour-là (1 = lundi).
func (s TaskState) HasDay(d int) bool { return len(s.Days) == 0 || slices.Contains(s.Days, d) }

func weekday(t time.Time) int { return (int(t.Weekday())+6)%7 + 1 }

// open : t est dans un jour et une plage permis. Une plage qui passe minuit appartient au jour où elle commence.
func (s TaskState) open(t time.Time) bool {
	t = fr.Local(t)
	m := at(t.Hour(), t.Minute())
	switch {
	case s.From == s.To:
		return s.HasDay(weekday(t))
	case s.From < s.To:
		return s.HasDay(weekday(t)) && m >= s.From && m <= s.To
	case m >= s.From:
		return s.HasDay(weekday(t))
	}
	return m <= s.To && s.HasDay(weekday(t.AddDate(0, 0, -1)))
}

// moments : heures prévues le jour situé à n jours de t.
func (s TaskState) moments(t time.Time, n int) []time.Time {
	t = fr.Local(t)
	d := time.Date(t.Year(), t.Month(), t.Day()+n, 12, 0, 0, 0, t.Location())
	if !s.HasDay(weekday(d)) {
		return nil
	}
	var l []time.Time
	for _, m := range s.Times {
		l = append(l, time.Date(d.Year(), d.Month(), d.Day(), m/60, m%60, 0, 0, d.Location()))
	}
	return l
}

// previous : dernière heure prévue, now compris (zéro : aucune).
func (s TaskState) previous(now time.Time) (p time.Time) {
	for n := 0; n >= -7 && p.IsZero(); n-- {
		for _, m := range s.moments(now, n) {
			if !m.After(now) {
				p = m
			}
		}
	}
	return p
}

// Due : la tâche doit passer maintenant. last est son dernier passage (zéro : jamais).
// Une heure manquée (serveur arrêté) est rattrapée au redémarrage.
func (s TaskState) Due(last, now time.Time) bool {
	if !s.Enabled {
		return false
	}
	if s.Every > 0 { // la demi-minute absorbe le retard du passage à la minute
		return s.open(now) && now.Sub(last) >= time.Duration(s.Every)*time.Minute-30*time.Second
	}
	p := s.previous(now)
	return p.After(last) && p.After(s.Since)
}

// Next : prochain passage prévu après now (zéro : aucun).
func (s TaskState) Next(last, now time.Time) time.Time {
	if !s.Enabled {
		return time.Time{}
	}
	if s.Every == 0 {
		for n := range 9 {
			for _, m := range s.moments(now, n) {
				if m.After(now) {
					return m
				}
			}
		}
		return time.Time{}
	}
	t := last.Add(time.Duration(s.Every) * time.Minute)
	if t.Before(now) {
		t = now
	}
	for end := t.AddDate(0, 0, 9); t.Before(end); t = t.Truncate(time.Minute).Add(time.Minute) {
		if s.open(t) {
			return t
		}
	}
	return time.Time{}
}

// Every décrit la planification en clair.
func Every(s TaskState) string {
	if !s.Enabled {
		return "désactivée"
	}
	days := s.days()
	if s.Every == 0 {
		var h []string
		for _, m := range s.Times {
			h = append(h, Clock(m))
		}
		if days == "" {
			days = "chaque jour"
		}
		return days + " à " + list(h)
	}
	f := EveryLabel(s.Every)
	if days != "" {
		f += ", " + days
	}
	if s.From != s.To {
		f += ", de " + Clock(s.From) + " à " + Clock(s.To)
	}
	return f
}

// EveryLabel : « toutes les 30 minutes », « toutes les 2 heures ».
func EveryLabel(m int) string {
	switch {
	case m == 1:
		return "chaque minute"
	case m == 60:
		return "toutes les heures"
	case m%60 == 0:
		return fmt.Sprintf("toutes les %d heures", m/60)
	}
	return fmt.Sprintf("toutes les %d minutes", m)
}

func (s TaskState) days() string {
	n := len(s.Days)
	if n == 0 || n == 7 {
		return ""
	}
	if n > 2 && s.Days[n-1]-s.Days[0] == n-1 {
		return "du " + Days[s.Days[0]-1] + " au " + Days[s.Days[n-1]-1]
	}
	var l []string
	for _, d := range s.Days {
		l = append(l, "le "+Days[d-1])
	}
	return list(l)
}

func list(l []string) string {
	if len(l) < 2 {
		return strings.Join(l, "")
	}
	return strings.Join(l[:len(l)-1], ", ") + " et " + l[len(l)-1]
}

// LastRun : dernier passage d'une tâche (zéro : jamais). Les tâches quotidiennes ne gardaient autrefois que la date.
func LastRun(st *store.Store, key string) time.Time {
	if v, ok, _ := st.Setting(key + ".last_run"); ok {
		t, _ := time.Parse(time.RFC3339, v)
		return t
	}
	if old := map[string]string{"backup": "backup.last_day", "episodes": "episodes.last_refresh", "posters": "posters.last"}[key]; old != "" {
		v, _, _ := st.Setting(old)
		if t, err := time.ParseInLocation("2006-01-02", v, fr.Local(time.Now()).Location()); err == nil {
			return t.Add(24*time.Hour - time.Second)
		}
	}
	return time.Time{}
}

func (r *Runner) ran(key string, now time.Time) {
	_ = r.Store.SetSetting(key+".last_run", now.UTC().Format(time.RFC3339))
}

// due : la tâche doit passer maintenant, à son heure ou parce qu'on l'a lancée à la main (forced).
func (r *Runner) due(key string, now time.Time) (due, forced bool) {
	if r.forced(key) {
		_ = r.Store.SetSetting(key+".forced_at", now.UTC().Format(time.RFC3339))
		return true, true
	}
	s, last := LoadTask(r.Store, r.Cfg, key), LastRun(r.Store, key)
	if last.IsZero() && s.Enabled { // lancée à la main puis interrompue par un redémarrage : elle reprend sans attendre son heure
		if v, _, _ := r.Store.Setting(key + ".forced_at"); v != "" {
			return true, false
		}
	}
	return s.Due(last, now), false
}

// already : ce qui a été cherché depuis moins longtemps appartient au passage en cours (interrompu par un redémarrage) et
// n'est pas redemandé. À heures précises : depuis l'heure prévue ou le lancement à la main ; sinon la durée every.
func (r *Runner) already(key string, now time.Time, every func(TaskState) time.Duration) time.Duration {
	s := LoadTask(r.Store, r.Cfg, key)
	if s.Every > 0 {
		return every(s)
	}
	start := s.previous(now)
	v, _, _ := r.Store.Setting(key + ".forced_at")
	if t, err := time.Parse(time.RFC3339, v); err == nil && t.After(start) {
		start = t
	}
	return now.Sub(start) + time.Second // les dates gardées sont à la seconde
}
