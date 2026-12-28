package jobs

import (
	"context"
	"fmt"
	"path/filepath"
	"time"

	"mediahub/internal/imgcache"
	"mediahub/internal/tmdb"
)

// maintainPosters : une fois par jour, télécharge les affiches de la bibliothèque (pour qu'elles s'affichent
// instantanément) puis supprime celles des médias qui ont disparu. S'exécute en arrière-plan.
func (r *Runner) maintainPosters(ctx context.Context, now time.Time) {
	today := now.Local().Format("2006-01-02")
	st, forced := r.task("posters"), r.forced("posters")
	if last, _, _ := r.Store.Setting("posters.last"); last == today || !forced && (!st.Enabled || now.Local().Hour() < st.Value) {
		return
	}
	r.Store.SetSetting("posters.last", today)
	c := imgcache.New(filepath.Join(r.Cfg.DataDir, "imgcache"))
	go func() {
		defer r.busy("posters")()
		bg := context.WithoutCancel(ctx)
		r.addBackdrops(bg)
		fetched, failed := c.Warm(bg, r.Store.DB, func(done, total int) { r.progress("posters", done, total) })
		removed, err := c.Purge(r.Store.DB, 48*time.Hour)
		detail := fmt.Sprintf("%d téléchargées, %d en échec, %d supprimées", fetched, failed, removed)
		if err != nil {
			detail += " ; nettoyage : " + err.Error()
		}
		if fetched+failed+removed > 0 || err != nil {
			r.Store.RecordJob("posters", err == nil, detail)
		}
	}()
}

// addBackdrops ajoute la grande image de fond (TMDB) aux médias qui n'en ont pas : fiche et accueil s'en servent.
func (r *Runner) addBackdrops(ctx context.Context) {
	key, err := r.Cfg.TMDBKey()
	if err != nil || key == "" {
		return
	}
	rows, err := r.Store.DB.Query(`SELECT id, kind, tmdb_id FROM media m WHERE COALESCE(tmdb_id,0)>0
		AND NOT EXISTS (SELECT 1 FROM json_each(m.raw,'$.images') j WHERE json_extract(j.value,'$.coverType')='fanart')`)
	if err != nil {
		return
	}
	type m struct {
		id     int64
		kind   string
		tmdbID int
	}
	var list []m
	for rows.Next() { // la base n'a qu'une connexion : on lit tout avant d'écrire
		var x m
		if rows.Scan(&x.id, &x.kind, &x.tmdbID) == nil {
			list = append(list, x)
		}
	}
	rows.Close()
	client := tmdb.New(key)
	for _, x := range list {
		d, err := client.Details(ctx, x.kind, x.tmdbID)
		if err != nil || d.Backdrop == "" {
			continue
		}
		_, _ = r.Store.DB.Exec(`UPDATE media SET raw=json_set(raw,'$.images',json_insert(COALESCE(json_extract(raw,'$.images'),json('[]')),'$[#]',
			json_object('coverType','fanart','remoteUrl',?))) WHERE id=?`, d.Backdrop, x.id)
	}
}
