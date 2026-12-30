package fr

import (
	"testing"
	"time"
)

func TestDates(t *testing.T) {
	// 13 décembre 2026 14:04 UTC = 15:04 à Paris (heure d'hiver) ; 1er juillet 2026 12:00 UTC = 14:00 (heure d'été)
	w := time.Date(2026, 12, 13, 14, 4, 0, 0, time.UTC)
	for got, want := range map[string]string{
		DateTime(w): "13/12/2026 à 15:04", Date(w): "13/12/2026", Short(w): "13/12 15:04",
		ISODate("2026-12-04"): "04/12/2026", ISODate(""): "", ISODate("n/a"): "n/a",
		Duration(90 * time.Second): "1 min", Duration(125 * time.Minute): "2 h 05", Duration(30 * time.Second): "moins d'une minute",
		Duration(76 * time.Hour): "3 j 4 h",
	} {
		if got != want {
			t.Errorf("obtenu %q, attendu %q", got, want)
		}
	}
}

func TestRejection(t *testing.T) {
	for in, want := range map[string]string{
		"Remux-1080p is not wanted in profile": "Remux-1080p n'est pas voulu dans le profil",
		"Custom Formats MULTi, Language: Not French have score -10000 below Movie's profile minimum 100": "Les formats personnalisés MULTi, Language: Not French ont un score de -10000, inférieur au minimum du profil (100)",
		"110.0 MB is larger than maximum allowed 100.0 MB (for Test Film A)":                             "110.0 MB est plus grand que le maximum autorisé (100.0 MB) pour Test Film A",
		"Not enough seeders: 0. Minimum seeders: 1":                                                      "Pas assez de seeders : 0 (minimum 1)",
		"Existing file on disk and Quality Profile 'VF - Films' does not allow upgrades":                 "Le profil « VF - Films » n'autorise pas les mises à niveau",
		"Episode is not in mediahub's library: S01E07":                                                   "La release contient un épisode que la série n'a pas dans mediahub : S01E07",
		"Episode is not in mediahub's library (absolute number unknown)":                                 "Numéro absolu inconnu pour cette série dans mediahub",
		"Multi-season pack covers season 3, which is not in mediahub's library (or not aired yet)":       "Le pack couvre la saison 3, absente de mediahub ou pas encore diffusée",
		"Unknown Series or Movie": "Série ou film inconnu de la bibliothèque",
		"Quelque chose d'inédit":  "Quelque chose d'inédit",
	} {
		if got := Rejection(in); got != want {
			t.Errorf("%q\n obtenu  %q\n attendu %q", in, got, want)
		}
	}
}
