package web

import "fmt"

// crumb : un maillon du fil d'Ariane. Le dernier (page courante) n'a pas d'adresse.
type crumb struct{ Label, URL string }

var (
	crumbSettings = crumb{"Réglages", "/reglages"}
	crumbLibrary  = crumb{"Médias", "/bibliotheque"}
)

// mediaCrumbs : fil d'Ariane des pages d'action d'un média (renommer, fichiers, recherche…).
func mediaCrumbs(id int64, title, page string) []crumb {
	return []crumb{crumbLibrary, {title, fmt.Sprintf("/media/%d", id)}, {page, ""}}
}

// defaultCrumbs : fil d'Ariane d'une page, déduit de son nom. Chaque onglet de la navigation est une racine
// (« Accueil » n'est pas le parent des autres onglets) : le fil commence par l'onglet, jamais par « Accueil ».
// Les pages d'action d'un média le fournissent elles-mêmes (mediaCrumbs).
func defaultCrumbs(page, title string) []crumb {
	switch page {
	case "dashboard":
		return []crumb{{"Accueil", ""}}
	case "library":
		return []crumb{{"Médias", ""}}
	case "media":
		return []crumb{crumbLibrary, {title, ""}}
	case "calendrier":
		return []crumb{{"Agenda", ""}}
	case "ajouter":
		return []crumb{crumbLibrary, {"Ajouter", ""}}
	case "introuvable":
		return []crumb{{"Page introuvable", ""}}
	case "activite":
		return []crumb{{"Activité", ""}}
	case "reglages":
		return []crumb{{"Réglages", ""}}
	case "profils":
		return []crumb{crumbSettings, {"Profils de qualité", ""}}
	case "profil":
		return []crumb{crumbSettings, {"Profils de qualité", "/reglages/profils"}, {title, ""}}
	case "formats":
		return []crumb{crumbSettings, {"Formats personnalisés", ""}}
	case "format":
		return []crumb{crumbSettings, {"Formats personnalisés", "/reglages/formats"}, {title, ""}}
	case "tailles", "nommage", "indexeurs", "notifications", "dossiers", "taches", "sauvegardes", "comptes":
		return []crumb{crumbSettings, {title, ""}}
	}
	return nil
}
