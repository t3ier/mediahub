package jobs

import (
	"context"
	"fmt"
	"strings"
	"time"

	"mediahub/internal/renumber"
	"mediahub/internal/tmdb"
)

// refreshEpisodes ajoute les nouveaux épisodes des séries en cours (TMDB), une fois par jour, vers 4 h.
func (r *Runner) refreshEpisodes(ctx context.Context, now time.Time) {
	key, err := r.Cfg.TMDBKey()
	if err != nil || key == "" {
		return
	}
	loc := now.Local()
	today := loc.Format("2006-01-02")
	if st := r.task("episodes"); !r.forced("episodes") && (!st.Enabled || loc.Hour() < st.Value) {
		return
	}
	if last, _, _ := r.Store.Setting("episodes.last_refresh"); last == today {
		return
	}
	r.Store.SetSetting("episodes.last_refresh", today)
	defer r.busy("episodes")()
	client := tmdb.New(key)
	// d'abord passer à la numérotation TMDB ce qui ne l'est pas encore
	if rep, err := renumber.MigrateAll(ctx, r.Store.DB, client.Episodes); err != nil {
		r.Log.Warn("numérotation TMDB", "err", err)
	} else {
		_ = r.Store.SetSetting("numbering.pending", rep.Pending())
		if len(rep.Done) > 0 {
			r.Log.Info("numérotation TMDB appliquée", "séries", strings.Join(rep.Done, ", "))
		}
	}
	sum, err := tmdb.RefreshEpisodes(ctx, r.Store.DB, client, func(done, total int) { r.progress("episodes", done, total) })
	if err != nil {
		r.Store.RecordJob("episodes", false, err.Error())
		r.Log.Warn("actualisation des épisodes", "err", err)
		return
	}
	_ = r.Store.SetSetting("episodes.divergent", strings.Join(sum.Divergent, ", "))
	films, filmErrs, err := tmdb.RefreshReleases(ctx, r.Store.DB, client)
	if err != nil {
		r.Log.Warn("dates de sortie des films", "err", err)
	}
	sum.Errors += filmErrs
	detail := fmt.Sprintf("séries : %d, épisodes ajoutés : %d, dates de films mises à jour : %d, erreurs : %d", sum.Series, sum.Added, films, sum.Errors)
	if len(sum.Divergent) > 0 {
		detail += "; numérotation divergente (non mises à jour) : " + strings.Join(sum.Divergent, ", ")
	}
	r.Store.RecordJob("episodes", sum.Errors == 0, detail)
	r.Log.Info("épisodes actualisés", "séries", sum.Series, "ajoutés", sum.Added, "divergentes", len(sum.Divergent), "erreurs", sum.Errors)
}
