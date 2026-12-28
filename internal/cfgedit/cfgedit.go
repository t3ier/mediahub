// Package cfgedit modifie les profils de qualité, formats personnalisés, tailles de qualité et formats de nommage
// directement dans la base de mediahub. Tout est validé avec le vrai moteur de décision avant écriture ;
// la sauvegarde préalable et le journal sont gérés par l'appelant (web).
package cfgedit

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"mediahub/internal/decision"
	"mediahub/internal/naming"
)

type obj = map[string]any

func load(db *sql.DB, q string, args ...any) (obj, error) {
	var raw string
	if err := db.QueryRow(q, args...).Scan(&raw); err != nil {
		return nil, err
	}
	var o obj
	return o, json.Unmarshal([]byte(raw), &o)
}

func num(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	}
	return 0
}

// ---------- profils ----------

type ProfileUpdate struct {
	QualityMode                       string // "", "definition" ou "score"
	DownGap, UpGap, Floor, PackShare  int
	Name                              string
	UpgradeAllowed                    bool
	Cutoff                            int
	CutoffScore, MinScore, MinUpgrade int
	Allowed                           map[int]bool // identifiant d'élément de premier niveau → autorisé
	Scores                            map[int]int  // identifiant de format → score
}

// ItemID : identifiant d'un élément de premier niveau (qualité ou groupe).
func ItemID(it obj) int {
	if q, ok := it["quality"].(obj); ok {
		return int(num(q["id"]))
	}
	return int(num(it["id"]))
}

func setAllowed(it obj, v bool) {
	it["allowed"] = v
	if sub, ok := it["items"].([]any); ok {
		for _, s := range sub {
			if m, ok := s.(obj); ok {
				m["allowed"] = v
			}
		}
	}
}

// qualityOrder classe une qualité par nom : résolution d'abord, puis source (Remux > Bluray > WEB-DL > WEBRip > HDTV > DVD).
func qualityOrder(name string) int {
	n := strings.ToLower(name)
	res := 0
	switch {
	case strings.Contains(n, "2160"):
		res = 4
	case strings.Contains(n, "1080"), strings.Contains(n, "raw-hd"), strings.Contains(n, "br-disk"):
		res = 3
	case strings.Contains(n, "720"):
		res = 2
	case strings.Contains(n, "480"), strings.Contains(n, "576"), strings.Contains(n, "sdtv"), strings.Contains(n, "dvd"), strings.Contains(n, "regional"):
		res = 1
	}
	src := 0
	switch {
	case strings.Contains(n, "remux"):
		src = 6
	case strings.Contains(n, "bluray"), strings.Contains(n, "br-disk"):
		src = 5
	case strings.Contains(n, "webdl"), strings.Contains(n, "web-dl"):
		src = 4
	case strings.Contains(n, "webrip"):
		src = 3
	case strings.Contains(n, "raw-hd"):
		src = 3
	case strings.Contains(n, "hdtv"):
		src = 2
	case strings.Contains(n, "dvd"), strings.Contains(n, "sdtv"):
		src = 1
	}
	return res*10 + src
}

// Ungroup met les groupes de qualités à plat (une ligne par qualité, du moins bon au meilleur) et ramène le seuil
// sur une qualité si c'était un groupe (la moins bonne du groupe : toute qualité du groupe le satisfaisait).
func Ungroup(o obj) {
	items, _ := o["items"].([]any)
	type flat struct {
		it   obj
		rank int
	}
	var out []flat
	groupCut := map[int]int{} // identifiant de groupe → identifiant de sa moins bonne qualité
	for _, x := range items {
		it, _ := x.(obj)
		sub, isGroup := it["items"].([]any)
		if q, ok := it["quality"].(obj); ok && len(sub) == 0 {
			out = append(out, flat{it, qualityOrder(fmt.Sprint(q["name"]))})
			continue
		}
		if !isGroup {
			continue
		}
		allowed, _ := it["allowed"].(bool)
		low, lowRank := 0, 1<<30
		var members []flat
		for _, m := range sub {
			mi, _ := m.(obj)
			q, ok := mi["quality"].(obj)
			if !ok {
				continue
			}
			if a, _ := mi["allowed"].(bool); a {
				allowed = true
			}
			r := qualityOrder(fmt.Sprint(q["name"]))
			if r < lowRank {
				low, lowRank = int(num(q["id"])), r
			}
			members = append(members, flat{obj{"quality": q, "items": []any{}}, r})
		}
		for _, f := range members {
			f.it["allowed"] = allowed
			out = append(out, f)
		}
		groupCut[int(num(it["id"]))] = low
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].rank < out[j].rank })
	res := make([]any, len(out))
	for i, f := range out {
		res[i] = f.it
	}
	o["items"] = res
	if q, ok := groupCut[int(num(o["cutoff"]))]; ok {
		o["cutoff"] = q
	}
}

func SaveProfile(db *sql.DB, app string, id int, u ProfileUpdate) error {
	o, err := load(db, `SELECT raw FROM quality_profile WHERE app=? AND src_id=?`, app, id)
	if err != nil {
		return fmt.Errorf("profil introuvable")
	}
	Ungroup(o)
	name := strings.TrimSpace(u.Name)
	if name == "" {
		return errors.New("le nom du profil est obligatoire")
	}
	if n := 0; db.QueryRow(`SELECT COUNT(*) FROM quality_profile WHERE app=? AND name=? AND src_id<>?`, app, name, id).Scan(&n) == nil && n > 0 {
		return errors.New("un profil porte déjà ce nom")
	}
	o["name"], o["upgradeAllowed"] = name, u.UpgradeAllowed
	switch u.QualityMode {
	case "definition", "score":
		o["mhQualityMode"] = u.QualityMode
	default:
		delete(o, "mhQualityMode")
	}
	if u.DownGap > 0 && u.UpGap <= -u.DownGap {
		return errors.New("la baisse tolérée pour monter de qualité doit rester plus petite que le gain exigé pour descendre, sinon deux releases se remplaceraient sans fin")
	}
	if u.DownGap < 0 || u.PackShare < 0 || u.PackShare > 100 {
		return errors.New("l'écart pour descendre doit être positif et la part d'un pack comprise entre 0 et 100")
	}
	o["mhDownGap"], o["mhUpGap"], o["mhFloor"], o["mhPackShare"] = u.DownGap, u.UpGap, u.Floor, u.PackShare
	o["cutoffFormatScore"], o["minFormatScore"], o["minUpgradeFormatScore"] = u.CutoffScore, u.MinScore, u.MinUpgrade
	items, _ := o["items"].([]any)
	any1 := false
	for _, x := range items {
		it, _ := x.(obj)
		if v, ok := u.Allowed[ItemID(it)]; ok {
			setAllowed(it, v)
		}
		if a, _ := it["allowed"].(bool); a {
			any1 = true
		}
	}
	if !any1 {
		return errors.New("au moins une qualité doit être autorisée")
	}
	// le seuil doit être une qualité autorisée
	okCut := false
	for _, x := range items {
		it, _ := x.(obj)
		if ItemID(it) == u.Cutoff {
			okCut, _ = it["allowed"].(bool)
		}
	}
	if !okCut {
		return errors.New("le seuil doit être une qualité autorisée")
	}
	if u.MinUpgrade > 0 && u.CutoffScore < u.MinScore {
		return errors.New("le score de seuil ne peut pas être inférieur au score minimum")
	}
	o["cutoff"] = u.Cutoff
	fi, _ := o["formatItems"].([]any)
	for _, x := range fi {
		m, _ := x.(obj)
		if s, ok := u.Scores[int(num(m["format"]))]; ok {
			m["score"] = s
		}
	}
	return writeProfile(db, app, id, o)
}

func writeProfile(db *sql.DB, app string, id int, o obj) error {
	b, err := json.Marshal(o)
	if err != nil {
		return err
	}
	if _, err := decision.ParseProfile(b); err != nil {
		return fmt.Errorf("profil invalide : %w", err)
	}
	_, err = db.Exec(`UPDATE quality_profile SET name=?, cutoff=?, cutoff_format_score=?, min_format_score=?, min_upgrade_format_score=?, upgrade_allowed=?, raw=? WHERE app=? AND src_id=?`,
		o["name"], int(num(o["cutoff"])), int(num(o["cutoffFormatScore"])), int(num(o["minFormatScore"])), int(num(o["minUpgradeFormatScore"])), o["upgradeAllowed"], string(b), app, id)
	return err
}

func nextID(db *sql.DB, table, app string) int {
	var m sql.NullInt64
	_ = db.QueryRow(`SELECT MAX(src_id) FROM `+table+` WHERE app=?`, app).Scan(&m)
	return int(m.Int64) + 1
}

// CloneProfile duplique un profil sous un nouveau nom et renvoie son identifiant.
func CloneProfile(db *sql.DB, app string, id int, name string) (int, error) {
	o, err := load(db, `SELECT raw FROM quality_profile WHERE app=? AND src_id=?`, app, id)
	if err != nil {
		return 0, errors.New("profil introuvable")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return 0, errors.New("le nom est obligatoire")
	}
	if n := 0; db.QueryRow(`SELECT COUNT(*) FROM quality_profile WHERE app=? AND name=?`, app, name).Scan(&n) == nil && n > 0 {
		return 0, errors.New("un profil porte déjà ce nom")
	}
	nid := nextID(db, "quality_profile", app)
	o["id"], o["name"] = nid, name
	b, _ := json.Marshal(o)
	if _, err := decision.ParseProfile(b); err != nil {
		return 0, err
	}
	_, err = db.Exec(`INSERT INTO quality_profile(app,src_id,name,cutoff,cutoff_format_score,min_format_score,min_upgrade_format_score,upgrade_allowed,raw) VALUES(?,?,?,?,?,?,?,?,?)`,
		app, nid, name, int(num(o["cutoff"])), int(num(o["cutoffFormatScore"])), int(num(o["minFormatScore"])), int(num(o["minUpgradeFormatScore"])), o["upgradeAllowed"], string(b))
	return nid, err
}

// DeleteProfile refuse si un média utilise encore le profil.
func DeleteProfile(db *sql.DB, app string, id int) error {
	kind := map[string]string{"sonarr": "series", "radarr": "movie"}[app]
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM media WHERE kind=? AND quality_profile_id=?`, kind, id).Scan(&n)
	if n > 0 {
		return fmt.Errorf("%d média(s) utilisent ce profil : changez-leur d'abord de profil", n)
	}
	_, err := db.Exec(`DELETE FROM quality_profile WHERE app=? AND src_id=?`, app, id)
	return err
}

// ---------- formats personnalisés ----------

type SpecUpdate struct {
	Value            string
	Negate, Required bool
	Delete           bool
}

type FormatUpdate struct {
	Name          string
	IncludeRename bool
	Specs         []SpecUpdate // dans l'ordre des spécifications existantes
	NewRegex      string       // ajoute une spécification « titre de release » (vide = rien)
}

func validateFormat(b []byte) error {
	_, err := decision.NewEngine([][]byte{b})
	return err
}

// saveFormatApp enregistre le format d'une seule application (voir SaveFormat, qui tient les deux copies alignées).
func saveFormatApp(db *sql.DB, app string, id int, u FormatUpdate) error {
	o, err := load(db, `SELECT raw FROM custom_format WHERE app=? AND src_id=?`, app, id)
	if err != nil {
		return errors.New("format introuvable")
	}
	name := strings.TrimSpace(u.Name)
	if name == "" {
		return errors.New("le nom est obligatoire")
	}
	if n := 0; db.QueryRow(`SELECT COUNT(*) FROM custom_format WHERE app=? AND name=? AND src_id<>?`, app, name, id).Scan(&n) == nil && n > 0 {
		return errors.New("un format porte déjà ce nom")
	}
	o["name"], o["includeCustomFormatWhenRenaming"] = name, u.IncludeRename
	specs, _ := o["specifications"].([]any)
	var kept []any
	for i, x := range specs {
		sp, _ := x.(obj)
		if i < len(u.Specs) {
			s := u.Specs[i]
			if s.Delete {
				continue
			}
			sp["negate"], sp["required"] = s.Negate, s.Required
			if fields, _ := sp["fields"].([]any); len(fields) > 0 {
				f, _ := fields[0].(obj)
				switch f["type"] {
				case "textbox":
					f["value"] = s.Value
				case "number":
					var v float64
					if _, err := fmt.Sscanf(strings.TrimSpace(s.Value), "%g", &v); err != nil {
						return fmt.Errorf("valeur numérique invalide : %q", s.Value)
					}
					f["value"] = v
				}
			}
		}
		kept = append(kept, sp)
	}
	if strings.TrimSpace(u.NewRegex) != "" {
		kept = append(kept, obj{"name": "Titre", "implementation": "ReleaseTitleSpecification", "implementationName": "Release Title", "negate": false, "required": false,
			"fields": []any{obj{"name": "value", "type": "textbox", "label": "Regular Expression", "value": strings.TrimSpace(u.NewRegex)}}})
	}
	if len(kept) == 0 {
		return errors.New("un format doit avoir au moins une condition")
	}
	o["specifications"] = kept
	b, _ := json.Marshal(o)
	if err := validateFormat(b); err != nil {
		return fmt.Errorf("format invalide : %w", err)
	}
	_, err = db.Exec(`UPDATE custom_format SET name=?, raw=? WHERE app=? AND src_id=?`, name, string(b), app, id)
	if err != nil {
		return err
	}
	return syncProfileNames(db, app, id, name)
}

// syncProfileNames : garde les noms de format affichés dans les profils à jour.
func syncProfileNames(db *sql.DB, app string, fid int, name string) error {
	return eachProfile(db, app, func(o obj) bool {
		ch := false
		fi, _ := o["formatItems"].([]any)
		for _, x := range fi {
			if m, _ := x.(obj); int(num(m["format"])) == fid && m["name"] != name {
				m["name"], ch = name, true
			}
		}
		return ch
	})
}

func eachProfile(db *sql.DB, app string, f func(obj) bool) error {
	rows, err := db.Query(`SELECT src_id, raw FROM quality_profile WHERE app=?`, app)
	if err != nil {
		return err
	}
	type pr struct {
		id int
		o  obj
	}
	var all []pr
	for rows.Next() {
		var id int
		var raw string
		var o obj
		if rows.Scan(&id, &raw) == nil && json.Unmarshal([]byte(raw), &o) == nil {
			all = append(all, pr{id, o})
		}
	}
	rows.Close()
	for _, p := range all {
		if f(p.o) {
			if err := writeProfile(db, app, p.id, p.o); err != nil {
				return err
			}
		}
	}
	return nil
}

// cloneFormatApp duplique un format d'une application (score 0 dans tous ses profils) et renvoie son identifiant.
func cloneFormatApp(db *sql.DB, app string, id int, name string) (int, error) {
	o, err := load(db, `SELECT raw FROM custom_format WHERE app=? AND src_id=?`, app, id)
	if err != nil {
		return 0, errors.New("format introuvable")
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return 0, errors.New("le nom est obligatoire")
	}
	if n := 0; db.QueryRow(`SELECT COUNT(*) FROM custom_format WHERE app=? AND name=?`, app, name).Scan(&n) == nil && n > 0 {
		return 0, errors.New("un format porte déjà ce nom")
	}
	nid := nextID(db, "custom_format", app)
	o["id"], o["name"] = nid, name
	b, _ := json.Marshal(o)
	if err := validateFormat(b); err != nil {
		return 0, err
	}
	if _, err := db.Exec(`INSERT INTO custom_format(app,src_id,name,raw) VALUES(?,?,?,?)`, app, nid, name, string(b)); err != nil {
		return 0, err
	}
	return nid, eachProfile(db, app, func(p obj) bool {
		fi, _ := p["formatItems"].([]any)
		p["formatItems"] = append(fi, obj{"format": nid, "name": name, "score": 0})
		return true
	})
}

// deleteFormatApp retire le format d'une application et son score de tous ses profils.
func deleteFormatApp(db *sql.DB, app string, id int) error {
	if _, err := db.Exec(`DELETE FROM custom_format WHERE app=? AND src_id=?`, app, id); err != nil {
		return err
	}
	return eachProfile(db, app, func(p obj) bool {
		fi, _ := p["formatItems"].([]any)
		var out []any
		for _, x := range fi {
			if m, _ := x.(obj); int(num(m["format"])) != id {
				out = append(out, x)
			}
		}
		if len(out) == len(fi) {
			return false
		}
		p["formatItems"] = out
		return true
	})
}

// ---------- tailles de qualité ----------

type SizeUpdate struct{ Min, Preferred, Max float64 }

func SaveSizes(db *sql.DB, app string, upd map[int]SizeUpdate) error {
	var raw string
	if err := db.QueryRow(`SELECT json FROM arr_config WHERE app=? AND name='qualitydefinition'`, app).Scan(&raw); err != nil {
		return err
	}
	var defs []obj
	if err := json.Unmarshal([]byte(raw), &defs); err != nil {
		return err
	}
	for _, d := range defs {
		q, _ := d["quality"].(obj)
		u, ok := upd[int(num(q["id"]))]
		if !ok {
			continue
		}
		if u.Min < 0 || u.Preferred < 0 || u.Max < 0 {
			return errors.New("les tailles ne peuvent pas être négatives")
		}
		if u.Max != 0 && (u.Min > u.Max || u.Preferred > u.Max) {
			return fmt.Errorf("%v : la taille minimale et la taille préférée ne peuvent pas dépasser la maximale", d["title"])
		}
		if u.Preferred != 0 && u.Preferred < u.Min {
			return fmt.Errorf("%v : la taille préférée ne peut pas être sous la minimale", d["title"])
		}
		d["minSize"], d["preferredSize"] = u.Min, any(u.Preferred)
		if u.Preferred == 0 {
			d["preferredSize"] = nil // sans préférence, comme dans Sonarr et Radarr
		}
		if u.Max == 0 {
			d["maxSize"] = nil
		} else {
			d["maxSize"] = u.Max
		}
	}
	b, _ := json.Marshal(defs)
	if _, err := decision.ParseQualitySizes(b); err != nil {
		return err
	}
	_, err := db.Exec(`UPDATE arr_config SET json=? WHERE app=? AND name='qualitydefinition'`, string(b), app)
	return err
}

// ---------- nommage ----------

var NamingFields = []string{"standardEpisodeFormat", "dailyEpisodeFormat", "animeEpisodeFormat", "seriesFolderFormat", "seasonFolderFormat", "specialsFolderFormat"}

// SaveNaming modifie les formats de nommage de Sonarr (clé → valeur). Valide en construisant un exemple.
func SaveNaming(db *sql.DB, values map[string]string) error {
	o, err := load(db, `SELECT json FROM arr_config WHERE app='sonarr' AND name='config_naming'`)
	if err != nil {
		return err
	}
	for _, k := range NamingFields {
		if v, ok := values[k]; ok {
			if strings.TrimSpace(v) == "" {
				return fmt.Errorf("%s ne peut pas être vide", k)
			}
			o[k] = v
		}
	}
	if v, ok := values["renameEpisodes"]; ok { // « 1 » : les épisodes sont renommés à l'import
		o["renameEpisodes"] = v == "1"
	}
	b, _ := json.Marshal(o)
	if _, err := Preview(string(b)); err != nil {
		return err
	}
	_, err = db.Exec(`UPDATE arr_config SET json=? WHERE app='sonarr' AND name='config_naming'`, string(b))
	return err
}

// Preview construit un nom d'exemple avec la configuration de nommage donnée (JSON Sonarr).
func Preview(configJSON string) (string, error) {
	var c struct {
		Colon       int    `json:"colonReplacementFormat"`
		CustomColon string `json:"customColonReplacementFormat"`
		Multi       int    `json:"multiEpisodeStyle"`
		Replace     bool   `json:"replaceIllegalCharacters"`
		Std         string `json:"standardEpisodeFormat"`
		Anime       string `json:"animeEpisodeFormat"`
		Season      string `json:"seasonFolderFormat"`
		Specials    string `json:"specialsFolderFormat"`
	}
	if err := json.Unmarshal([]byte(configJSON), &c); err != nil {
		return "", err
	}
	cfg := naming.Config{ColonReplacementFormat: c.Colon, CustomColonReplacementFormat: c.CustomColon, MultiEpisodeStyle: c.Multi, ReplaceIllegalCharacters: c.Replace,
		StandardEpisodeFormat: c.Std, AnimeEpisodeFormat: c.Anime, SeasonFolderFormat: c.Season, SpecialsFolderFormat: c.Specials}
	return cfg.Build(naming.Series{Title: "Ma Série", Year: 2020}, []naming.Episode{{Season: 1, Number: 2, Title: "Titre de l'épisode"}},
		naming.File{QualityName: "WEBDL-1080p", ReleaseGroup: "GROUPE", Extension: ".mkv"})
}

// SortedProfiles : (id, nom) des profils d'une application, triés par nom.
func SortedProfiles(db *sql.DB, app string) [][2]any {
	rows, _ := db.Query(`SELECT src_id, name FROM quality_profile WHERE app=?`, app)
	var out [][2]any
	for rows != nil && rows.Next() {
		var id int
		var n string
		if rows.Scan(&id, &n) == nil {
			out = append(out, [2]any{id, n})
		}
	}
	if rows != nil {
		rows.Close()
	}
	sort.Slice(out, func(i, j int) bool { return out[i][1].(string) < out[j][1].(string) })
	return out
}
