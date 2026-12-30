package cfgedit

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

type IndexerUpdate struct {
	NewName                string // nouveau nom (vide ou identique : inchangé)
	APIKey                 string // Torznab en direct : clé d'API propre à l'indexeur (vide : inchangée)
	NyaaCat, NyaaFilter    string // Nyaa : catégorie (« 1_0 ») et filtre (0, 1 ou 2) ; vides : inchangés
	RSS, Auto, Interactive bool
	Priority               int
	BaseURL, APIPath       string
	Categories             string // « 2000, 5000 »
	SeedMinutes            int
	MinSeeders             int
	Bonus                  int   // points ajoutés au score des releases de cet indexeur
	MultiLanguages         []int // langues contenues dans les releases « MULTi » de cet indexeur (identifiants Sonarr/Radarr)
}

var nyaaCat = regexp.MustCompile(`^[0-9]_[0-9]$`)

func loadIndexers(db *sql.DB, app string) ([]obj, error) {
	var raw string
	if err := db.QueryRow(`SELECT json FROM arr_config WHERE app=? AND name='indexer'`, app).Scan(&raw); err != nil {
		return nil, err
	}
	var l []obj
	return l, json.Unmarshal([]byte(raw), &l)
}

func setField(o obj, name string, v any) {
	fields, _ := o["fields"].([]any)
	for _, x := range fields {
		if f, _ := x.(obj); f["name"] == name {
			f["value"] = v
			return
		}
	}
	o["fields"] = append(fields, obj{"name": name, "value": v})
}

// SaveIndexer modifie un indexeur dans la configuration de Sonarr ET de Radarr (mêmes indexeurs, mêmes réglages), repéré par son nom.
func SaveIndexer(db *sql.DB, name string, u IndexerUpdate) error {
	var cats []int
	for _, p := range strings.Split(u.Categories, ",") {
		if p = strings.TrimSpace(p); p != "" {
			n, err := strconv.Atoi(p)
			if err != nil || n < 1000 || n > 999999 /* les catégories propres à un site dépassent 100000 */ {
				return fmt.Errorf("catégorie invalide : %q", p)
			}
			cats = append(cats, n)
		}
	}
	if u.BaseURL != "" && !strings.HasPrefix(u.BaseURL, "http://") && !strings.HasPrefix(u.BaseURL, "https://") {
		return errors.New("l'adresse doit commencer par http:// ou https://")
	}
	if u.Priority < 1 || u.Priority > 50 {
		return errors.New("la priorité doit être comprise entre 1 et 50")
	}
	if u.SeedMinutes < 0 || u.MinSeeders < 0 {
		return errors.New("valeurs négatives refusées")
	}
	if u.Bonus < 0 || u.Bonus > 5000 {
		return errors.New("le score bonus doit être compris entre 0 et 5000")
	}
	if u.NyaaCat != "" || u.NyaaFilter != "" {
		if !nyaaCat.MatchString(u.NyaaCat) || len(u.NyaaFilter) != 1 || u.NyaaFilter[0] < '0' || u.NyaaFilter[0] > '2' {
			return errors.New("catégorie ou filtre Nyaa invalide")
		}
	}
	newName := strings.TrimSpace(u.NewName)
	if newName == "" {
		newName = name
	}
	if newName != name {
		for _, app := range []string{"sonarr", "radarr"} {
			list, _ := loadIndexers(db, app)
			for _, o := range list {
				if o["name"] != name && strings.EqualFold(fmt.Sprint(o["name"]), newName) {
					return errors.New("un indexeur porte déjà ce nom")
				}
			}
		}
	}
	found := false
	for _, app := range []string{"sonarr", "radarr"} {
		list, err := loadIndexers(db, app)
		if err != nil {
			continue
		}
		for _, o := range list {
			if o["name"] != name {
				continue
			}
			found = true
			o["name"] = newName
			o["enableRss"], o["enableAutomaticSearch"], o["enableInteractiveSearch"], o["priority"] = u.RSS, u.Auto, u.Interactive, u.Priority
			if u.BaseURL != "" {
				setField(o, "baseUrl", u.BaseURL)
			}
			if o["implementation"] == "Nyaa" && u.NyaaCat != "" {
				setField(o, "additionalParameters", "&cats="+u.NyaaCat+"&filter="+u.NyaaFilter)
			}
			if o["implementation"] == "Torznab" {
				if k := strings.TrimSpace(u.APIKey); k != "" {
					setField(o, "apiKey", k)
				}
				if u.APIPath != "" {
					setField(o, "apiPath", u.APIPath)
				}
				if len(cats) > 0 {
					setField(o, "categories", cats)
				}
			}
			setField(o, "seedCriteria.seedTime", u.SeedMinutes)
			setField(o, "seedCriteria.seasonPackSeedTime", u.SeedMinutes)
			setField(o, "minimumSeeders", u.MinSeeders)
			setField(o, "mhBonus", u.Bonus)
			languages := append([]int{}, u.MultiLanguages...) // liste vide plutôt que « null »
			setField(o, "multiLanguages", languages)
		}
		b, _ := json.Marshal(list)
		if _, err := db.Exec(`UPDATE arr_config SET json=? WHERE app=? AND name='indexer'`, string(b), app); err != nil {
			return err
		}
	}
	if found && newName != name { // les fichiers et les releases bloquées restent rattachés à leur indexeur, donc à son bonus
		for _, t := range []string{"download", "blocklist"} {
			if _, err := db.Exec(`UPDATE `+t+` SET indexer=? WHERE indexer=?`, newName, name); err != nil {
				return err
			}
		}
	}
	if !found {
		return errors.New("indexeur introuvable")
	}
	if newName != name {
		// Le nom sert de clé dans l'historique des releases, les statistiques, la file et la liste de blocage :
		// ils suivent le renommage, sinon les releases déjà vues seraient relues comme nouvelles.
		for _, table := range []string{"release", "indexer_stat", "download", "blocklist"} {
			if _, err := db.Exec(`UPDATE OR IGNORE `+table+` SET indexer=? WHERE indexer=?`, newName, name); err != nil {
				return err
			}
		}
	}
	return nil
}

// DeleteIndexer retire un indexeur (repéré par son nom) de la configuration de Sonarr ET de Radarr.
func DeleteIndexer(db *sql.DB, name string) error {
	found := false
	for _, app := range []string{"sonarr", "radarr"} {
		list, err := loadIndexers(db, app)
		if err != nil {
			continue
		}
		kept := list[:0]
		for _, o := range list {
			if o["name"] == name {
				found = true
				continue
			}
			kept = append(kept, o)
		}
		b, _ := json.Marshal(kept)
		if _, err := db.Exec(`UPDATE arr_config SET json=? WHERE app=? AND name='indexer'`, string(b), app); err != nil {
			return err
		}
	}
	if !found {
		return errors.New("indexeur introuvable")
	}
	return nil
}

// IndexerNew : un indexeur à ajouter. Impl : « Torznab » (site ou Prowlarr, clé d'API partagée du serveur) ou « Nyaa ».
type IndexerNew struct {
	Name, Impl string
	IndexerUpdate
}

// AddIndexer ajoute un indexeur à la configuration de Sonarr ET de Radarr (mêmes indexeurs des deux côtés).
func AddIndexer(db *sql.DB, n IndexerNew) error {
	n.Name = strings.TrimSpace(n.Name)
	if n.Name == "" {
		return errors.New("le nom est obligatoire")
	}
	if n.Impl != "Torznab" && n.Impl != "Nyaa" {
		return errors.New("type d'indexeur inconnu")
	}
	if n.BaseURL == "" {
		return errors.New("l'adresse est obligatoire")
	}
	if n.Impl == "Torznab" && n.APIPath == "" {
		n.APIPath = "/api"
	}
	for _, app := range []string{"sonarr", "radarr"} {
		list, err := loadIndexers(db, app)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		exists := err == nil
		id := 0
		for _, o := range list {
			if strings.EqualFold(fmt.Sprint(o["name"]), n.Name) {
				return errors.New("un indexeur porte déjà ce nom")
			}
			id = max(id, int(num(o["id"])))
		}
		o := obj{"id": id + 1, "name": n.Name, "implementation": n.Impl, "implementationName": n.Impl, "configContract": n.Impl + "Settings",
			"protocol": "torrent", "priority": 25, "tags": []any{}, "fields": []any{}}
		list = append(list, o)
		if list == nil {
			list = []obj{}
		}
		b, _ := json.Marshal(list)
		if exists {
			_, err = db.Exec(`UPDATE arr_config SET json=? WHERE app=? AND name='indexer'`, string(b), app)
		} else {
			_, err = db.Exec(`INSERT INTO arr_config(app,name,json) VALUES(?,'indexer',?)`, app, string(b))
		}
		if err != nil {
			return err
		}
	}
	// les réglages passent par le même chemin (et les mêmes validations) qu'une modification
	if err := SaveIndexer(db, n.Name, n.IndexerUpdate); err != nil {
		_ = DeleteIndexer(db, n.Name)
		return err
	}
	return nil
}
