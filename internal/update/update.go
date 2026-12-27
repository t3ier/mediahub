// Package update cherche une nouvelle version publiée sur GitHub et demande son installation.
//
// mediahub ne se remplace pas lui-même (service sans droits) : il dépose un fichier de demande, qu'un service root
// (deploy/mediahub-update.path) voit passer. Le script installe la dernière release, revient en arrière si elle ne
// démarre pas, et écrit ce qui s'est passé dans un fichier d'état que mediahub ne peut que lire.
package update

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// RequestFile : la demande d'installation, dans le dossier de données.
const RequestFile = "update.request"

// StatusFile : écrit par le service de mise à jour (root), lu par mediahub.
var StatusFile = "/var/lib/mediahub-update/status.json"

var (
	repoRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*/[A-Za-z0-9._-]+$`)
	tagRe  = regexp.MustCompile(`^v(\d+)\.(\d+)\.(\d+)$`)
)

// Source : le dépôt « propriétaire/nom » et, s'il est privé, un jeton en lecture seule.
type Source struct {
	Repo, Token, API string // API : https://api.github.com par défaut
	Client           *http.Client
}

// Latest renvoie le tag de la dernière release publiée ; vide s'il n'y en a pas encore.
func (s Source) Latest(ctx context.Context) (string, error) {
	if !repoRe.MatchString(s.Repo) {
		return "", errors.New("dépôt attendu sous la forme propriétaire/nom")
	}
	api, c := s.API, s.Client
	if api == "" {
		api = "https://api.github.com"
	}
	if c == nil {
		c = &http.Client{Timeout: 20 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, api+"/repos/"+s.Repo+"/releases/latest", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "mediahub")
	if s.Token != "" {
		req.Header.Set("Authorization", "Bearer "+s.Token)
	}
	resp, err := c.Do(req)
	if err != nil {
		return "", errors.New("GitHub injoignable")
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		if s.Token == "" {
			return "", errors.New("aucune release, ou dépôt privé sans jeton")
		}
		return "", errors.New("aucune release, ou jeton sans accès au dépôt")
	case http.StatusUnauthorized:
		return "", errors.New("jeton GitHub refusé (expiré ?)")
	default:
		return "", fmt.Errorf("GitHub : HTTP %d", resp.StatusCode)
	}
	var rel struct {
		Tag string `json:"tag_name"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&rel); err != nil {
		return "", errors.New("réponse de GitHub illisible")
	}
	if !tagRe.MatchString(rel.Tag) {
		return "", fmt.Errorf("version inattendue : %q (forme attendue v1.2.3)", rel.Tag)
	}
	return rel.Tag, nil
}

// Newer dit si latest est plus récente que current. Une version installée à la main (sans numéro v1.2.3) est tenue
// pour antérieure à toute release ; « dev » (compilation locale) n'est jamais mise à jour.
func Newer(latest, current string) bool {
	l := tagRe.FindStringSubmatch(latest)
	if l == nil || current == "dev" {
		return false
	}
	c := tagRe.FindStringSubmatch(current)
	if c == nil {
		return true
	}
	for i := 1; i <= 3; i++ {
		a, _ := strconv.Atoi(l[i])
		b, _ := strconv.Atoi(c[i])
		if a != b {
			return a > b
		}
	}
	return false
}

// Status : ce que le service de mise à jour a fait en dernier.
type Status struct {
	State   string    `json:"state"` // running, ok, failed
	Tag     string    `json:"tag"`
	Message string    `json:"message"`
	At      time.Time `json:"at"`
}

// ReadStatus renvoie un état vide si le service n'a encore rien fait.
func ReadStatus() (st Status) {
	b, err := os.ReadFile(StatusFile)
	if err != nil || json.Unmarshal(b, &st) != nil {
		return Status{}
	}
	return st
}

// Installed dit si le service de mise à jour est en place sur ce serveur (son dossier d'état existe).
func Installed() bool {
	_, err := os.Stat(filepath.Dir(StatusFile))
	return err == nil
}

// Request dépose la demande d'installation de la dernière release.
func Request(dataDir string) error {
	return os.WriteFile(filepath.Join(dataDir, RequestFile), []byte(strings.TrimSpace(time.Now().UTC().Format(time.RFC3339))+"\n"), 0o640)
}

// Pending : la demande, plus jeune que max, n'a pas encore été prise en charge.
func Pending(dataDir string, max time.Duration) bool {
	fi, err := os.Stat(filepath.Join(dataDir, RequestFile))
	return err == nil && time.Since(fi.ModTime()) < max
}
