package cfgedit

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"

	"mediahub/internal/naming"
	"mediahub/internal/rename"
)

// ---------- dossiers racines ----------

// cleanRoot valide un chemin de dossier racine : absolu, sans « .. », jamais la racine du système.
func cleanRoot(p string) (string, error) {
	p = strings.TrimSpace(strings.ReplaceAll(p, "\\", "/"))
	if p == "" {
		return "", errors.New("le chemin est vide")
	}
	if !strings.HasPrefix(p, "/") && !(len(p) > 2 && p[1] == ':' && p[2] == '/') {
		return "", errors.New("le chemin doit être absolu (commencer par /)")
	}
	for _, part := range strings.Split(p, "/") {
		if part == ".." {
			return "", errors.New("le chemin ne doit pas contenir « .. »")
		}
	}
	p = path.Clean(p)
	if p == "/" || (len(p) == 3 && p[1] == ':') {
		return "", errors.New("la racine du système ne peut pas servir de dossier racine")
	}
	return p, nil
}

func loadRoots(db *sql.DB, app string) ([]obj, bool, error) {
	var raw string
	err := db.QueryRow(`SELECT json FROM arr_config WHERE app=? AND name='rootfolder'`, app).Scan(&raw)
	if err == sql.ErrNoRows {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var l []obj
	return l, true, json.Unmarshal([]byte(raw), &l)
}

func saveRoots(db *sql.DB, app string, l []obj, exists bool) error {
	if l == nil {
		l = []obj{}
	}
	b, _ := json.Marshal(l)
	if !exists {
		_, err := db.Exec(`INSERT INTO arr_config(app,name,json) VALUES(?,'rootfolder',?)`, app, string(b))
		return err
	}
	_, err := db.Exec(`UPDATE arr_config SET json=? WHERE app=? AND name='rootfolder'`, string(b), app)
	return err
}

func samePath(a any, b string) bool {
	s, _ := a.(string)
	return strings.TrimRight(strings.ReplaceAll(s, "\\", "/"), "/") == b
}

// Un dossier racine vaut pour tous les types de média ; il peut être enregistré dans l'une ou l'autre liste (apps).

// hasRoot : le dossier figure dans la liste de cette application.
func hasRoot(db *sql.DB, app, p string) (bool, error) {
	l, _, err := loadRoots(db, app)
	if err != nil {
		return false, err
	}
	for _, o := range l {
		if samePath(o["path"], p) {
			return true, nil
		}
	}
	return false, nil
}

// AddRoot ajoute un dossier racine.
func AddRoot(db *sql.DB, p string) (string, error) {
	p, err := cleanRoot(p)
	if err != nil {
		return "", err
	}
	for _, app := range apps {
		if there, err := hasRoot(db, app, p); err != nil {
			return "", err
		} else if there {
			return "", errors.New("ce dossier racine existe déjà")
		}
	}
	l, exists, err := loadRoots(db, apps[0])
	if err != nil {
		return "", err
	}
	id := 0
	for _, o := range l {
		id = max(id, int(num(o["id"])))
	}
	return p, saveRoots(db, apps[0], append(l, obj{"id": id + 1, "path": p}), exists)
}

// RootUsage : nombre de médias rangés dans un dossier racine.
func RootUsage(db *sql.DB, p string) int {
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM media WHERE path=? OR path LIKE ? || '/%'`, p, p).Scan(&n)
	return n
}

// DeleteRoot retire un dossier racine. Refusé tant que des médias y sont rangés : rien n'est jamais supprimé du disque.
func DeleteRoot(db *sql.DB, p string) error {
	p = strings.TrimRight(strings.ReplaceAll(p, "\\", "/"), "/")
	found := false
	for _, app := range apps {
		there, err := hasRoot(db, app, p)
		if err != nil {
			return err
		}
		found = found || there
	}
	if !found {
		return errors.New("dossier racine introuvable")
	}
	if n := RootUsage(db, p); n > 0 {
		return fmt.Errorf("%d média(s) sont rangés dans ce dossier : déplace-les d'abord (fiche du média, « Fichiers et dossier »)", n)
	}
	for _, app := range apps {
		l, exists, err := loadRoots(db, app)
		if err != nil {
			return err
		}
		if !exists {
			continue
		}
		kept := l[:0]
		for _, o := range l {
			if !samePath(o["path"], p) {
				kept = append(kept, o)
			}
		}
		if err := saveRoots(db, app, kept, exists); err != nil {
			return err
		}
	}
	return nil
}

// UpdateRoot change le chemin d'un dossier racine. Les médias qui y sont rangés suivent dans la base ; aucun fichier
// n'est déplacé (à utiliser quand le dossier a été renommé ou remonté ailleurs sur le serveur).
func UpdateRoot(db *sql.DB, old, p string) (string, int, error) {
	old = strings.TrimRight(strings.ReplaceAll(old, "\\", "/"), "/")
	p, err := cleanRoot(p)
	if err != nil {
		return "", 0, err
	}
	if p == old {
		return p, 0, errors.New("le chemin est identique")
	}
	changed := map[string]string{}
	for _, app := range apps {
		if there, err := hasRoot(db, app, p); err != nil {
			return "", 0, err
		} else if there {
			return "", 0, errors.New("ce dossier racine existe déjà")
		}
		l, _, err := loadRoots(db, app)
		if err != nil {
			return "", 0, err
		}
		for _, o := range l {
			if samePath(o["path"], old) {
				o["path"] = p
				b, _ := json.Marshal(l)
				changed[app] = string(b)
			}
		}
	}
	if len(changed) == 0 {
		return "", 0, errors.New("dossier racine introuvable")
	}
	tx, err := db.Begin()
	if err != nil {
		return "", 0, err
	}
	defer tx.Rollback()
	for app, l := range changed {
		if _, err := tx.Exec(`UPDATE arr_config SET json=? WHERE app=? AND name='rootfolder'`, l, app); err != nil {
			return "", 0, err
		}
	}
	res, err := tx.Exec(`UPDATE media SET path = ? || substr(path, ?), root_folder = ?,
		raw = json_set(CASE WHEN json_valid(raw) THEN raw ELSE '{}' END, '$.path', ? || substr(path, ?), '$.rootFolderPath', ?)
		WHERE path=? OR path LIKE ? || '/%'`, p, len([]rune(old))+1, p, p, len([]rune(old))+1, p, old, old)
	if err != nil {
		return "", 0, err
	}
	n, _ := res.RowsAffected()
	return p, int(n), tx.Commit()
}

// ---------- nommage des films ----------

// SaveMovieNaming enregistre le nommage des films (config_naming de Radarr), validé en construisant un exemple.
func SaveMovieNaming(db *sql.DB, renameMovies bool, format string) error {
	format = strings.TrimSpace(format)
	if format == "" {
		return errors.New("le format du nom de fichier ne peut pas être vide")
	}
	o, err := load(db, `SELECT json FROM arr_config WHERE app='radarr' AND name='config_naming'`)
	exists := err == nil
	if err != nil && err != sql.ErrNoRows {
		return err
	}
	if o == nil {
		o = obj{"replaceIllegalCharacters": true, "colonReplacementFormat": "smart"}
	}
	o["renameMovies"], o["standardMovieFormat"] = renameMovies, format
	b, _ := json.Marshal(o)
	if _, err := PreviewMovie(string(b)); err != nil {
		return err
	}
	if !exists {
		_, err = db.Exec(`INSERT INTO arr_config(app,name,json) VALUES('radarr','config_naming',?)`, string(b))
		return err
	}
	_, err = db.Exec(`UPDATE arr_config SET json=? WHERE app='radarr' AND name='config_naming'`, string(b))
	return err
}

// PreviewMovie construit un nom de film d'exemple avec la configuration de nommage donnée (JSON Radarr).
func PreviewMovie(configJSON string) (string, error) {
	c := rename.ParseMovieConfig(configJSON)
	return c.Naming.BuildMovie(c.Format, naming.Movie{Title: "Mon Film : le retour", Year: 2020, TmdbID: 12345},
		naming.File{QualityName: "Bluray-1080p", ReleaseGroup: "GROUPE", Extension: ".mkv",
			MediaInfo: naming.MediaInfo{VideoCodec: "x265", AudioCodec: "EAC3", AudioChannels: "5.1", AudioLanguages: "fre/eng"}})
}
