package jobs

import (
	"context"
	"errors"
	"time"

	"mediahub/internal/notify"
	"mediahub/internal/update"
)

// Réglages écrits par la recherche de mise à jour.
const (
	UpdateLatestKey   = "update.latest"
	updateNotifiedKey = "update.notified"
)

// checkUpdate demande à GitHub la dernière version, à l'intervalle réglé, et prévient une seule fois par version.
func (r *Runner) checkUpdate(ctx context.Context, now time.Time) {
	if r.Cfg.Update.Repo == "" {
		return
	}
	st, forced := r.task("update"), r.forced("update")
	if !st.Enabled && !forced {
		return
	}
	if last, ok, _ := r.Store.Setting("update.last_run"); ok && !forced {
		if t, err := time.Parse(time.RFC3339, last); err == nil && now.Sub(t) < time.Duration(st.Value)*time.Minute {
			return
		}
	}
	defer r.busy("update")()
	_ = r.fetchUpdate(ctx, now)
}

// CheckUpdate : la recherche de mise à jour demandée à la main (bouton « Vérifier »).
func (r *Runner) CheckUpdate(ctx context.Context) error {
	if r.Cfg.Update.Repo == "" {
		return errors.New("aucun dépôt configuré")
	}
	return r.fetchUpdate(ctx, r.now())
}

func (r *Runner) fetchUpdate(ctx context.Context, now time.Time) error {
	_ = r.Store.SetSetting("update.last_run", now.UTC().Format(time.RFC3339))
	token, err := r.Cfg.UpdateToken()
	if err == nil {
		var tag string
		tag, err = update.Source{Repo: r.Cfg.Update.Repo, Token: token, API: r.UpdateAPI}.Latest(ctx)
		if err == nil {
			_ = r.Store.SetSetting(UpdateLatestKey, tag)
			detail := "à jour (" + tag + ")"
			if update.Newer(tag, r.Version) {
				detail = tag + " disponible"
				if seen, _, _ := r.Store.Setting(updateNotifiedKey); seen != tag {
					_ = r.Store.SetSetting(updateNotifiedKey, tag)
					r.emit(ctx, notify.Message{Event: "update_available", Title: "mediahub " + tag + " est disponible",
						Fields: []notify.Field{{Key: "detail", Name: "Installer", Value: "Réglages, puis Mise à jour"}}})
				}
			}
			_ = r.Store.RecordJob("update", true, detail)
			return nil
		}
	}
	r.Log.Warn("recherche de mise à jour", "err", err)
	_ = r.Store.RecordJob("update", false, err.Error())
	return err
}
