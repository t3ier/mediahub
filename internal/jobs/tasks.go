package jobs

import (
	"context"
	"errors"
	"time"

	"mediahub/internal/backup"
	"mediahub/internal/grab"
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
	if f {
		delete(r.force, key)
		_ = r.Store.SetSetting(WaitingKey(key), "")
	}
	return f
}

// unavailable dit pourquoi une tâche ne peut pas être lancée sur ce serveur ("" si elle le peut).
func (r *Runner) unavailable(key string) string {
	switch key {
	case "feeds":
		if !r.Cfg.Feeds.Enabled {
			return "les flux RSS sont désactivés dans la configuration du serveur"
		}
	case "update":
		if r.Cfg.Update.Repo == "" {
			return "aucun dépôt GitHub configuré"
		}
	case "episodes":
		if k, err := r.Cfg.TMDBKey(); err != nil || k == "" {
			return "la clé TMDB manque"
		}
	case "downloads":
		if svc := r.service(); svc == nil || svc.Mode != grab.ModeLive {
			return "le téléchargement n'est pas actif (automation.mode: live requis)"
		}
	}
	return ""
}

// RunTask lance une tâche tout de suite. Une tâche périodique est notée « en attente » puis confiée à sa propre boucle :
// une recherche n'attend pas la fin de l'entretien. Déjà en cours, elle n'est pas relancée.
func (r *Runner) RunTask(ctx context.Context, key string) error {
	switch key {
	case "backup":
		defer r.busy("backup")()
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
		if why := r.unavailable(key); why != "" {
			return errors.New(why)
		}
		if v, _, _ := r.Store.Setting(key + ".progress"); v != "" {
			return nil
		}
		_ = r.Store.SetSetting(key+".last_run", "")
	}
	r.forceMu.Lock()
	if r.force == nil {
		r.force = map[string]bool{}
	}
	r.force[key] = true
	_ = r.Store.SetSetting(WaitingKey(key), "1")
	r.forceMu.Unlock()
	run := r.follow
	switch key {
	case "missing", "upgrades-recent", "upgrades-old":
		run = r.searches
	case "downloads":
		run = r.tracking
	}
	go run(context.WithoutCancel(ctx))
	return nil
}
