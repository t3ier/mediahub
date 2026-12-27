package notify

import (
	"encoding/json"
	"strings"
)

// EventPref : réglage d'un événement. Absent = valeur par défaut du catalogue.
type EventPref struct {
	Enabled bool `json:"enabled"`
}

// Prefs : réglages de notification, stockés en JSON dans la table setting.
type Prefs struct {
	Quiet  Quiet                `json:"quiet"`
	Events map[string]EventPref `json:"events"`
}

// Quiet : plage horaire sans notification (les erreurs peuvent passer quand même).
type Quiet struct {
	Enabled     bool `json:"enabled"`
	From        int  `json:"from"` // heure locale 0-23
	To          int  `json:"to"`
	AllowErrors bool `json:"allow_errors"`
}

// DefaultPrefs reprend les valeurs par défaut du catalogue.
func DefaultPrefs() Prefs {
	p := Prefs{Quiet: Quiet{From: 23, To: 7, AllowErrors: true}, Events: map[string]EventPref{}}
	for _, e := range Catalog {
		p.Events[e.ID] = EventPref{Enabled: e.DefaultOn}
	}
	return p
}

// ParsePrefs lit le JSON stocké ; un contenu vide ou invalide donne les valeurs par défaut,
// et tout événement absent reçoit sa valeur par défaut (ajout d'événements entre deux versions).
func ParsePrefs(raw string) Prefs {
	p := DefaultPrefs()
	if strings.TrimSpace(raw) == "" {
		return p
	}
	var in Prefs
	if json.Unmarshal([]byte(raw), &in) != nil {
		return p
	}
	p.Quiet = in.Quiet
	for id, ep := range in.Events {
		if _, known := Def(id); known {
			p.Events[id] = ep
		}
	}
	return p
}

func (p Prefs) JSON() string {
	b, _ := json.Marshal(p)
	return string(b)
}
