// Package config charge la configuration YAML de mediahub.
//
// Les secrets ne sont jamais lus depuis des variables d'environnement : ils sont soit
// dans le fichier de configuration (mode 640), soit dans un fichier séparé (par exemple
// fourni par systemd LoadCredential= via ${CREDENTIALS_DIRECTORY}).
package config

import (
	"fmt"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

type Config struct {
	// Listen est l'adresse d'écoute HTTP (défaut ":8080").
	Listen string `yaml:"listen"`
	// DataDir contient la base SQLite (défaut "./data").
	DataDir string `yaml:"data_dir"`
	// SecureCookies force l'attribut Secure (à activer derrière un proxy HTTPS).
	SecureCookies bool `yaml:"secure_cookies"`

	// LocalBypass : réseaux (CIDR) dispensés de connexion, comme « Désactivée pour les adresses locales » de Sonarr/Radarr.
	// Vide par défaut. Ne PAS l'activer derrière un proxy inverse : toutes les requêtes semblent venir du proxy.
	LocalBypass []string `yaml:"local_bypass"`

	// TrustedProxies : adresses (CIDR) des proxys inverses dont l'en-tête X-Real-IP donne la vraie adresse du visiteur
	// (limite des tentatives de connexion, journal). Venu d'ailleurs, cet en-tête est ignoré.
	TrustedProxies []string `yaml:"trusted_proxies"`

	// Update : recherche de nouvelles versions sur GitHub. Repo « propriétaire/nom » (défaut : celui inscrit dans le
	// binaire par la release) ; TokenFile seulement si le dépôt est privé (jeton en lecture seule).
	Update struct {
		Repo      string `yaml:"repo"`
		TokenFile string `yaml:"token_file"`
	} `yaml:"update"`

	Backup struct {
		// Dir reçoit les sauvegardes quotidiennes (défaut: <data_dir>/backups).
		Dir string `yaml:"dir"`
		// Keep est le nombre de sauvegardes conservées (défaut et maximum 7).
		Keep int `yaml:"keep"`
		// Hour n'est plus lu : l'heure se règle dans Réglages, Tâches planifiées. Gardé pour les fichiers existants.
		Hour *int `yaml:"hour"`
	} `yaml:"backup"`

	Notify struct {
		DiscordWebhook     string `yaml:"discord_webhook"`
		DiscordWebhookFile string `yaml:"discord_webhook_file"`
	} `yaml:"notify"`

	// Feeds : lecture des flux RSS en mode observation (M3). Désactivé par défaut : chaque lecture
	// ajoute des requêtes chez les indexeurs (une par indexeur et par intervalle).
	Feeds struct {
		Enabled bool `yaml:"enabled"`
		// ProwlarrKeyFile contient la clé API de Prowlarr (fichier à part, mode 640).
		ProwlarrKeyFile string `yaml:"prowlarr_key_file"`
		// IntervalMinutes : intervalle entre deux lectures (défaut 30, minimum 15).
		IntervalMinutes int `yaml:"interval_minutes"`
	} `yaml:"feeds"`

	// Automation : téléchargement et import par mediahub (jalons M4/M5). Tout est désactivé par défaut.
	Automation struct {
		// Mode : off | dry_run | live. dry_run journalise ce qui serait téléchargé sans rien envoyer.
		Mode string `yaml:"mode"`
		// ImportMode : off | dry_run | live. live écrit dans la bibliothèque (hardlinks, suppression des fichiers remplacés).
		ImportMode          string `yaml:"import_mode"`
		QbittorrentURL      string `yaml:"qbittorrent_url"`
		QbittorrentUser     string `yaml:"qbittorrent_user"`
		QbittorrentPassFile string `yaml:"qbittorrent_password_file"`
		CategoryMovie       string `yaml:"category_movie"`
		CategorySeries      string `yaml:"category_series"`
		SavePath            string `yaml:"save_path"`
		// ImportRoots : dossiers où l'import manuel propose des téléchargements (défaut : save_path, sinon <library_root>/downloads).
		ImportRoots []string `yaml:"import_roots"`
		LibraryRoot string   `yaml:"library_root"`
		// LibraryNoMount : true si library_root est un simple dossier du disque système (pas un point de montage) :
		// mediahub ne refuse alors plus les téléchargements sous prétexte que le disque « n'est pas monté ».
		LibraryNoMount bool `yaml:"library_no_mount"`
	} `yaml:"automation"`

	// TMDB : actualisation quotidienne de la liste des épisodes (clé API v3 lue dans un fichier, jamais dans ce YAML).
	TMDB struct {
		APIKeyFile string `yaml:"api_key_file"`
	} `yaml:"tmdb"`
	// TMDBSaved lit la clé enregistrée depuis l'interface (base du serveur) ; elle passe avant celle du fichier.
	TMDBSaved func() string `yaml:"-"`

	// Telemetry : traces OpenTelemetry, désactivées si otlp_endpoint est vide (ex. http://collecteur:4318).
	Telemetry struct {
		OTLPEndpoint string `yaml:"otlp_endpoint"`
	} `yaml:"telemetry"`
}

// Load lit le fichier YAML (s'il existe) et applique les valeurs par défaut.
// Un chemin vide ou inexistant donne la configuration par défaut.
func Load(path string) (*Config, error) {
	c := &Config{}
	if path != "" {
		b, err := os.ReadFile(path)
		switch {
		case err == nil:
			if err := yaml.Unmarshal(b, c); err != nil {
				return nil, fmt.Errorf("configuration %s: %w", path, err)
			}
		case !os.IsNotExist(err):
			return nil, fmt.Errorf("lecture de %s: %w", path, err)
		}
	}
	if v := os.Getenv("MEDIAHUB_LISTEN"); v != "" { // réglage non secret
		c.Listen = v
	}
	if c.Listen == "" {
		c.Listen = ":8080"
	}
	if c.DataDir == "" {
		c.DataDir = "./data"
	}
	if c.Backup.Dir == "" {
		c.Backup.Dir = strings.TrimRight(c.DataDir, "/\\") + "/backups"
	}
	if c.Backup.Keep <= 0 || c.Backup.Keep > 7 {
		c.Backup.Keep = 7
	}
	if c.Backup.Hour == nil {
		h := 3
		c.Backup.Hour = &h
	}
	if c.Feeds.IntervalMinutes == 0 {
		c.Feeds.IntervalMinutes = 30
	}
	if c.Feeds.IntervalMinutes < 15 {
		return nil, fmt.Errorf("feeds.interval_minutes doit être d'au moins 15 (les indexeurs privés limitent les requêtes)")
	}
	a := &c.Automation
	if a.Mode == "" {
		a.Mode = "off"
	}
	if a.ImportMode == "" {
		a.ImportMode = "off"
	}
	for _, m := range []string{a.Mode, a.ImportMode} {
		if m != "off" && m != "dry_run" && m != "live" {
			return nil, fmt.Errorf("automation.mode et automation.import_mode doivent valoir off, dry_run ou live (reçu %q)", m)
		}
	}
	if a.CategoryMovie == "" {
		a.CategoryMovie = "mh-films"
	}
	if !strings.HasPrefix(a.CategoryMovie, "mh-") {
		return nil, fmt.Errorf("automation.category_movie doit commencer par « mh- » : mediahub ne touche jamais aux catégories sonarr/radarr")
	}
	if a.CategorySeries == "" {
		a.CategorySeries = "mh-series"
	}
	if !strings.HasPrefix(a.CategorySeries, "mh-") {
		return nil, fmt.Errorf("automation.category_series doit commencer par « mh- » : mediahub ne touche jamais aux catégories sonarr/radarr")
	}
	if len(a.ImportRoots) == 0 {
		if a.SavePath != "" {
			a.ImportRoots = []string{a.SavePath}
		} else if a.LibraryRoot != "" {
			a.ImportRoots = []string{strings.TrimRight(a.LibraryRoot, "/") + "/downloads"}
		} else {
			a.ImportRoots = []string{"/data/downloads"}
		}
	}
	if a.QbittorrentUser == "" {
		a.QbittorrentUser = "admin"
	}
	if a.LibraryRoot == "" {
		a.LibraryRoot = "/data"
	}
	if a.Mode == "live" && (a.QbittorrentURL == "" || a.QbittorrentPassFile == "") {
		return nil, fmt.Errorf("automation.mode=live exige qbittorrent_url et qbittorrent_password_file")
	}
	if *c.Backup.Hour < 0 || *c.Backup.Hour > 23 {
		return nil, fmt.Errorf("backup.hour doit être entre 0 et 23")
	}
	return c, nil
}

// DiscordWebhookURL renvoie l'URL du webhook Discord (fichier prioritaire), ou "".
func (c *Config) DiscordWebhookURL() (string, error) {
	if f := c.Notify.DiscordWebhookFile; f != "" {
		b, err := os.ReadFile(os.ExpandEnv(f))
		if err != nil {
			return "", fmt.Errorf("lecture du webhook Discord: %w", err)
		}
		return strings.TrimSpace(string(b)), nil
	}
	return strings.TrimSpace(c.Notify.DiscordWebhook), nil
}

// ProwlarrKey renvoie la clé API Prowlarr lue dans son fichier, ou "".
func (c *Config) ProwlarrKey() (string, error) {
	if c.Feeds.ProwlarrKeyFile == "" {
		return "", nil
	}
	b, err := os.ReadFile(os.ExpandEnv(c.Feeds.ProwlarrKeyFile))
	if err != nil {
		return "", fmt.Errorf("lecture de la clé Prowlarr: %w", err)
	}
	return strings.TrimSpace(string(b)), nil
}

// QbittorrentPassword lit le mot de passe de qBittorrent dans son fichier, ou "".
// UpdateToken renvoie le jeton GitHub ("" si non configuré : dépôt public).
func (c *Config) UpdateToken() (string, error) {
	if c.Update.TokenFile == "" {
		return "", nil
	}
	b, err := os.ReadFile(os.ExpandEnv(c.Update.TokenFile))
	if err != nil {
		return "", fmt.Errorf("lecture du jeton GitHub: %w", err)
	}
	return strings.TrimSpace(string(b)), nil
}

// TMDBKey renvoie la clé API TMDB ("" si non configurée) : celle enregistrée depuis l'interface, sinon celle du fichier.
func (c *Config) TMDBKey() (string, error) {
	if c.TMDBSaved != nil {
		if k := c.TMDBSaved(); k != "" {
			return k, nil
		}
	}
	if c.TMDB.APIKeyFile == "" {
		return "", nil
	}
	b, err := os.ReadFile(os.ExpandEnv(c.TMDB.APIKeyFile))
	if err != nil {
		return "", fmt.Errorf("lecture de la clé TMDB: %w", err)
	}
	return strings.TrimSpace(string(b)), nil
}

func (c *Config) QbittorrentPassword() (string, error) {
	f := c.Automation.QbittorrentPassFile
	if f == "" {
		return "", nil
	}
	b, err := os.ReadFile(os.ExpandEnv(f))
	if err != nil {
		return "", fmt.Errorf("lecture du mot de passe qBittorrent: %w", err)
	}
	return strings.TrimSpace(string(b)), nil
}
