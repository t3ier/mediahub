package decision

import (
	"encoding/json"
	"errors"
)

// profileItem est une entrée du profil : une qualité seule, ou un groupe de qualités.
type profileItem struct {
	ID        int // identifiant de groupe (> 0) ; 0 pour une qualité seule
	QualityID int // 0 pour un groupe
	Allowed   bool
	Members   []int // identifiants de qualité d'un groupe
}

// Profile est un profil de qualité : ordre des qualités, cutoffs et scores de formats.
type Profile struct {
	ID                    int
	Name                  string
	Cutoff                int // identifiant de qualité ou de groupe
	CutoffFormatScore     int
	MinFormatScore        int
	MinUpgradeFormatScore int
	UpgradeAllowed        bool
	// DownGap : gain de score exigé pour passer à une qualité inférieure (0 : règle désactivée, la qualité passe d'abord
	// comme le décrit QualityMode). UpGap : variation de score minimale pour monter de qualité (négative : une baisse est
	// tolérée). Floor : définition sous laquelle on ne descend jamais (0 : aucune). PackShare : part en % des fichiers en
	// place qu'un pack doit améliorer pour être pris quand rien ne manque (0 : 50).
	DownGap, UpGap, Floor, PackShare int
	QualityMode           string // ModeExact (défaut), ModeDefinition ou ModeScore : ce qui passe avant le score
	resolutions           map[int]int
	items                 []profileItem
	scores                map[int]int
}

// ParseProfile lit le JSON d'un profil de qualité de l'API.
func ParseProfile(raw []byte) (*Profile, error) {
	type rawItem struct {
		ID      int `json:"id"`
		Quality *struct {
			ID         int    `json:"id"`
			Resolution int    `json:"resolution"`
			Source     string `json:"source"`
		} `json:"quality"`
		Items   []rawItem `json:"items"`
		Allowed bool      `json:"allowed"`
	}
	var in struct {
		ID                    int       `json:"id"`
		Name                  string    `json:"name"`
		Cutoff                int       `json:"cutoff"`
		CutoffFormatScore     int       `json:"cutoffFormatScore"`
		MinFormatScore        int       `json:"minFormatScore"`
		MinUpgradeFormatScore int       `json:"minUpgradeFormatScore"`
		UpgradeAllowed        bool      `json:"upgradeAllowed"`
		Items                 []rawItem `json:"items"`
		QualityMode           string    `json:"mhQualityMode"`
		DownGap               int       `json:"mhDownGap"`
		UpGap                 int       `json:"mhUpGap"`
		Floor                 int       `json:"mhFloor"`
		PackShare             int       `json:"mhPackShare"`
		FormatItems           []struct {
			Format int `json:"format"`
			Score  int `json:"score"`
		} `json:"formatItems"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	if len(in.Items) == 0 {
		return nil, errors.New("profil sans qualités")
	}
	p := &Profile{ID: in.ID, Name: in.Name, Cutoff: in.Cutoff, CutoffFormatScore: in.CutoffFormatScore,
		MinFormatScore: in.MinFormatScore, MinUpgradeFormatScore: in.MinUpgradeFormatScore,
		UpgradeAllowed: in.UpgradeAllowed, scores: map[int]int{}, QualityMode: in.QualityMode, DownGap: in.DownGap, UpGap: in.UpGap, Floor: in.Floor, PackShare: in.PackShare, resolutions: map[int]int{}}
	note := func(id, res int, source string) {
		if res == 0 && source == "dvd" {
			res = 480
		}
		p.resolutions[id] = res
	}
	for _, it := range in.FormatItems {
		p.scores[it.Format] = it.Score
	}
	for _, it := range in.Items {
		pi := profileItem{ID: it.ID, Allowed: it.Allowed}
		if it.Quality != nil {
			pi.QualityID = it.Quality.ID
			note(it.Quality.ID, it.Quality.Resolution, it.Quality.Source)
		}
		for _, m := range it.Items {
			if m.Quality != nil {
				pi.Members = append(pi.Members, m.Quality.ID)
				note(m.Quality.ID, m.Quality.Resolution, m.Quality.Source)
			}
		}
		p.items = append(p.items, pi)
	}
	return p, nil
}

// Score additionne les scores des formats correspondants (un format absent du profil vaut 0).
func (p *Profile) Score(formatIDs []int) int {
	seen := map[int]bool{}
	total := 0
	for _, id := range formatIDs {
		if !seen[id] {
			seen[id] = true
			total += p.scores[id]
		}
	}
	return total
}

// Index renvoie la position d'une qualité (ou d'un groupe) dans le profil, comme QualityProfile.GetIndex.
// Une qualité absente du profil vaut 0, comme dans Sonarr/Radarr.
func (p *Profile) Index(id int) int {
	for i, it := range p.items {
		if it.QualityID != 0 && it.QualityID == id {
			return i
		}
		if it.ID > 0 && it.ID == id {
			return i
		}
		for _, m := range it.Members {
			if m == id {
				return i
			}
		}
	}
	return 0
}

// Modes de comparaison des qualités : ce qui est départagé avant le score de formats.
const (
	ModeExact      = ""           // ordre des qualités du profil (comme Sonarr/Radarr)
	ModeDefinition = "definition" // la définition (1080p, 4K…), puis le score ; la source ne départage que les égalités
	ModeScore      = "score"      // le score seul, parmi les qualités acceptées
)

// Rank est le rang d'une qualité (ou d'un groupe) avant le score, selon le mode du profil (plus grand = meilleur).
func (p *Profile) Rank(id int) int {
	switch p.QualityMode {
	case ModeDefinition:
		if r, ok := p.resolutions[id]; ok {
			return r
		}
		for _, it := range p.items { // identifiant de groupe : la définition de ses qualités
			if it.ID == id && len(it.Members) > 0 {
				return p.resolutions[it.Members[0]]
			}
		}
		return 0
	case ModeScore:
		if len(p.items) > 0 && p.items[p.Index(id)].Allowed {
			return 0
		}
		return -1
	}
	return p.Index(id)
}

// firstAllowedQualityID est la première qualité autorisée (ou la première d'un groupe autorisé).
func (p *Profile) firstAllowedQualityID() int {
	for _, it := range p.items {
		if !it.Allowed {
			continue
		}
		if it.QualityID != 0 {
			return it.QualityID
		}
		if len(it.Members) > 0 {
			return it.Members[0]
		}
	}
	return 0
}
