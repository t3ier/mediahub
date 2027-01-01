package jobs

import (
	"context"
	"fmt"
	"strings"
	"time"

	"mediahub/internal/rename"
	"mediahub/internal/renumber"
	"mediahub/internal/tmdb"
)

// refreshEpisodes ajoute les nouveaux épisodes des séries en cours (TMDB), aux heures planifiées.
func (r *Runner) refreshEpisodes(ctx context.Context, now time.Time) {
	key, err := r.Cfg.TMDBKey()
	if err != nil || key == "" {
		return
	}
	if due, _ := r.due("episodes", now); !due {
		return
	}
	r.ran("episodes", now)
	defer r.busy("episodes")()
	client := tmdb.New(key)
	var migration string
	// d'abord passer à la numérotation TMDB ce qui ne l'est pas encore
	if rep, err := renumber.MigrateAll(ctx, r.Store.DB, client.Episodes); err != nil {
		r.Log.Warn("numérotation TMDB", "err", err)
	} else {
		migration = rep.Pending()
		if len(rep.Done) > 0 {
			r.Log.Info("numérotation TMDB appliquée", "séries", strings.Join(rep.Done, ", "))
		}
	}
	pending := r.alignSeasons(ctx, client)
	_ = r.Store.SetSetting("numbering.pending", strings.Trim(migration+", "+pending, ", "))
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

// alignSeasons met les séries à la numérotation de leur dossier racine, puis renomme leurs fichiers. Rend ce qui attend.
func (r *Runner) alignSeasons(ctx context.Context, src renumber.Source) string {
	db := r.Store.DB
	rep, err := renumber.AlignAll(ctx, db, src)
	if err != nil {
		r.Log.Warn("numérotation par dossier", "err", err)
	}
	if len(rep.Done) > 0 {
		r.Log.Info("numérotation du dossier appliquée", "séries", strings.Join(rep.Done, ", "))
	}
	for _, id := range renumber.ToRename(db) {
		var title string
		_ = db.QueryRow(`SELECT title FROM media WHERE id=?`, id).Scan(&title)
		// plusieurs passes : un nom peut être encore pris par un fichier qui va bouger à son tour
		total, left := 0, 0
		var errs []error
		for range 4 {
			var n int
			n, errs = rename.Apply(db, id)
			total += n
			moves, err := rename.Plan(db, id)
			if err != nil {
				errs = append(errs, err)
			}
			if left = len(moves); left == 0 || n == 0 {
				break
			}
		}
		for _, e := range errs {
			r.Log.Warn("renommage", "série", title, "err", e)
		}
		if total > 0 || len(errs) > 0 || left > 0 {
			_, _ = db.Exec(`INSERT INTO history(at,kind,media_src_id,event,title,detail) VALUES(?,?,?,?,?,?)`, time.Now().UTC().Format(time.RFC3339), "series", 0, "renamed", title,
				fmt.Sprintf("%d fichier(s) renommé(s) selon la numérotation du dossier, %d laissé(s), %d erreur(s)", total, left, len(errs)))
		}
		if len(errs) == 0 && left == 0 {
			renumber.Renamed(db, id)
		} else {
			rep.Blocked = append(rep.Blocked, title+" (fichiers à renommer : "+fmt.Sprint(left)+")")
		}
	}
	return rep.Pending()
}
