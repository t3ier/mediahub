package renumber

// Numérotation par dossier racine : celle de TMDB (par défaut), ou les saisons comme à la diffusion (TheTVDB), pour les animes que
// TMDB réunit en une seule saison. Une série suit le dossier où elle est rangée, sauf choix propre à la série (voir SetChoice).

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"mediahub/internal/tmdb"
)

const (
	TMDB = "tmdb"
	TVDB = "tvdb"
)

const rootsKey = "roots.numbering"

// maxAuto : au-delà, un découpage déjà appliqué qui change chez TMDB (il est tenu par des contributeurs) n'est pas suivi sans
// que l'utilisateur enregistre de nouveau le format du dossier.
const maxAuto = 30

type execer interface {
	Exec(string, ...any) (sql.Result, error)
}

func put(q execer, key, value string) error {
	_, err := q.Exec(`INSERT INTO setting(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}

func modes(db *sql.DB) map[string]string {
	var raw string
	m := map[string]string{}
	if db.QueryRow(`SELECT value FROM setting WHERE key=?`, rootsKey).Scan(&raw) == nil {
		_ = json.Unmarshal([]byte(raw), &m)
	}
	return m
}

func saveModes(db *sql.DB, m map[string]string) error {
	b, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return put(db, rootsKey, string(b))
}

// Mode : la numérotation d'un dossier racine.
func Mode(db *sql.DB, root string) string {
	if modes(db)[strings.TrimRight(root, "/")] == TVDB {
		return TVDB
	}
	return TMDB
}

// SetMode choisit la numérotation d'un dossier racine. Les séries sont converties par AlignAll. Enregistrer de nouveau le même
// choix confirme un découpage que TMDB a beaucoup changé.
func SetMode(db *sql.DB, root, mode string) error {
	if mode != TMDB && mode != TVDB {
		return errors.New("format de numérotation inconnu")
	}
	root = strings.TrimRight(root, "/")
	m := modes(db)
	if delete(m, root); mode == TVDB {
		m[root] = TVDB
	}
	if err := saveModes(db, m); err != nil {
		return err
	}
	return put(db, "numbering.confirme", root)
}

// MoveMode : le dossier racine a changé de chemin, son format le suit.
func MoveMode(db *sql.DB, old, root string) error {
	m := modes(db)
	v, ok := m[strings.TrimRight(old, "/")]
	if !ok {
		return nil
	}
	delete(m, strings.TrimRight(old, "/"))
	m[strings.TrimRight(root, "/")] = v
	return saveModes(db, m)
}

func modeOf(m map[string]string, path string) string {
	best, mode := -1, TMDB
	for root, v := range m {
		if strings.HasPrefix(path, root+"/") && len(root) > best {
			best, mode = len(root), v
		}
	}
	return mode
}

// Choice : la numérotation choisie pour cette série ; vide : celle de son dossier.
func Choice(db *sql.DB, mediaID int64) (mode string) {
	_ = db.QueryRow(`SELECT value FROM setting WHERE key=?`, choiceKey(mediaID)).Scan(&mode)
	return
}

// SetChoice choisit la numérotation d'une série, avant celle de son dossier (vide : suivre le dossier). Le découpage de TMDB dit
// « Seasons » n'est pas toujours celui de TheTVDB : il fond par exemple deux saisons de Demon Slayer en une.
func SetChoice(db *sql.DB, mediaID int64, mode string) error {
	switch mode {
	case "":
		_, err := db.Exec(`DELETE FROM setting WHERE key=?`, choiceKey(mediaID))
		return err
	case TMDB, TVDB:
		return put(db, choiceKey(mediaID), mode)
	}
	return errors.New("format de numérotation inconnu")
}

// Forget oublie tout ce qui concerne la numérotation d'une série supprimée : son identifiant peut resservir.
func Forget(db *sql.DB, mediaID int64) {
	_, _ = db.Exec(`DELETE FROM setting WHERE key LIKE 'numbering.%.'||?`, mediaID)
}

func choiceKey(id int64) string { return fmt.Sprintf("numbering.choix.%d", id) }
func orderKey(id int64) string  { return fmt.Sprintf("numbering.ordre.%d", id) }   // groupe TMDB appliqué à la série
func originKey(id int64) string { return fmt.Sprintf("numbering.origine.%d", id) } // numéros TMDB absents de la bibliothèque
func renameKey(id int64) string { return fmt.Sprintf("numbering.renommer.%d", id) }

// Source : ce qu'il faut de TMDB (remplaçable dans les tests).
type Source interface {
	Episodes(ctx context.Context, tvID int) ([]tmdb.Episode, error)
	Saisons(ctx context.Context, tvID int, prefer string) ([]tmdb.Episode, string, error)
}

// Align met une série à la numérotation de son dossier et ajoute ses nouveaux épisodes. changed : la liste a été réécrite.
func Align(ctx context.Context, db *sql.DB, src Source, mediaID int64) (changed bool, err error) {
	return align(ctx, db, src, mediaID, modes(db), true)
}

func align(ctx context.Context, db *sql.DB, src Source, mediaID int64, m map[string]string, confirmed bool) (bool, error) {
	var path, applied string
	var tv int
	if err := db.QueryRow(`SELECT path, COALESCE(tmdb_id,0) FROM media WHERE id=? AND kind='series'`, mediaID).Scan(&path, &tv); err != nil {
		return false, errors.New("série introuvable")
	}
	_ = db.QueryRow(`SELECT value FROM setting WHERE key=?`, orderKey(mediaID)).Scan(&applied)
	mode, choice := modeOf(m, path), Choice(db, mediaID)
	if choice != "" {
		mode = choice
	}
	if tv <= 0 || mode == TMDB && applied == "" {
		return false, nil // suivie par l'actualisation ordinaire
	}
	var nu []tmdb.Episode
	var base []tmdb.Episode
	var group string
	var err error
	if mode == TVDB {
		if nu, group, err = src.Saisons(ctx, tv, applied); err == nil && group != "" {
			base, err = src.Episodes(ctx, tv)
		} else if err == nil && applied == "" {
			return false, nil // aucun découpage publié : les saisons de TMDB conviennent, ou rien de mieux n'existe
		} else if err == nil {
			return false, errors.New("le découpage suivi n'est plus publié par TMDB : numérotation gardée")
		}
	} else {
		nu, err = src.Episodes(ctx, tv)
	}
	if err != nil {
		return false, err
	}
	if len(nu) == 0 {
		return false, errors.New("aucun épisode chez TMDB")
	}
	old, err := loadOld(db, mediaID)
	if err != nil {
		return false, err
	}
	if mode == TVDB && applied != "" && !differs(old, nu) {
		return false, nil
	}
	if p := Build(old, nu); applied != "" && mode == TVDB && !confirmed && p.Moves > maxAuto {
		return false, fmt.Errorf("TMDB a changé le découpage (%d épisodes déplacés) : enregistre de nouveau le format du dossier pour l'accepter", p.Moves)
	}
	p, err := apply(db, mediaID, nu, func(tx *sql.Tx, p *Plan) error {
		for _, k := range []string{orderKey(mediaID), originKey(mediaID), ambigKey(mediaID), aliasKey(mediaID)} {
			if _, err := tx.Exec(`DELETE FROM setting WHERE key=?`, k); err != nil {
				return err
			}
		}
		if p.Moves > 0 {
			if err := put(tx, renameKey(mediaID), "1"); err != nil {
				return err
			}
			if _, err := tx.Exec(`DELETE FROM search_result WHERE media_id=?`, mediaID); err != nil {
				return err
			}
		}
		if mode == TMDB {
			if choice == "" { // choisie pour cette série : ses numéros sont les bons, aucun n'est douteux
				if err := SaveAmbiguous(tx, mediaID, p, nu); err != nil {
					return err
				}
			}
			return saveAliases(tx, mediaID, p, nu)
		}
		if err := put(tx, orderKey(mediaID), group); err != nil {
			return err
		}
		return saveOrigins(tx, mediaID, base, nu)
	})
	if err != nil {
		return false, err
	}
	if p.Moves > 0 {
		forgetSearches(db, mediaID)
	}
	return true, nil
}

// differs : la bibliothèque n'a pas exactement ces épisodes à ces places, ou une date annoncée a changé.
func differs(old []Old, nu []tmdb.Episode) bool {
	if len(old) != len(nu) {
		return true
	}
	by := make(map[int64]Old, len(old))
	for _, o := range old {
		by[o.Src] = o
	}
	for _, e := range nu {
		o, ok := by[-int64(e.ID)]
		if !ok || o.Season != e.Season || o.Number != e.Number || o.FileSrc == 0 && o.AirDate != e.AirDate {
			return true
		}
	}
	return false
}

// saveOrigins garde les numéros de TMDB qui n'existent pas dans le nouveau découpage (Solo Leveling S01E13 à S01E25) : une release
// qui les porte reste reconnue.
func saveOrigins(q execer, mediaID int64, base, nu []tmdb.Episode) error {
	exists, by := map[[2]int]bool{}, map[int]tmdb.Episode{}
	for _, e := range nu {
		exists[[2]int{e.Season, e.Number}], by[e.ID] = true, e
	}
	al := map[string][2]int{}
	for _, e := range base {
		if n, ok := by[e.ID]; ok && e.Season > 0 && n.Season > 0 && !exists[[2]int{e.Season, e.Number}] {
			al[fmt.Sprintf("%d:%d", e.Season, e.Number)] = [2]int{n.Season, n.Number}
		}
	}
	if len(al) == 0 {
		return nil
	}
	b, err := json.Marshal(al)
	if err != nil {
		return err
	}
	return put(q, originKey(mediaID), string(b))
}

// AlignAll met toutes les séries à la numérotation de leur dossier (voir Align).
func AlignAll(ctx context.Context, db *sql.DB, src Source) (Report, error) {
	var rep Report
	m := modes(db)
	var confirmed string
	_ = db.QueryRow(`SELECT value FROM setting WHERE key='numbering.confirme'`).Scan(&confirmed)
	rows, err := db.QueryContext(ctx, `SELECT id, title, path FROM media m WHERE kind='series' AND tmdb_id>0 ORDER BY sort_title`)
	if err != nil {
		return rep, err
	}
	type ser struct {
		id          int64
		title, path string
	}
	var list []ser
	for rows.Next() {
		var s ser
		if rows.Scan(&s.id, &s.title, &s.path) == nil {
			list = append(list, s)
		}
	}
	rows.Close()
	for _, s := range list {
		if ctx.Err() != nil {
			return rep, ctx.Err()
		}
		changed, err := align(ctx, db, src, s.id, m, confirmed != "" && strings.HasPrefix(s.path, confirmed+"/"))
		switch {
		case errors.Is(err, ErrBusy):
			rep.Waiting = append(rep.Waiting, s.title)
		case err != nil:
			rep.Blocked = append(rep.Blocked, s.title+" ("+err.Error()+")")
		case changed:
			rep.Done = append(rep.Done, s.title)
		}
	}
	_, _ = db.Exec(`DELETE FROM setting WHERE key='numbering.confirme' AND value=?`, confirmed)
	return rep, nil
}

// ToRename : les séries dont les fichiers portent encore les anciens numéros. Gardé en base : un arrêt entre la conversion et le
// renommage est rattrapé au passage suivant.
func ToRename(db *sql.DB) (ids []int64) {
	rows, err := db.Query(`SELECT key FROM setting WHERE key LIKE 'numbering.renommer.%'`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		if rows.Scan(&k) == nil {
			if id, err := strconv.ParseInt(strings.TrimPrefix(k, "numbering.renommer."), 10, 64); err == nil {
				ids = append(ids, id)
			}
		}
	}
	return ids
}

// Renamed : les fichiers de la série portent les nouveaux numéros.
func Renamed(db *sql.DB, mediaID int64) {
	_, _ = db.Exec(`DELETE FROM setting WHERE key=?`, renameKey(mediaID))
}
