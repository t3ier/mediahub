package jobs

import (
	"context"
	"mediahub/internal/fr"
	"mediahub/internal/mediainfo"
	"mediahub/internal/search"
	"net/http"
	"strings"
	"sync"
	"time"

	"mediahub/internal/decide"
	"mediahub/internal/decision"
	"mediahub/internal/grab"
	"mediahub/internal/notify"
	"mediahub/internal/observe"
	"mediahub/internal/qbit"
)

func ctx0() context.Context { return context.Background() }

// emit publie une notification si le dispatcher existe ; sans effet sinon.
func (r *Runner) emit(ctx context.Context, m notify.Message) {
	if r.Disp != nil {
		r.Disp.Emit(ctx, m)
	}
}

// service construit (une fois) le service de téléchargement. Il reste nil tant que automation.mode et
// automation.import_mode valent « off ».
// Automation donne accès au service de téléchargement (nil si l'automatisation est désactivée).
func (r *Runner) Automation() *grab.Service { return r.service() }

func (r *Runner) service() *grab.Service {
	a := r.Cfg.Automation
	if a.Mode == "off" && a.ImportMode == "off" {
		return nil
	}
	r.autoMu.Lock()
	defer r.autoMu.Unlock()
	if r.auto != nil {
		return r.auto
	}
	svc := &grab.Service{
		DB: r.Store.DB, Log: r.Log, Mode: a.Mode, ImportMode: a.ImportMode,
		Categories: map[string]string{"movie": a.CategoryMovie, "series": a.CategorySeries},
		SavePath:   a.SavePath,
		StagingDir: strings.TrimRight(a.LibraryRoot, "/") + "/.mediahub-staging",
		Emit:       func(m notify.Message) { r.emit(context.Background(), m) },
	}
	// chargé seulement si une comparaison est nécessaire, et relu au bout de 30 s : un profil modifié dans
	// l'interface s'applique sans redémarrage
	var env *decide.Env
	var loaded time.Time
	var envMu sync.Mutex
	rules := func() *decide.Env {
		envMu.Lock()
		defer envMu.Unlock()
		if env == nil || time.Since(loaded) > 30*time.Second {
			if e, err := observe.LoadEnv(r.Store.DB); err == nil {
				env, loaded = e, time.Now()
			}
		}
		return env
	}
	svc.QualityIndex = func(c observe.Candidate) int {
		if e := rules(); e != nil {
			return qualityRank(e, c.Result)
		}
		return 0
	}
	svc.Source = func(c observe.Candidate) int {
		if e := rules(); e != nil {
			return qualitySource(e, c.Result)
		}
		return 0
	}
	setting := func(c observe.Candidate, get func(*decision.Profile) int) int {
		if e := rules(); e != nil {
			if p := profileOf(e, c.Result); p != nil {
				return get(p)
			}
		}
		return 0
	}
	svc.Prefer = func(a, b observe.Candidate) (bool, bool) {
		e := rules()
		if e == nil {
			return false, false
		}
		p := profileOf(e, a.Result)
		if p == nil || !p.ScoreFirst() {
			return false, false
		}
		return true, p.Replaces(b.Result.QualityID, b.Result.Score, a.Result.QualityID, a.Result.Score)
	}
	svc.PackShare = func(c observe.Candidate) int {
		return setting(c, func(p *decision.Profile) int { return p.PackShare })
	}
	svc.MinGain = func(c observe.Candidate) int {
		if e := rules(); e != nil {
			if p := profileOf(e, c.Result); p != nil {
				return p.MinUpgradeFormatScore
			}
		}
		return 0
	}
	svc.DiskFull = r.DiskShort
	svc.Probe = func(path, scene string) (*mediainfo.Info, error) {
		return mediainfo.Read(context.Background(), path, scene)
	}
	svc.Retry = func(kind string, media, season int, eps []int) {
		var id int64
		if r.Store.DB.QueryRow(`SELECT id FROM media WHERE kind=? AND src_id=?`, kind, media).Scan(&id) != nil {
			return
		}
		t, ok := search.TargetFor(r.Store.DB, id, season, eps)
		if !ok {
			return
		}
		go func() { // en arrière-plan : une recherche peut durer plusieurs dizaines de secondes
			r.retries.Lock() // cent échecs d'un coup ne lancent pas cent recherches
			defer r.retries.Unlock()
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
			defer cancel()
			found, grabbed, errs := r.AutoSearch(ctx, t)
			r.Log.Info("nouvelle recherche après échec", "titre", t.Title, "trouvées", found, "lancées", grabbed, "erreurs", len(errs))
		}()
	}
	svc.Fetch = grab.HTTPFetcher(&http.Client{Timeout: 60 * time.Second})
	if a.Mode == "live" {
		pass, err := r.Cfg.QbittorrentPassword()
		if err != nil || pass == "" {
			r.Log.Error("automatisation désactivée : mot de passe qBittorrent illisible", "err", err)
			return nil
		}
		svc.Q = qbit.New(a.QbittorrentURL, a.QbittorrentUser, pass)
	}
	r.auto = svc
	return svc
}

// automation transmet les releases approuvées au service de téléchargement.
func (r *Runner) automation(ctx context.Context, env *decide.Env, cands []observe.Candidate, now time.Time) int {
	svc := r.service()
	if svc == nil || len(cands) == 0 {
		return 0
	}
	if pb := LibraryProblem(r.Cfg); pb != "" {
		r.Log.Warn("téléchargement refusé", "raison", pb)
		return 0
	}
	svc.SeedMinutes = observe.SeedMinutes(r.Store.DB)
	svc.Priority, svc.Bonus = observe.Priorities(r.Store.DB), observe.Bonuses(r.Store.DB)
	n, errs := svc.Process(ctx, cands, now)
	for _, e := range errs {
		r.Log.Warn("téléchargement automatique", "err", e)
	}
	return n
}

// track suit les téléchargements en cours (chaque minute) : état, import, seed.
func (r *Runner) track(ctx context.Context, now time.Time) {
	svc := r.service()
	if svc == nil || svc.Mode != grab.ModeLive {
		return
	}
	// fréquence réglable : le Tick passe chaque minute, la tâche ne s'exécute que si son intervalle est écoulé
	if st := r.task("downloads"); !r.forced("downloads") && (!st.Enabled || now.Sub(r.lastTrack) < time.Duration(st.Value)*time.Minute-30*time.Second) {
		return
	}
	r.lastTrack = now
	defer r.busy("downloads")()
	if err := svc.Track(ctx, now); err != nil {
		r.Log.Warn("suivi des téléchargements", "err", err)
		r.Store.RecordJob("downloads", false, err.Error())
		// Un délai dépassé isolé (disque saturé, redémarrage de qBittorrent) n'est pas une panne : on n'alerte qu'après
		// trois échecs consécutifs, et une seule fois tant que le suivi ne repart pas.
		r.trackFails++
		if r.trackFails >= 3 && !r.trackAlerted {
			r.trackAlerted = true
			r.emit(ctx, notify.Message{Event: "qbit_error", Title: "Suivi des téléchargements", Fields: []notify.Field{{Key: "reason", Name: "Raison", Value: fr.Explain("qBittorrent", err.Error())}}})
		}
		return
	}
	r.trackFails, r.trackAlerted = 0, false
	r.Store.RecordJob("downloads", true, "suivi à jour")
}
