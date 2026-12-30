// Package fr centralise tout ce qui est affiché en français : dates, heures (fuseau Europe/Paris, 24 h) et
// traduction des motifs de rejet du moteur de décision (dont les messages d'origine, identiques à ceux de
// Sonarr/Radarr, restent en anglais dans le code pour pouvoir être comparés à leurs décisions).
package fr

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	_ "time/tzdata" // fuseaux horaires embarqués : fonctionne sans base de fuseaux sur la machine
)

var zone = func() *time.Location {
	if l, err := time.LoadLocation("Europe/Paris"); err == nil {
		return l
	}
	return time.UTC
}()

var (
	mois = [...]string{"janvier", "février", "mars", "avril", "mai", "juin", "juillet", "août", "septembre", "octobre", "novembre", "décembre"}
)

// Local convertit en heure de Paris.
func Local(t time.Time) time.Time { return t.In(zone) }

// Date : « 13/12/2026 ».
func Date(t time.Time) string { return Local(t).Format("02/01/2006") }

// DateTime : « 13/12/2026 à 15:04 » (24 h).
func DateTime(t time.Time) string {
	return Local(t).Format("02/01/2006") + " à " + Local(t).Format("15:04")
}

// Short : « 13/12 15:04 » pour les tableaux denses.
func Short(t time.Time) string { return Local(t).Format("02/01 15:04") }

// ISODate affiche une date « AAAA-MM-JJ » (date de diffusion) en « 13/12/2026 », sans conversion de fuseau
// (une date de diffusion est une date civile). Une valeur vide ou illisible est renvoyée telle quelle.
func ISODate(s string) string {
	if t, err := time.Parse("2006-01-02", strings.TrimSpace(s)); err == nil {
		return t.Format("02/01/2006")
	}
	return s
}

// Duration : « 2 h 05 », « 14 min », « 3 j 4 h ».
func Duration(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "moins d'une minute"
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h %02d", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%d j %d h", int(d.Hours())/24, int(d.Hours())%24)
}

var rejections = []struct {
	re  *regexp.Regexp
	fmt string
}{
	{regexp.MustCompile(`^(.+) is not wanted in profile$`), "%s n'est pas voulu dans le profil"},
	{regexp.MustCompile(`^Custom Formats (.+) have score (-?\d+) below (.+) profile minimum (-?\d+)$`), "Les formats personnalisés %s ont un score de %s, inférieur au minimum du profil (%[4]s)"},
	{regexp.MustCompile(`^(.+) is larger than maximum allowed (.+) \(for (.+)\)$`), "%s est plus grand que le maximum autorisé (%s) pour %s"},
	{regexp.MustCompile(`^Existing file meets cutoff: (.+)$`), "Le fichier existant atteint déjà le seuil de qualité : %s"},
	{regexp.MustCompile(`^Existing file on disk meets quality cutoff: (.+)$`), "Le fichier existant atteint le seuil de qualité : %s"},
	{regexp.MustCompile(`^Existing file on disk is of equal or higher preference: (.+)$`), "Le fichier existant est de préférence égale ou supérieure : %s"},
	{regexp.MustCompile(`^Existing file on disk is of equal or higher revision: (\d+)$`), "Le fichier existant a une révision égale ou supérieure : %s"},
	{regexp.MustCompile(`^Existing file on disk meets Custom Format cutoff: (-?\d+)$`), "Le fichier existant atteint le seuil de score des formats personnalisés : %s"},
	{regexp.MustCompile(`^Existing file on disk has a equal or higher Custom Format score: (-?\d+)$`), "Le fichier existant a un score de formats égal ou supérieur : %s"},
	{regexp.MustCompile(`^Upgrade would lower the Custom Format score of the existing file: (-?\d+) \(minimum difference (-?\d+)\)$`), "La mise à niveau ferait baisser le score de formats du fichier existant (%s) ; différence minimale du profil : %s"},
	{regexp.MustCompile(`^Existing file on disk has Custom Format score within Custom Format score increment: (-?\d+)$`), "Le gain de score est inférieur à l'incrément minimal du profil (%s)"},
	{regexp.MustCompile(`^Existing file on disk and Quality Profile '(.+)' does not allow upgrades$`), "Le profil « %s » n'autorise pas les mises à niveau"},
	{regexp.MustCompile(`^Not enough seeders: (\d+)\. Minimum seeders: (\d+)$`), "Pas assez de seeders : %s (minimum %s)"},
	{regexp.MustCompile(`^Unknown Series or Movie$`), "Série ou film inconnu de la bibliothèque"},
	{regexp.MustCompile(`^Quality profile not found$`), "Profil de qualité introuvable"},
	{regexp.MustCompile(`^Episode is not in mediahub's library \(absolute number unknown\)$`), "Numéro absolu inconnu pour cette série dans mediahub"},
	{regexp.MustCompile(`^Multi-season pack covers season (\d+), which is not in mediahub's library \(or not aired yet\)$`), "Le pack couvre la saison %s, absente de mediahub ou pas encore diffusée"},
	{regexp.MustCompile(`^Multi-season pack for a series without any aired season in mediahub's library$`), "Pack de plusieurs saisons pour une série sans saison diffusée dans mediahub"},
	{regexp.MustCompile(`^Story arc release whose numbering cannot be mapped to the library$`), "Numérotation par arc impossible à rattacher aux épisodes de mediahub"},
	{regexp.MustCompile(`^Episode is not in mediahub's library: (.+)$`), "La release contient un épisode que la série n'a pas dans mediahub : %s"},
}

// Rejection traduit un motif de rejet du moteur de décision. Un message inconnu est renvoyé tel quel.
func Rejection(msg string) string {
	msg = strings.TrimSpace(msg)
	for _, r := range rejections {
		m := r.re.FindStringSubmatch(msg)
		if m == nil {
			continue
		}
		args := make([]any, len(m)-1)
		for i, v := range m[1:] {
			args[i] = v
		}
		if len(args) == 0 {
			return r.fmt
		}
		return fmt.Sprintf(r.fmt, args...)
	}
	return msg
}

// Paris est le fuseau d'affichage.
var Paris = zone

// Ago : durée écoulée en langage courant (« à l'instant », « il y a 3 h », « il y a 2 j »), puis la date au-delà d'un mois.
func Ago(t, now time.Time) string {
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return "à l'instant"
	case d < time.Hour:
		return fmt.Sprintf("il y a %d min", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("il y a %d h", int(d.Hours()))
	case d < 30*24*time.Hour:
		return fmt.Sprintf("il y a %d j", int(d.Hours())/24)
	}
	return Date(t)
}
