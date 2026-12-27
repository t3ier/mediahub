package jobs

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"mediahub/internal/addmedia"
	"mediahub/internal/config"
	"mediahub/internal/grab"
	"mediahub/internal/importer"
	"mediahub/internal/store"
)

// AutoSearchKey : réglage « Rechercher automatiquement les éléments suivis de la bibliothèque » (case des Réglages).
// Absent ou différent de « 1 » : mediahub ne télécharge rien de lui-même (ni nouveautés des flux RSS, ni manquants).
const AutoSearchKey = "search.auto"

// missingBatch : nombre de cibles (film ou saison) cherchées par passage automatique, pour ménager les indexeurs.
const missingBatch = 20

// AutoSearchOn indique si la recherche automatique est cochée.
func AutoSearchOn(st *store.Store) bool {
	v, ok, _ := st.Setting(AutoSearchKey)
	return ok && v == "1"
}

// LibraryProblem dit pourquoi rien ne doit être téléchargé pour l'instant ("" si le disque de la bibliothèque est là).
// Sans ce contrôle, un disque absent laisserait qBittorrent écrire dans le point de montage vide, donc sur le disque système.
func LibraryProblem(cfg *config.Config) string {
	root := cfg.Automation.LibraryRoot
	if cfg.Automation.Mode != grab.ModeLive || root == "" {
		return ""
	}
	if !cfg.Automation.LibraryNoMount && !importer.Mounted(root) {
		return "le disque de la bibliothèque (" + root + ") n'est pas monté"
	}
	if pb := importer.VolumeProblem(root); pb != "" {
		return pb + " (" + root + ")"
	}
	return ""
}

// ensureRoots crée les dossiers racines absents d'un disque de bibliothèque fraîchement monté (disque neuf, vide).
func (r *Runner) ensureRoots(now time.Time) {
	a := r.Cfg.Automation
	if a.ImportMode != grab.ModeLive || now.Sub(r.lastRoots) < 5*time.Minute || LibraryProblem(r.Cfg) != "" || (!a.LibraryNoMount && !importer.Mounted(a.LibraryRoot)) {
		return
	}
	r.lastRoots = now
	prefix := strings.TrimRight(a.LibraryRoot, "/") + "/"
	for _, p := range addmedia.Roots(r.Store.DB) {
		if !strings.HasPrefix(p, prefix) {
			continue
		}
		if _, err := os.Stat(p); os.IsNotExist(err) {
			if err := os.MkdirAll(p, 0o775); err != nil {
				r.Log.Warn("création du dossier racine", "dossier", p, "err", err)
			} else {
				r.Log.Info("dossier racine créé", "dossier", p)
			}
		}
	}
}

// autoMissing lance la recherche des éléments manquants à l'intervalle de la tâche « missing », si la recherche
// automatique est cochée et que le disque de la bibliothèque est monté. Tant que le disque manque, rien n'est noté :
// la recherche part d'elle-même à la minute où il revient.
func (r *Runner) autoMissing(ctx context.Context, now time.Time) {
	st, forced := r.task("missing"), r.forced("missing")
	if !forced {
		if !st.Enabled || !AutoSearchOn(r.Store) {
			return
		}
		if last, ok, _ := r.Store.Setting("missing.last_run"); ok {
			if t, err := time.Parse(time.RFC3339, last); err == nil && now.Sub(t) < time.Duration(st.Value)*time.Minute {
				return
			}
		}
	}
	svc := r.service()
	if svc == nil || svc.Mode != grab.ModeLive {
		if forced {
			r.Store.RecordJob("missing", false, "le téléchargement n'est pas actif (automation.mode: live requis)")
		}
		return
	}
	if pb := LibraryProblem(r.Cfg); pb != "" {
		if forced {
			r.Store.RecordJob("missing", false, pb)
		}
		return
	}
	r.Store.SetSetting("missing.last_run", now.UTC().Format(time.RFC3339))
	go func() {
		c, cancel := context.WithTimeout(ctx, 50*time.Minute)
		defer cancel()
		minAge := missingEvery
		if forced {
			minAge = 0
		}
		n, g, err := r.searchMissing(c, missingBatch, 5*time.Second, minAge)
		if err != nil {
			r.Log.Warn("recherche automatique des manquants", "err", err)
			r.Store.RecordJob("missing", false, err.Error())
			return
		}
		r.Log.Info("recherche automatique des manquants", "cibles", n, "téléchargements", g)
		r.Store.RecordJob("missing", true, fmt.Sprintf("recherches : %d, téléchargements lancés : %d", n, g))
	}()
}
