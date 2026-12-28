// Package jobs exécute les tâches de fond (sauvegarde quotidienne, purge des sessions).
// Un simple ticker suffit : peu de tâches, état conservé en base (table job_run et setting).
package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"path/filepath"
	"sync"
	"time"

	"mediahub/internal/backup"
	"mediahub/internal/config"
	"mediahub/internal/fr"
	"mediahub/internal/grab"
	"mediahub/internal/notify"
	"mediahub/internal/observe"
	"mediahub/internal/store"
)

type Runner struct {
	probeSkip map[int64]bool // fichiers dont les pistes sont illisibles (lu et écrit par Tick seulement)
	missingMu sync.Mutex     // un seul passage de recherche des manquants à la fois
	upgradeMu sync.Mutex     // et un seul de recherche de meilleures versions
	Cfg       *config.Config
	Store     *store.Store
	Notify    *notify.Discord
	Disp      *notify.Dispatcher // notifications détaillées (peut être nil)

	tickMu       sync.Mutex // le passage à la minute et « lancer maintenant » ne se chevauchent pas
	trackMu      sync.Mutex // le suivi des téléchargements a sa propre boucle
	searchMu     sync.Mutex
	retries      sync.Mutex // recherches après échec : une à la fois
	forceMu      sync.Mutex
	force        map[string]bool // tâches lancées à la main, à exécuter au prochain Tick
	lastTrack    time.Time       // dernier suivi des téléchargements
	trackFails   int             // échecs consécutifs du suivi qBittorrent
	trackAlerted bool            // l'alerte Discord de la panne en cours est déjà partie
	lastRoots    time.Time       // dernière vérification des dossiers racines

	autoMu sync.Mutex
	auto   *grab.Service
	Log    *slog.Logger
	// Version du binaire et adresse de l'API GitHub (vide : api.github.com), pour la recherche de mise à jour.
	Version, UpdateAPI string
	Now                func() time.Time
}

func (r *Runner) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// Run boucle jusqu'à l'annulation du contexte, en vérifiant les tâches une fois par minute.
func (r *Runner) Run(ctx context.Context) {
	for _, t := range Tasks {
		_ = r.Store.SetSetting(t.Key+".progress", "")
	}
	// deux boucles : les grandes recherches durent des heures et ne doivent jamais retarder le suivi ni les imports
	go every(ctx, r.searches)
	go every(ctx, r.tracking) // à part : ni les flux ni les recherches ne retardent un import
	every(ctx, r.follow)
}

func every(ctx context.Context, run func(context.Context)) {
	run(ctx)
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			run(ctx)
		}
	}
}

// Tick exécute les tâches dues. Exporté pour les tests.
func (r *Runner) Tick(ctx context.Context) {
	r.follow(ctx)
	r.tracking(ctx)
	r.searches(ctx)
}

// searches : manquants et meilleures versions, l'un après l'autre ; un passage déjà en cours n'est pas doublé.
func (r *Runner) searches(ctx context.Context) {
	if !r.searchMu.TryLock() {
		return
	}
	defer r.searchMu.Unlock()
	now := r.now()
	r.autoMissing(ctx, now)
	r.autoUpgrade(ctx, now, "upgrades-recent")
	r.autoUpgrade(ctx, now, "upgrades-old")
}

// follow : suivi des téléchargements, imports et entretien.
func (r *Runner) tracking(ctx context.Context) {
	r.trackMu.Lock()
	defer r.trackMu.Unlock()
	r.track(ctx, r.now())
}

func (r *Runner) follow(ctx context.Context) {
	r.tickMu.Lock()
	defer r.tickMu.Unlock()
	now := r.now()
	r.dailyBackup(now)
	r.observe(ctx, now)
	r.probeFiles()
	r.trackMu.Lock() // un changement de numérotation ne doit pas croiser un import
	r.refreshEpisodes(ctx, now)
	r.trackMu.Unlock()
	r.maintainPosters(ctx, now)
	r.ensureRoots(now)
	r.checkUpdate(ctx, now)
	if err := r.Store.PurgeSessions(); err != nil {
		r.Log.Warn("purge des sessions", "err", err)
	}
}

// probeFiles rattrape les pistes audio et sous-titres manquants, deux fichiers par passage.
func (r *Runner) probeFiles() {
	svc := r.service()
	if svc == nil {
		return
	}
	if r.probeSkip == nil {
		r.probeSkip = map[int64]bool{}
	}
	svc.BackfillInfo(2, r.probeSkip)
}

func (r *Runner) dailyBackup(now time.Time) {
	today := now.Format("2006-01-02")
	last, _, _ := r.Store.Setting("backup.last_day")
	if st := r.task("backup"); !st.Enabled || last == today || now.Hour() < st.Value {
		return
	}
	defer r.busy("backup")()
	path, err := backup.Run(r.Store.DB, r.Cfg.Backup.Dir, r.Cfg.Backup.Keep, now)
	if err != nil {
		r.Log.Error("sauvegarde quotidienne", "err", err)
		r.Store.RecordJob("backup", false, err.Error())
		r.emit(ctx0(), notify.Message{Event: "backup_failed", Title: "Sauvegarde en échec", Fields: []notify.Field{{Key: "reason", Name: "Raison", Value: fr.Explain("le disque de sauvegarde", err.Error())}}})
		return
	}
	r.Log.Info("sauvegarde quotidienne", "fichier", path)
	r.Store.RecordJob("backup", true, path)
	r.emit(ctx0(), notify.Message{Event: "backup_ok", Title: "Sauvegarde réussie", Fields: []notify.Field{{Key: "detail", Name: "Fichier", Value: filepath.Base(path)}}})
	r.Store.SetSetting("backup.last_day", today)
	// Releases plus vues depuis 30 jours (et leurs décisions, en cascade) : la base et ses sauvegardes ne grossissent pas sans fin.
	if _, err := r.Store.DB.Exec(`DELETE FROM release WHERE last_seen < ?`, now.AddDate(0, 0, -30).UTC().Format(time.RFC3339)); err != nil {
		r.Log.Warn("purge des releases anciennes", "err", err)
	}
	_, _ = r.Store.DB.Exec(`PRAGMA optimize`) // statistiques du planificateur de requêtes, une fois par jour
}

// observe lit les flux RSS à l'intervalle configuré et enregistre les décisions (mode observation, rien n'est téléchargé).
func (r *Runner) observe(ctx context.Context, now time.Time) {
	if !r.Cfg.Feeds.Enabled {
		return
	}
	st, forced := r.task("feeds"), r.forced("feeds")
	if !st.Enabled && !forced {
		return
	}
	interval := time.Duration(st.Value) * time.Minute
	if last, ok, _ := r.Store.Setting("feeds.last_run"); ok && !forced {
		if t, err := time.Parse(time.RFC3339, last); err == nil && now.Sub(t) < interval {
			return
		}
	}
	// L'horodatage est posé avant la lecture : un échec ne déclenche pas de nouvelle tentative à la minute.
	r.Store.SetSetting("feeds.last_run", now.UTC().Format(time.RFC3339))
	defer r.busy("feeds")()
	key, err := r.Cfg.ProwlarrKey()
	if err != nil {
		r.Log.Error("flux RSS", "err", err)
		r.Store.RecordJob("feeds", false, err.Error())
		return
	}
	env, err := observe.LoadEnv(r.Store.DB)
	if err != nil {
		r.Log.Error("flux RSS: bibliothèque", "err", err)
		r.Store.RecordJob("feeds", false, err.Error())
		return
	}
	sources, skipped, err := observe.Sources(r.Store.DB, key)
	if err != nil {
		r.Log.Error("flux RSS: indexeurs", "err", err)
		r.Store.RecordJob("feeds", false, err.Error())
		return
	}
	for _, s := range skipped {
		r.Log.Warn("indexeur ignoré", "indexeur", s)
	}
	client := &http.Client{Timeout: 60 * time.Second}
	n, cands, errs := observe.RunOnceCandidates(ctx, r.Store.DB, env, sources, client, now)
	for _, e := range errs {
		r.Log.Warn("flux RSS", "err", e)
		r.emit(ctx, notify.Message{Event: "rss_error", Title: "Erreur d'un indexeur", Fields: []notify.Field{{Key: "reason", Name: "Raison", Value: fr.Explain("l'indexeur", e.Error())}}})
	}
	grabbed := 0
	if AutoSearchOn(r.Store) { // case « Rechercher automatiquement… » décochée : les flux sont lus, rien n'est téléchargé
		grabbed = r.automation(ctx, env, cands, now)
	}
	msg := fmt.Sprintf("releases nouvelles : %d, erreurs : %d, indexeurs : %d", n, len(errs), len(sources))
	r.Log.Info("flux RSS", "nouvelles", n, "erreurs", len(errs), "approuvées", len(cands), "téléchargements", grabbed)
	var bilan []notify.Field
	for _, v := range []string{fmt.Sprintf("%d nouvelles releases", n), fmt.Sprintf("%d approuvées", len(cands)), fmt.Sprintf("%d lancé(s)", grabbed), fmt.Sprintf("%d erreur(s)", len(errs))} {
		bilan = append(bilan, notify.Field{Key: "detail", Name: "Détail", Value: v})
	}
	r.emit(ctx, notify.Message{Event: "rss_cycle", Title: "Lecture RSS terminée", Fields: bilan})
	r.Store.RecordJob("feeds", len(errs) == 0, msg)
}
