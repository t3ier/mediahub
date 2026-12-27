package search

import (
	"encoding/json"
	"time"
)

// MovieAvailable : le film peut-il être cherché ? Reprend la « disponibilité minimale » de Radarr :
// announced = toujours ; inCinemas = à partir de la sortie en salles ; released = à partir de la sortie numérique ou physique
// (à défaut de date, 90 jours après la sortie en salles). Sans aucune date connue, le film est considéré disponible.
func MovieAvailable(raw string, now time.Time) bool {
	var m struct {
		MinimumAvailability string
		InCinemas           string
		DigitalRelease      string
		PhysicalRelease     string
		Status              string
	}
	if json.Unmarshal([]byte(raw), &m) != nil {
		return true
	}
	date := func(s string) (time.Time, bool) {
		if len(s) < 10 {
			return time.Time{}, false
		}
		t, err := time.Parse("2006-01-02", s[:10])
		return t, err == nil
	}
	cin, hasCin := date(m.InCinemas)
	dig, hasDig := date(m.DigitalRelease)
	phy, hasPhy := date(m.PhysicalRelease)
	switch m.MinimumAvailability {
	case "announced":
		return true
	case "inCinemas":
		if m.Status == "inCinemas" || m.Status == "released" {
			return true
		}
		if hasCin {
			return !cin.After(now)
		}
		fallthrough
	default: // released
		if m.Status == "released" {
			return true
		}
		switch {
		case hasDig && (!hasPhy || dig.Before(phy)):
			return !dig.After(now)
		case hasPhy:
			return !phy.After(now)
		case hasCin:
			return !cin.AddDate(0, 0, 90).After(now)
		}
		return true
	}
}
