package renumber

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"mediahub/internal/tmdb"
)

// ErrBusy : la migration déplacerait des épisodes alors qu'un téléchargement de la série est en cours.
var ErrBusy = errors.New("un téléchargement est en cours pour cette série : attendez sa fin")

// Report : bilan d'un passage de MigrateAll.
type Report struct{ Done, Waiting, Blocked []string }

// Pending : les séries encore à migrer, pour l'état du système.
func (r Report) Pending() string {
	var out []string
	for _, t := range r.Waiting {
		out = append(out, t+" (téléchargement en cours)")
	}
	return strings.Join(append(out, r.Blocked...), ", ")
}

// MigrateAll passe à la numérotation TMDB les séries venues de Sonarr qui ne le sont pas encore. Celles qui ne
// peuvent pas l'être maintenant (téléchargement en cours, fichier sans équivalent) sont revues au passage suivant.
func MigrateAll(ctx context.Context, db *sql.DB, fetch func(context.Context, int) ([]tmdb.Episode, error)) (Report, error) {
	var rep Report
	type ser struct {
		id    int64
		tmdb  int
		title string
	}
	rows, err := db.QueryContext(ctx, `SELECT id, tmdb_id, title FROM media m WHERE kind='series' AND src_id>0 AND tmdb_id>0
		AND NOT EXISTS (SELECT 1 FROM setting s WHERE s.key='numbering.tmdb.'||m.id) ORDER BY sort_title`)
	if err != nil {
		return rep, err
	}
	var list []ser
	for rows.Next() {
		var s ser
		if rows.Scan(&s.id, &s.tmdb, &s.title) == nil {
			list = append(list, s)
		}
	}
	rows.Close()
	for _, s := range list {
		nu, err := fetch(ctx, s.tmdb)
		if err == nil && len(nu) == 0 {
			err = errors.New("aucun épisode chez TMDB")
		}
		if err == nil {
			_, err = Apply(db, s.id, nu)
		}
		switch {
		case errors.Is(err, ErrBusy):
			rep.Waiting = append(rep.Waiting, s.title)
		case err != nil:
			rep.Blocked = append(rep.Blocked, s.title+" ("+err.Error()+")")
		default:
			rep.Done = append(rep.Done, s.title)
			forgetSearches(db, s.id)
		}
	}
	return rep, ctx.Err()
}

// forgetSearches : les saisons ont changé, la recherche des manquants les reprend sans attendre.
func forgetSearches(db *sql.DB, mediaID int64) {
	var raw string
	done := map[string]any{}
	if db.QueryRow(`SELECT value FROM setting WHERE key='missing.done'`).Scan(&raw) != nil || json.Unmarshal([]byte(raw), &done) != nil {
		return
	}
	for k := range done {
		if strings.HasPrefix(k, fmt.Sprintf("%d:", mediaID)) {
			delete(done, k)
		}
	}
	if b, err := json.Marshal(done); err == nil {
		_, _ = db.Exec(`UPDATE setting SET value=? WHERE key='missing.done'`, string(b))
	}
}

func ambigKey(mediaID int64) string { return fmt.Sprintf("numbering.ambigu.%d", mediaID) }

// ambiguous : les numéros qui désignaient un autre épisode avant la migration (« saison:épisode »). Une release qui
// les porte peut suivre l'ancienne numérotation comme la nouvelle.
func ambiguous(p *Plan, nu []tmdb.Episode) map[string]bool {
	exists := map[string]bool{}
	for _, e := range nu {
		exists[fmt.Sprintf("%d:%d", e.Season, e.Number)] = true
	}
	out := map[string]bool{}
	for _, m := range p.Matches {
		k := fmt.Sprintf("%d:%d", m.Old.Season, m.Old.Number)
		if m.Old.Season > 0 && exists[k] && (m.New == nil || m.New.Season != m.Old.Season || m.New.Number != m.Old.Number) {
			out[k] = true
		}
	}
	return out
}

// Ambiguous : la release porte un numéro ambigu (ou un pack d'une saison qui en contient).
func Ambiguous(db *sql.DB, mediaID int64, season int, eps []int) bool {
	var raw string
	al := map[string]bool{}
	if db.QueryRow(`SELECT value FROM setting WHERE key=?`, ambigKey(mediaID)).Scan(&raw) != nil || json.Unmarshal([]byte(raw), &al) != nil {
		return false
	}
	if len(eps) == 0 {
		for k := range al {
			if strings.HasPrefix(k, fmt.Sprintf("%d:", season)) {
				return true
			}
		}
	}
	for _, e := range eps {
		if al[fmt.Sprintf("%d:%d", season, e)] {
			return true
		}
	}
	return false
}

// SaveAmbiguous retient les numéros ambigus d'une migration.
func SaveAmbiguous(q interface {
	Exec(string, ...any) (sql.Result, error)
}, mediaID int64, p *Plan, nu []tmdb.Episode) error {
	al := ambiguous(p, nu)
	if len(al) == 0 {
		return nil
	}
	b, err := json.Marshal(al)
	if err != nil {
		return err
	}
	_, err = q.Exec(`INSERT INTO setting(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, ambigKey(mediaID), string(b))
	return err
}

func aliasKey(mediaID int64) string { return fmt.Sprintf("numbering.alias.%d", mediaID) }

// saveAliases garde l'ancien numéro des épisodes dont la saison n'existe plus chez TMDB (ex. Bleach saison 17) :
// les releases nommées à l'ancienne restent reconnues.
func saveAliases(tx *sql.Tx, mediaID int64, p *Plan, nu []tmdb.Episode) error {
	seasons := map[int]bool{}
	for _, e := range nu {
		seasons[e.Season] = true
	}
	al := map[string][2]int{}
	for _, m := range p.Matches {
		if m.New != nil && m.Old.Season > 0 && !seasons[m.Old.Season] {
			al[fmt.Sprintf("%d:%d", m.Old.Season, m.Old.Number)] = [2]int{m.New.Season, m.New.Number}
		}
	}
	if len(al) == 0 {
		return nil
	}
	b, err := json.Marshal(al)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO setting(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, aliasKey(mediaID), string(b))
	return err
}

// Translate lit un numéro à l'ancienne. Il ne répond que pour une saison absente de la bibliothèque (aucune
// ambiguïté possible) et si tous les épisodes demandés tombent dans une même saison.
func Translate(db *sql.DB, mediaID int64, season int, eps []int) (int, []int, bool) {
	if to, out, ok := fromTMDB(db, mediaID, season, eps); ok {
		return to, out, true
	}
	var n int
	var raw string
	al := map[string][2]int{}
	if season <= 0 || len(eps) == 0 ||
		db.QueryRow(`SELECT COUNT(*) FROM episode WHERE media_id=? AND season=?`, mediaID, season).Scan(&n) != nil || n > 0 ||
		db.QueryRow(`SELECT value FROM setting WHERE key=?`, aliasKey(mediaID)).Scan(&raw) != nil || json.Unmarshal([]byte(raw), &al) != nil {
		return 0, nil, false
	}
	return lookup(al, season, eps)
}

// fromTMDB : série rangée par saisons de diffusion, et numéro de TMDB qu'elle n'a pas (S01E13 quand la saison 1 s'arrête à 12).
func fromTMDB(db *sql.DB, mediaID int64, season int, eps []int) (int, []int, bool) {
	var raw string
	al := map[string][2]int{}
	if season <= 0 || len(eps) == 0 || db.QueryRow(`SELECT value FROM setting WHERE key=?`, originKey(mediaID)).Scan(&raw) != nil || json.Unmarshal([]byte(raw), &al) != nil {
		return 0, nil, false
	}
	return lookup(al, season, eps) // ces numéros n'existent pas dans la bibliothèque : aucune ambiguïté
}

func lookup(al map[string][2]int, season int, eps []int) (int, []int, bool) {
	to, out := 0, make([]int, 0, len(eps))
	for i, e := range eps {
		v, ok := al[fmt.Sprintf("%d:%d", season, e)]
		if !ok || (i > 0 && v[0] != to) {
			return 0, nil, false
		}
		to, out = v[0], append(out, v[1])
	}
	return to, out, true
}
