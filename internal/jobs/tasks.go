package jobs

import (
	"context"
	"errors"
	"time"

	"mediahub/internal/backup"
)

// Task décrit une tâche planifiée affichée dans l'interface. Job = nom dans job_run (dernier passage).
type Task struct{ Key, Label, Job string }

// Tasks : tâches connues.
var Tasks = []Task{
	{"feeds", "Lecture des flux RSS", "feeds"},
	{"downloads", "Suivi des téléchargements", "downloads"},
	{"missing", "Recherche des éléments manquants", "missing"},
	{"upgrades-recent", "Meilleures versions : films et épisodes sortis depuis moins d'un mois", "upgrades-recent"},
	{"upgrades-old", "Meilleures versions : films et épisodes sortis depuis plus d'un mois", "upgrades-old"},
	{"backup", "Sauvegarde de la base", "backup"},
	{"episodes", "Actualisation des épisodes (TMDB)", "episodes"},
	{"posters", "Affiches en cache (téléchargement et nettoyage)", "posters"},
	{"update", "Recherche de mise à jour", "update"},
}

func taskByKey(key string) (Task, bool) {
	for _, t := range Tasks {
		if t.Key == key {
			return t, true
		}
	}
	return Task{}, false
}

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
	case "backup":
		path, err := backup.Run(r.Store.DB, r.Cfg.Backup.Dir, r.Cfg.Backup.Keep, time.Now())
		if err != nil {
			_ = r.Store.RecordJob("backup", false, err.Error())
			return err
		}
		_ = r.Store.RecordJob("backup", true, path)
		return nil
	default:
		if _, ok := taskByKey(key); !ok {
			return errors.New("tâche inconnue")
		}
		_ = r.Store.SetSetting(key+".last_run", "")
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
