package jobs

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"mediahub/internal/backup"
	"mediahub/internal/config"
	"mediahub/internal/store"
)

// Task décrit une tâche planifiée affichée dans l'interface. Unit : « minutes » (tâche répétée toutes les N minutes)
// ou « heure » (tâche quotidienne, lancée à partir de l'heure N). Job = nom dans job_run (dernier passage).
type Task struct{ Key, Label, Job, Unit string }

// Tasks : tâches connues.
var Tasks = []Task{
	{"feeds", "Lecture des flux RSS", "feeds", "minutes"},
	{"downloads", "Suivi des téléchargements", "downloads", "minutes"},
	{"missing", "Recherche des éléments manquants", "missing", "minutes"},
	{"upgrades-recent", "Meilleures versions : films et épisodes sortis depuis moins d'un mois", "upgrades-recent", "minutes"},
	{"upgrades-old", "Meilleures versions : films et épisodes sortis depuis plus d'un mois", "upgrades-old", "jours"},
	{"backup", "Sauvegarde de la base", "backup", "heure"},
	{"episodes", "Actualisation des épisodes (TMDB)", "episodes", "heure"},
	{"posters", "Affiches en cache (téléchargement et nettoyage)", "posters", "heure"},
	{"update", "Recherche de mise à jour", "update", "minutes"},
}

// TaskState : réglage d'une tâche. Value : minutes entre deux passages, ou heure de la journée (0 à 23).
type TaskState struct {
	Enabled bool
	Value   int
}

func taskByKey(key string) (Task, bool) {
	for _, t := range Tasks {
		if t.Key == key {
			return t, true
		}
	}
	return Task{}, false
}

// taskDefault : valeur d'origine (fichier de configuration du serveur ou valeur fixe).
func taskDefault(cfg *config.Config, key string) int {
	switch key {
	case "feeds":
		if cfg.Feeds.IntervalMinutes > 0 {
			return cfg.Feeds.IntervalMinutes
		}
		return 15
	case "downloads":
		return 1
	case "missing":
		return 60
	case "upgrades-recent":
		return 180
	case "upgrades-old":
		return 7
	case "backup":
		if cfg.Backup.Hour != nil {
			return *cfg.Backup.Hour
		}
	case "episodes":
		return 4
	case "update":
		return 60
	}
	return 0
}

// LoadTask lit le réglage d'une tâche : celui enregistré depuis l'interface, sinon la valeur d'origine.
func LoadTask(st *store.Store, cfg *config.Config, key string) TaskState {
	s := TaskState{Enabled: true, Value: taskDefault(cfg, key)}
	if v, ok, _ := st.Setting("task." + key + ".off"); ok && v == "1" {
		s.Enabled = false
	}
	if v, ok, _ := st.Setting("task." + key + ".value"); ok {
		if n, err := strconv.Atoi(v); err == nil {
			s.Value = n
		}
	}
	return s
}

// SaveTask enregistre le réglage d'une tâche après validation.
func SaveTask(st *store.Store, key string, s TaskState) error {
	t, ok := taskByKey(key)
	if !ok {
		return errors.New("tâche inconnue")
	}
	switch t.Unit {
	case "minutes":
		lo := 1
		if key == "feeds" {
			lo = 5 // ménager les indexeurs
		}
		if key == "missing" || key == "upgrades-recent" || key == "update" {
			lo = 15
		}
		if s.Value < lo || s.Value > 1440 {
			return fmt.Errorf("la fréquence doit être comprise entre %d et 1440 minutes", lo)
		}
	case "jours":
		if s.Value < 1 || s.Value > 60 {
			return errors.New("la fréquence doit être comprise entre 1 et 60 jours")
		}
	default:
		if s.Value < 0 || s.Value > 23 {
			return errors.New("l'heure doit être comprise entre 0 et 23")
		}
	}
	off := "0"
	if !s.Enabled {
		off = "1"
	}
	if err := st.SetSetting("task."+key+".off", off); err != nil {
		return err
	}
	return st.SetSetting("task."+key+".value", strconv.Itoa(s.Value))
}

// Every décrit la fréquence d'une tâche en clair.
func Every(t Task, s TaskState) string {
	if !s.Enabled {
		return "désactivée"
	}
	if t.Unit == "jours" {
		if s.Value == 1 {
			return "chaque jour"
		}
		return fmt.Sprintf("tous les %d jours", s.Value)
	}
	if t.Unit == "minutes" {
		switch {
		case s.Value <= 1:
			return "chaque minute"
		case s.Value%60 == 0 && s.Value/60 == 1:
			return "toutes les heures"
		case s.Value%60 == 0:
			return fmt.Sprintf("toutes les %d heures", s.Value/60)
		}
		return fmt.Sprintf("toutes les %d minutes", s.Value)
	}
	return fmt.Sprintf("chaque jour, à partir de %d h", s.Value)
}

func (r *Runner) task(key string) TaskState { return LoadTask(r.Store, r.Cfg, key) }

// forced : la tâche a été lancée à la main (elle passe même désactivée ou hors horaire). La demande est consommée.
func (r *Runner) forced(key string) bool {
	r.forceMu.Lock()
	defer r.forceMu.Unlock()
	f := r.force[key]
	delete(r.force, key)
	return f
}

// RunTask lance une tâche tout de suite. Les tâches périodiques sont remises « dues » puis exécutées par Tick.
func (r *Runner) RunTask(ctx context.Context, key string) error {
	switch key {
	case "feeds":
		_ = r.Store.SetSetting("feeds.last_run", "")
	case "episodes":
		_ = r.Store.SetSetting("episodes.last_refresh", "")
	case "posters":
		_ = r.Store.SetSetting("posters.last", "")
	case "missing":
		_ = r.Store.SetSetting("missing.last_run", "")
	case "backup":
		path, err := backup.Run(r.Store.DB, r.Cfg.Backup.Dir, r.Cfg.Backup.Keep, time.Now())
		if err != nil {
			_ = r.Store.RecordJob("backup", false, err.Error())
			return err
		}
		_ = r.Store.RecordJob("backup", true, path)
		return nil
	case "update":
		_ = r.Store.SetSetting("update.last_run", "")
	case "upgrades-recent", "upgrades-old":
		_ = r.Store.SetSetting(key+".last_run", "")
	case "downloads":
	default:
		return fmt.Errorf("tâche inconnue")
	}
	r.forceMu.Lock()
	if r.force == nil {
		r.force = map[string]bool{}
	}
	r.force[key] = true
	r.forceMu.Unlock()
	go r.Tick(context.WithoutCancel(ctx))
	return nil
}
