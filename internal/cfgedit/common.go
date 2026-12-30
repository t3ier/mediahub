package cfgedit

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
)

// Formats personnalisés communs aux séries et aux films.
//
// Le moteur de décision garde une liste de formats par application, parce que Sonarr et Radarr ne codent pas la source
// d'une release de la même façon (WEB-DL vaut 3 d'un côté et 7 de l'autre ; le « remux » est une source pour les séries
// et un modificateur de qualité pour les films). Un format commun est donc enregistré deux fois, une par application,
// sous le même nom, la seconde copie étant la traduction de la première. Toute modification passe par ce fichier, qui
// maintient les deux copies équivalentes.

var apps = []string{"sonarr", "radarr"}

func otherApp(app string) string {
	if app == "sonarr" {
		return "radarr"
	}
	return "sonarr"
}

// Codes de source propres à chaque application, ramenés à un mot commun.
var (
	sonarrSource   = map[int]string{1: "tv", 2: "rawhd", 3: "webdl", 4: "webrip", 5: "dvd", 6: "bluray", 7: "remux"}
	radarrSource   = map[int]string{1: "cam", 2: "telesync", 3: "telecine", 4: "workprint", 5: "dvd", 6: "tv", 7: "webdl", 8: "webrip", 9: "bluray"}
	radarrModifier = map[int]string{1: "regional", 2: "screener", 3: "rawhd", 4: "brdisk", 5: "remux"}
)

func reverse(m map[int]string) map[string]int {
	out := map[string]int{}
	for k, v := range m {
		out[v] = k
	}
	return out
}

const origineKey = "mediahubOrigine" // condition sans équivalent dans l'autre application : on garde l'original pour le retour
const neverMatch = `(?!)`

func deepCopy(o obj) obj {
	b, _ := json.Marshal(o)
	var out obj
	_ = json.Unmarshal(b, &out)
	return out
}

func specValue(sp obj) (any, bool) {
	fields, _ := sp["fields"].([]any)
	for _, x := range fields {
		if f, _ := x.(obj); f["name"] == "value" {
			return f["value"], true
		}
	}
	return nil, false
}

func setSpecValue(sp obj, v any) {
	fields, _ := sp["fields"].([]any)
	for _, x := range fields {
		if f, _ := x.(obj); f["name"] == "value" {
			f["value"] = v
		}
	}
}

// qualityWord : le mot commun d'une condition de source ou de modificateur (« » si la condition n'en est pas une).
func qualityWord(sp obj, app string) string {
	v, _ := specValue(sp)
	n := int(num(v))
	switch sp["implementation"] {
	case "SourceSpecification":
		if app == "sonarr" {
			return sonarrSource[n]
		}
		return radarrSource[n]
	case "QualityModifierSpecification":
		if app == "radarr" {
			return radarrModifier[n]
		}
	}
	return ""
}

// translateSpec traduit une condition d'une application vers l'autre. Une condition sans équivalent devient une
// condition qui ne correspond jamais (une série n'est jamais un « telesync ») et garde l'original pour le retour.
func translateSpec(sp obj, from, to string) obj {
	if o, ok := sp[origineKey].(obj); ok {
		if o["app"] == to {
			if orig, ok := o["spec"].(obj); ok {
				out := deepCopy(orig)
				out["negate"], out["required"] = sp["negate"], sp["required"]
				return out
			}
		}
		return deepCopy(sp)
	}
	impl, _ := sp["implementation"].(string)
	if impl != "SourceSpecification" && impl != "QualityModifierSpecification" {
		return deepCopy(sp)
	}
	word := qualityWord(sp, from)
	out := deepCopy(sp)
	set := func(impl, label string, v int) obj {
		out["implementation"], out["implementationName"] = impl, label
		setSpecValue(out, v)
		return out
	}
	if to == "sonarr" {
		if v, ok := reverse(sonarrSource)[word]; ok && word != "" {
			return set("SourceSpecification", "Source", v)
		}
	} else {
		if v, ok := reverse(radarrModifier)[word]; ok && (word == "remux" || word == "rawhd") {
			return set("QualityModifierSpecification", "Quality Modifier", v)
		}
		if v, ok := reverse(radarrSource)[word]; ok && word != "" {
			return set("SourceSpecification", "Source", v)
		}
	}
	return obj{"name": sp["name"], "implementation": "ReleaseTitleSpecification", "implementationName": "Release Title",
		"negate": sp["negate"], "required": sp["required"],
		"fields":   []any{obj{"name": "value", "type": "origine", "label": "Sans équivalent", "value": neverMatch}},
		origineKey: obj{"app": from, "spec": deepCopy(sp)}}
}

// translateFormat : la copie d'un format pour l'autre application (identifiant à fixer par l'appelant).
func translateFormat(o obj, from, to string) obj {
	out := deepCopy(o)
	specs, _ := o["specifications"].([]any)
	var tr []any
	for _, x := range specs {
		if sp, ok := x.(obj); ok {
			tr = append(tr, translateSpec(sp, from, to))
		}
	}
	out["specifications"] = tr
	return out
}

// signature : ce qu'un format reconnaît, indépendamment de l'application, de l'ordre et du nom de ses conditions.
// Deux formats de même signature prennent les mêmes décisions.
func signature(o obj, app string) string {
	specs, _ := o["specifications"].([]any)
	var keys []string
	for _, x := range specs {
		sp, _ := x.(obj)
		if sp == nil {
			continue
		}
		src := app
		if or, ok := sp[origineKey].(obj); ok {
			if orig, ok := or["spec"].(obj); ok {
				a, _ := or["app"].(string)
				neg, req := sp["negate"], sp["required"]
				sp, src = deepCopy(orig), a
				sp["negate"], sp["required"] = neg, req
			}
		}
		k := fmt.Sprint(sp["implementation"])
		if w := qualityWord(sp, src); w != "" {
			k = "qualite:" + w
		} else if k == "SourceSpecification" || k == "QualityModifierSpecification" {
			v, _ := specValue(sp)
			k = fmt.Sprintf("%s:%s:%v", src, k, v) // code inconnu : propre à son application
		} else {
			fields, _ := sp["fields"].([]any)
			for _, y := range fields {
				if f, _ := y.(obj); f != nil {
					b, _ := json.Marshal(f["value"])
					k += fmt.Sprintf("|%v=%s", f["name"], b)
				}
			}
		}
		keys = append(keys, fmt.Sprintf("%s|neg=%v|req=%v", k, sp["negate"] == true, sp["required"] == true))
	}
	sort.Strings(keys)
	keys = slices.Compact(keys) // une condition répétée à l'identique ne change rien à ce que le format reconnaît
	return strings.Join(keys, "\n") + fmt.Sprintf("\nrenommage=%v", o["includeCustomFormatWhenRenaming"] == true)
}

type fmtRec struct {
	id  int
	raw obj
}

func loadFormats(db *sql.DB, app string) (map[string]fmtRec, error) {
	rows, err := db.Query(`SELECT src_id, name, raw FROM custom_format WHERE app=?`, app)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]fmtRec{}
	for rows.Next() {
		var id int
		var name, raw string
		var o obj
		if err := rows.Scan(&id, &name, &raw); err != nil {
			return nil, err
		}
		if json.Unmarshal([]byte(raw), &o) != nil {
			return nil, fmt.Errorf("format %q illisible", name)
		}
		out[name] = fmtRec{id, o}
	}
	return out, rows.Err()
}

// twinOf : l'identifiant du même format dans l'autre application (0 = aucun).
func twinOf(db *sql.DB, app string, id int) int {
	var name string
	var tid int
	if db.QueryRow(`SELECT name FROM custom_format WHERE app=? AND src_id=?`, app, id).Scan(&name) != nil {
		return 0
	}
	_ = db.QueryRow(`SELECT src_id FROM custom_format WHERE app=? AND name=?`, otherApp(app), name).Scan(&tid)
	return tid
}

// insertFormat ajoute un format à une application, avec un score de 0 dans tous ses profils.
func insertFormat(db *sql.DB, app, name string, o obj) (int, error) {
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

func renameFormat(db *sql.DB, app string, id int, o obj, name string) error {
	o["name"] = name
	b, _ := json.Marshal(o)
	if _, err := db.Exec(`UPDATE custom_format SET name=?, raw=? WHERE app=? AND src_id=?`, name, string(b), app, id); err != nil {
		return err
	}
	return syncProfileNames(db, app, id, name)
}

// MergeReport : ce que la mise en commun a fait.
type MergeReport struct {
	Same    int      // déjà identiques des deux côtés
	Copied  []string // présents d'un seul côté : copiés de l'autre (score 0 dans ses profils)
	Renamed []string // même nom mais contenu différent : gardés tous les deux, sous deux noms
}

// MergeFormats met les formats personnalisés en commun entre les séries et les films, sans changer aucune décision :
//   - un format présent d'un seul côté est copié de l'autre, avec un score de 0 dans tous ses profils ;
//   - deux formats de même nom et de même contenu restent tels quels ;
//   - deux formats de même nom mais de contenu différent sont gardés tous les deux, renommés « nom (séries) » et
//     « nom (films) », puis copiés chacun de l'autre côté.
//
// L'opération peut être relancée : elle ne fait plus rien une fois les deux listes alignées.
func MergeFormats(db *sql.DB) (MergeReport, error) {
	var rep MergeReport
	lists := map[string]map[string]fmtRec{}
	for _, app := range apps {
		l, err := loadFormats(db, app)
		if err != nil {
			return rep, err
		}
		lists[app] = l
	}
	suffix := map[string]string{"sonarr": " (séries)", "radarr": " (films)"}
	// 1. même nom, contenu différent : deux noms
	var names []string
	for n := range lists["sonarr"] {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		s, r := lists["sonarr"][n], lists["radarr"]
		rr, both := r[n]
		if !both {
			continue
		}
		if signature(s.raw, "sonarr") == signature(rr.raw, "radarr") {
			rep.Same++
			continue
		}
		for _, app := range apps {
			rec, nn := lists[app][n], n+suffix[app]
			if _, taken := lists[app][nn]; taken {
				return rep, fmt.Errorf("le format %q existe déjà : mise en commun impossible", nn)
			}
			if err := renameFormat(db, app, rec.id, rec.raw, nn); err != nil {
				return rep, err
			}
			delete(lists[app], n)
			lists[app][nn] = rec
		}
		rep.Renamed = append(rep.Renamed, n)
	}
	// 2. présent d'un seul côté : copie traduite de l'autre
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
			if _, err := insertFormat(db, other, n, translateFormat(lists[app][n].raw, app, other)); err != nil {
				return rep, fmt.Errorf("format %q : %w", n, err)
			}
			rep.Copied = append(rep.Copied, n)
		}
	}
	sort.Strings(rep.Copied)
	return rep, nil
}

// syncTwin réécrit la copie de l'autre application à partir du format qui vient d'être modifié.
func syncTwin(db *sql.DB, app string, id, twin int) error {
	if twin == 0 {
		return nil
	}
	o, err := load(db, `SELECT raw FROM custom_format WHERE app=? AND src_id=?`, app, id)
	if err != nil {
		return err
	}
	other := otherApp(app)
	t := translateFormat(o, app, other)
	t["id"] = twin
	name, _ := o["name"].(string)
	b, _ := json.Marshal(t)
	if err := validateFormat(b); err != nil {
		return fmt.Errorf("format invalide pour %s : %w", other, err)
	}
	if _, err := db.Exec(`UPDATE custom_format SET name=?, raw=? WHERE app=? AND src_id=?`, name, string(b), other, twin); err != nil {
		return err
	}
	return syncProfileNames(db, other, twin, name)
}

// SaveFormat enregistre un format et reporte la modification sur sa copie de l'autre application.
func SaveFormat(db *sql.DB, app string, id int, u FormatUpdate) error {
	twin := twinOf(db, app, id)
	if twin != 0 {
		name := strings.TrimSpace(u.Name)
		if n := 0; db.QueryRow(`SELECT COUNT(*) FROM custom_format WHERE app=? AND name=? AND src_id<>?`, otherApp(app), name, twin).Scan(&n) == nil && n > 0 {
			return errors.New("un format porte déjà ce nom")
		}
	}
	if err := saveFormatApp(db, app, id, u); err != nil {
		return err
	}
	return syncTwin(db, app, id, twin)
}

// CreateFormat ajoute un format des deux côtés (score 0 dans tous les profils), avec une première condition sur le titre, et
// renvoie son identifiant côté séries.
func CreateFormat(db *sql.DB, name, regex string) (int, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return 0, errors.New("le nom est obligatoire")
	}
	if strings.TrimSpace(regex) == "" {
		return 0, errors.New("un format doit avoir au moins une condition")
	}
	if n := 0; db.QueryRow(`SELECT COUNT(*) FROM custom_format WHERE name=?`, name).Scan(&n) == nil && n > 0 {
		return 0, errors.New("un format porte déjà ce nom")
	}
	o := obj{"includeCustomFormatWhenRenaming": false, "specifications": []any{titleSpec(regex)}}
	twin := translateFormat(o, "sonarr", "radarr")
	id, err := insertFormat(db, "sonarr", name, o)
	if err != nil {
		return 0, err
	}
	_, err = insertFormat(db, "radarr", name, twin)
	return id, err
}

// CloneFormat duplique un format des deux côtés (score 0 dans tous les profils) et renvoie l'identifiant de la copie
// dans l'application demandée.
func CloneFormat(db *sql.DB, app string, id int, name string) (int, error) {
	twin := twinOf(db, app, id)
	name = strings.TrimSpace(name)
	if twin != 0 {
		if n := 0; db.QueryRow(`SELECT COUNT(*) FROM custom_format WHERE app=? AND name=?`, otherApp(app), name).Scan(&n) == nil && n > 0 {
			return 0, errors.New("un format porte déjà ce nom")
		}
	}
	nid, err := cloneFormatApp(db, app, id, name)
	if err != nil || twin == 0 {
		return nid, err
	}
	o, err := load(db, `SELECT raw FROM custom_format WHERE app=? AND src_id=?`, app, nid)
	if err != nil {
		return nid, err
	}
	_, err = insertFormat(db, otherApp(app), name, translateFormat(o, app, otherApp(app)))
	return nid, err
}

// DeleteFormat retire le format, et son score de tous les profils, des deux côtés.
func DeleteFormat(db *sql.DB, app string, id int) error {
	twin := twinOf(db, app, id)
	if err := deleteFormatApp(db, app, id); err != nil {
		return err
	}
	if twin == 0 {
		return nil
	}
	return deleteFormatApp(db, otherApp(app), twin)
}

var qualityLabels = map[string]string{"tv": "TV", "rawhd": "Raw-HD", "webdl": "WEB-DL", "webrip": "WEBRip", "dvd": "DVD", "bluray": "Blu-ray", "remux": "Remux",
	"cam": "CAM", "telesync": "Telesync", "telecine": "Telecine", "workprint": "Workprint", "regional": "Régional", "screener": "Screener", "brdisk": "Disque Blu-ray complet"}

// SpecLabel décrit une condition pour l'affichage : son type en français et, pour une source, sa valeur en clair.
// only vaut « films » ou « séries » quand la condition n'a pas d'équivalent pour l'autre type de média.
func SpecLabel(sp map[string]any, app string) (kind, value, only string) {
	src := app
	if or, ok := sp[origineKey].(obj); ok {
		if orig, ok := or["spec"].(obj); ok {
			sp, src = orig, fmt.Sprint(or["app"])
			only = map[string]string{"sonarr": "séries", "radarr": "films"}[src]
		}
	}
	kind = map[string]string{"ReleaseTitleSpecification": "Titre de la release", "ReleaseGroupSpecification": "Groupe", "LanguageSpecification": "Langue",
		"SourceSpecification": "Source", "ResolutionSpecification": "Résolution", "QualityModifierSpecification": "Source"}[fmt.Sprint(sp["implementation"])]
	if kind == "" {
		kind = fmt.Sprint(sp["implementation"])
	}
	if w := qualityWord(sp, src); w != "" {
		return kind, qualityLabels[w], only
	}
	v, _ := specValue(sp)
	if n, ok := v.(float64); ok && n == float64(int(n)) {
		return kind, fmt.Sprint(int(n)), only
	}
	return kind, fmt.Sprint(v), only
}
