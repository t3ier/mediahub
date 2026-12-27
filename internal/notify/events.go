package notify

// Level classe la gravité d'un événement. Il règle la couleur et sert de filtre global.
type Level int

const (
	LevelInfo Level = iota
	LevelSuccess
	LevelWarning
	LevelError
)

func (l Level) String() string {
	return [...]string{"info", "succès", "avertissement", "erreur"}[l]
}

// EventDef est un type de notification que mediahub sait émettre.
type EventDef struct {
	ID        string
	Category  string
	Label     string
	Desc      string
	Level     Level
	DefaultOn bool
}

// Catégories, dans l'ordre d'affichage.
const (
	CatDownload = "Téléchargements"
	CatImport   = "Import et bibliothèque"
	CatFeeds    = "Flux RSS et indexeurs"
	CatSystem   = "Système et santé"
)

var Categories = []string{CatDownload, CatImport, CatFeeds, CatSystem}

// Catalog liste tous les événements émis par mediahub. Ajouter un événement = ajouter une ligne ici
// puis l'émettre là où il se produit : l'écran de réglages le montre automatiquement.
var Catalog = []EventDef{
	{"grab", CatDownload, "Téléchargement lancé", "Une release a été envoyée à qBittorrent. Désactivé par défaut : la notification d'ajout à la bibliothèque suffit.",
		LevelInfo, false},
	{"download_completed", CatDownload, "Téléchargement terminé", "qBittorrent a fini de télécharger et de vérifier le torrent.",
		LevelSuccess, false},
	{"download_failed", CatDownload, "Téléchargement en échec", "Torrent en erreur, introuvable ou fichiers manquants : la release est mise en liste de blocage.",
		LevelError, true},
	{"blocklisted", CatDownload, "Release bloquée", "Une release a été ajoutée à la liste de blocage (infohash incohérent, torrent illisible…).",
		LevelWarning, true},
	{"seed_done", CatDownload, "Seed terminé, torrent retiré", "La durée de seed de l'indexeur est atteinte : le torrent et ses fichiers de téléchargement ont été retirés.",
		LevelSuccess, false},

	{"import", CatImport, "Ajout à la bibliothèque", "Un film ou un épisode est dans la bibliothèque : affiche, titre, épisode, qualité, taille, langues, sous-titres.",
		LevelSuccess, true},
	{"import_upgrade", CatImport, "Mise à niveau (qualité ou score)", "Le fichier remplace une version existante, qui est supprimée définitivement.",
		LevelSuccess, true},
	{"manual_interaction", CatImport, "Intervention manuelle requise", "Import en quarantaine : pack, doublon, archive ou collision de nom. Rien n'a été modifié.",
		LevelWarning, true},

	{"rss_error", CatFeeds, "Erreur d'un indexeur", "Un indexeur n'a pas répondu ou a renvoyé une erreur lors de la lecture du flux.",
		LevelWarning, true},
	{"rss_cycle", CatFeeds, "Résumé de chaque lecture RSS", "Un message par cycle : releases vues, décisions, téléchargements lancés. Très bavard (toutes les 30 min).",
		LevelInfo, false},

	{"startup", CatSystem, "Démarrage de mediahub", "Le service vient de démarrer (une ligne verte avec la version).",
		LevelSuccess, true},
	{"update_available", CatSystem, "Mise à jour de mediahub disponible", "Une nouvelle version est publiée ; elle s'installe depuis les Réglages. Envoyé une fois par version.",
		LevelInfo, true},
	{"qbit_error", CatSystem, "qBittorrent injoignable", "Connexion, authentification ou ajout refusé par qBittorrent.",
		LevelError, true},
	{"disk_full", CatSystem, "Espace disque manquant", "La part du disque à garder libre (Réglages) est atteinte : plus de recherche ni de téléchargement automatique.",
		LevelWarning, true},
	{"backup_failed", CatSystem, "Sauvegarde en échec", "La sauvegarde quotidienne de la base a échoué.",
		LevelError, true},
	{"backup_ok", CatSystem, "Sauvegarde réussie", "La sauvegarde quotidienne est terminée et vérifiée.",
		LevelSuccess, false},
	{"login_failed", CatSystem, "Connexion refusée", "Tentative de connexion à l'interface avec un mauvais mot de passe.",
		LevelWarning, true},
}

// Def renvoie la définition d'un événement.
func Def(id string) (EventDef, bool) {
	for _, e := range Catalog {
		if e.ID == id {
			return e, true
		}
	}
	return EventDef{}, false
}
