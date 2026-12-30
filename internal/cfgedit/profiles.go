package cfgedit

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// Profils de qualité communs aux séries et aux films.
//
// Comme pour les formats (common.go), le moteur garde une liste par application, parce que Sonarr et Radarr ne numérotent
// pas les qualités de la même façon (20 est le « remux 1080p » d'un côté, le « Bluray 480p » de l'autre). Un profil commun
// est donc enregistré deux fois sous le même nom, la seconde copie étant la traduction de la première. La copie des films,
// qui connaît toutes les qualités, est celle que l'interface modifie ; celle des séries en découle.

const communKey = "mhCommun" // profil dont les deux copies sont liées par leur nom

type profRec struct {
	id  int
	raw obj
}

func loadProfiles(db *sql.DB, app string) (map[string]profRec, error) {
	rows, err := db.Query(`SELECT src_id, name, raw FROM quality_profile WHERE app=?`, app)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]profRec{}
	for rows.Next() {
		var id int
		var name, raw string
		var o obj
		if err := rows.Scan(&id, &name, &raw); err != nil {
			return nil, err
		}
		if json.Unmarshal([]byte(raw), &o) != nil {
			return nil, fmt.Errorf("profil %q illisible", name)
		}
		out[name] = profRec{id, o}
	}
	return out, rows.Err()
}

// ProfileTwin : l'identifiant du même profil dans l'autre application (0 : profil sans copie).
func ProfileTwin(db *sql.DB, app string, id int) int {
	const q = ` AND json_extract(raw,'$.` + communKey + `')`
	var name string
	var tid int
	if db.QueryRow(`SELECT name FROM quality_profile WHERE app=? AND src_id=?`+q, app, id).Scan(&name) != nil {
		return 0
	}
	_ = db.QueryRow(`SELECT src_id FROM quality_profile WHERE app=? AND name=?`+q, otherApp(app), name).Scan(&tid)
	return tid
}

// commonQuality : le nom d'une qualité, identique d'une application à l'autre.
func commonQuality(name string) string {
	n := strings.ToLower(name)
	if r, ok := strings.CutSuffix(n, " remux"); ok { // « Bluray-1080p Remux » (séries), « Remux-1080p » (films)
		return "remux-" + strings.TrimPrefix(r, "bluray-")
	}
	return n
}

// qualitiesOf : les qualités connues d'une application, dans l'ordre de sa liste de tailles.
func qualitiesOf(db *sql.DB, app string) ([]obj, error) {
	var raw string
	var defs []obj
	if err := db.QueryRow(`SELECT json FROM arr_config WHERE app=? AND name='qualitydefinition'`, app).Scan(&raw); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	if raw != "" && json.Unmarshal([]byte(raw), &defs) != nil {
		return nil, errors.New("liste des qualités illisible")
	}
	var out []obj
	for _, d := range defs {
		if q, ok := d["quality"].(obj); ok {
			out = append(out, q)
		}
	}
	return out, nil
}

var errNoQualities = errors.New("liste des qualités absente")

// translateProfile : la copie d'un profil pour l'application to (identifiant à fixer par l'appelant). Mêmes qualités, même
// ordre, mêmes seuils, mêmes points par format. Une qualité propre à to est présente, refusée ; une qualité inconnue de to
// disparaît.
func translateProfile(db *sql.DB, o obj, to string) (obj, error) {
	list, err := qualitiesOf(db, to)
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, errNoQualities
	}
	known := map[string]obj{}
	for _, q := range list {
		known[commonQuality(fmt.Sprint(q["name"]))] = q
	}
	out := deepCopy(o)
	used, ids := map[string]bool{}, map[int]int{} // ids : ancien identifiant → nouveau, groupes compris
	var translate func(items []any) []any
	translate = func(items []any) []any {
		tr := []any{}
		for _, x := range items {
			it, _ := x.(obj)
			sub, _ := it["items"].([]any)
			if q, ok := it["quality"].(obj); ok && len(sub) == 0 {
				n := commonQuality(fmt.Sprint(q["name"]))
				if t := known[n]; t != nil && !used[n] {
					used[n], ids[int(num(q["id"]))] = true, int(num(t["id"]))
					tr = append(tr, obj{"quality": t, "items": []any{}, "allowed": it["allowed"] == true})
				}
			} else if sub = translate(sub); len(sub) > 0 {
				ids[int(num(it["id"]))] = int(num(it["id"]))
				it["items"] = sub
				tr = append(tr, it)
			}
		}
		return tr
	}
	src, _ := out["items"].([]any)
	items, missing := translate(src), []any{}
	for _, q := range list {
		if !used[commonQuality(fmt.Sprint(q["name"]))] {
			missing = append(missing, obj{"quality": q, "items": []any{}, "allowed": false})
		}
	}
	out["items"] = append(missing, items...)
	cut, ok := ids[int(num(o["cutoff"]))]
	for i := len(items) - 1; i >= 0 && !ok; i-- { // seuil sans équivalent : la meilleure qualité acceptée
		if it, _ := items[i].(obj); it["allowed"] == true {
			cut, ok = ItemID(it), true
		}
	}
	out["cutoff"] = cut

	points := map[string]any{}
	fi, _ := o["formatItems"].([]any)
	for _, x := range fi {
		if m, _ := x.(obj); m != nil {
			points[fmt.Sprint(m["name"])] = m["score"]
		}
	}
	formats, err := loadFormats(db, to)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(formats))
	for n := range formats {
		names = append(names, n)
	}
	sort.Strings(names)
	fo := []any{}
	for _, n := range names {
		fo = append(fo, obj{"format": formats[n].id, "name": n, "score": num(points[n])})
	}
	out["formatItems"] = fo
	if to == "radarr" && out["language"] == nil {
		out["language"] = obj{"id": -1, "name": "Any"}
	}
	return out, nil
}

// MergeProfiles met les profils en commun, sans changer aucune décision : chaque profil est copié de l'autre côté, les
// médias gardent le leur. Deux profils de même nom qui n'étaient pas liés sont gardés tous les deux, sous deux noms.
// Peut être relancé : ne fait rien une fois les deux listes alignées. À appeler après MergeFormats.
func MergeProfiles(db *sql.DB) (copied, renamed []string, err error) {
	lists := map[string]map[string]profRec{}
	for _, app := range apps {
		if lists[app], err = loadProfiles(db, app); err != nil {
			return nil, nil, err
		}
		if q, err := qualitiesOf(db, app); err != nil || len(q) == 0 {
			return nil, nil, err // rien à traduire tant que les qualités d'un côté sont inconnues
		}
	}
	suffix := map[string]string{"sonarr": " (séries)", "radarr": " (films)"}
	for n, s := range lists["sonarr"] {
		r, both := lists["radarr"][n]
		if !both || s.raw[communKey] == true && r.raw[communKey] == true {
			continue
		}
		for _, app := range apps {
			if _, taken := lists[app][n+suffix[app]]; taken {
				return copied, renamed, fmt.Errorf("le profil %q existe déjà : mise en commun impossible", n+suffix[app])
			}
		}
		for _, app := range apps {
			rec, nn := lists[app][n], n+suffix[app]
			rec.raw["name"] = nn
			delete(rec.raw, communKey)
			if err := writeProfile(db, app, rec.id, rec.raw); err != nil {
				return copied, renamed, err
			}
			delete(lists[app], n)
			lists[app][nn] = rec
		}
		renamed = append(renamed, n)
	}
	for _, app := range apps {
		other := otherApp(app)
		var only []string
		for n := range lists[app] {
			if _, ok := lists[other][n]; !ok {
				only = append(only, n)
			}
		}
		sort.Strings(only)
		for _, n := range only {
			rec := lists[app][n]
			rec.raw[communKey] = true
			t, err := translateProfile(db, rec.raw, other)
			if err == nil {
				_, err = insertProfile(db, other, n, t)
			}
			if err == nil {
				err = writeProfile(db, app, rec.id, rec.raw)
			}
			if err != nil {
				return copied, renamed, fmt.Errorf("profil %q : %w", n, err)
			}
			copied = append(copied, n)
		}
	}
	sort.Strings(copied)
	sort.Strings(renamed)
	return copied, renamed, nil
}

func profileNameTaken(db *sql.DB, app, name string, except int) bool {
	n := 0
	_ = db.QueryRow(`SELECT COUNT(*) FROM quality_profile WHERE app=? AND name=? AND src_id<>?`, app, name, except).Scan(&n)
	return n > 0
}

// SaveProfile enregistre un profil et reporte la modification sur sa copie de l'autre application.
func SaveProfile(db *sql.DB, app string, id int, u ProfileUpdate) error {
	twin, other := ProfileTwin(db, app, id), otherApp(app)
	if twin != 0 && profileNameTaken(db, other, strings.TrimSpace(u.Name), twin) {
		return errors.New("un profil porte déjà ce nom")
	}
	const q = `SELECT raw FROM quality_profile WHERE app=? AND src_id=?`
	before, _ := load(db, q, app, id)
	if err := saveProfileApp(db, app, id, u); err != nil || twin == 0 {
		return err
	}
	o, err := load(db, q, app, id)
	if err == nil {
		var t obj
		if t, err = translateProfile(db, o, other); err == nil {
			t["id"] = twin
			err = writeProfile(db, other, twin, t)
		}
	}
	if err != nil { // les deux copies restent identiques : la première revient à son état d'avant
		_ = writeProfile(db, app, id, before)
	}
	return err
}

// CloneProfile duplique un profil sous un nouveau nom, des deux côtés, et renvoie l'identifiant dans l'application demandée.
func CloneProfile(db *sql.DB, app string, id int, name string) (int, error) {
	o, err := load(db, `SELECT raw FROM quality_profile WHERE app=? AND src_id=?`, app, id)
	if err != nil {
		return 0, errors.New("profil introuvable")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return 0, errors.New("le nom est obligatoire")
	}
	if profileNameTaken(db, app, name, 0) || profileNameTaken(db, otherApp(app), name, 0) {
		return 0, errors.New("un profil porte déjà ce nom")
	}
	var t obj
	if ProfileTwin(db, app, id) != 0 {
		if t, err = translateProfile(db, o, otherApp(app)); err != nil {
			return 0, err
		}
	}
	nid, err := insertProfile(db, app, name, o)
	if err != nil || t == nil {
		return nid, err
	}
	_, err = insertProfile(db, otherApp(app), name, t)
	return nid, err
}

// ProfileUsers : nombre de médias, films et séries, qui utilisent le profil.
func ProfileUsers(db *sql.DB, app string, id int) (n int) {
	kinds := map[string]string{"sonarr": "series", "radarr": "movie"}
	_ = db.QueryRow(`SELECT COUNT(*) FROM media WHERE kind=? AND quality_profile_id=? OR kind=? AND quality_profile_id=?`,
		kinds[app], id, kinds[otherApp(app)], twinOr(db, app, id)).Scan(&n)
	return n
}

// DeleteProfile supprime le profil des deux côtés ; refuse si un média l'utilise encore.
func DeleteProfile(db *sql.DB, app string, id int) error {
	if n := ProfileUsers(db, app, id); n > 0 {
		return fmt.Errorf("%d média(s) utilisent ce profil : changez-leur d'abord de profil", n)
	}
	_, err := db.Exec(`DELETE FROM quality_profile WHERE app=? AND src_id=? OR app=? AND src_id=?`, app, id, otherApp(app), twinOr(db, app, id))
	return err
}

// twinOr : la copie, ou un identifiant qui n'existe pas (0 est aussi « aucun profil » pour un média).
func twinOr(db *sql.DB, app string, id int) int {
	if t := ProfileTwin(db, app, id); t != 0 {
		return t
	}
	return -1
}
