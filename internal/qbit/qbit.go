// Package qbit : client de l'API Web v2 de qBittorrent (5.x).
//
// Règles du plan (§3 ligne 4, §4.5) : mediahub envoie le contenu du .torrent (ou un magnet) lui-même,
// avec un tag unique, et calcule l'infohash de son côté ; l'ajout est asynchrone côté qBittorrent.
package qbit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"time"
)

type Client struct {
	Base     string // ex. http://127.0.0.1:9865
	User     string
	Password string
	HTTP     *http.Client
}

// New crée un client avec un jar de cookies (session SID) et un délai maximal par requête.
func New(base, user, password string) *Client {
	jar, _ := cookiejar.New(nil)
	return &Client{Base: strings.TrimRight(base, "/"), User: user, Password: password,
		HTTP: &http.Client{Jar: jar, Timeout: 30 * time.Second}}
}

// Torrent est la partie utile de /torrents/info.
type Torrent struct {
	Hash        string  `json:"hash"`
	Name        string  `json:"name"`
	State       string  `json:"state"`
	Progress    float64 `json:"progress"`
	Size        int64   `json:"size"`
	SavePath    string  `json:"save_path"`
	ContentPath string  `json:"content_path"`
	Category    string  `json:"category"`
	Tags        string  `json:"tags"`
	Ratio       float64 `json:"ratio"`
	SeedingTime int64   `json:"seeding_time"`       // secondes
	SeedLimit   int     `json:"seeding_time_limit"` // minutes ; -2 : réglage global, -1 : aucune
	CompletedOn int64   `json:"completion_on"`
	AmountLeft  int64   `json:"amount_left"`
	DLSpeed     int64   `json:"dlspeed"` // octets par seconde
	ETA         int64   `json:"eta"`     // secondes (8640000 : inconnu)
}

// Stable : le téléchargement est terminé et qBittorrent ne déplace ni ne revérifie rien.
func (t Torrent) Stable() bool {
	if t.Progress < 1 || t.AmountLeft != 0 {
		return false
	}
	switch t.State {
	case "moving", "checkingUP", "checkingDL", "checkingResumeData", "allocating", "metaDL", "forcedMetaDL", "error", "missingFiles", "unknown":
		return false
	}
	return true
}

func (c *Client) do(ctx context.Context, method, path string, body io.Reader, ctype string, login bool) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.Base+path, body)
	if err != nil {
		return nil, 0, err
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	req.Header.Set("Referer", c.Base) // exigé par la protection CSRF de qBittorrent
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return nil, resp.StatusCode, err
	}
	if resp.StatusCode == http.StatusForbidden && login {
		// session expirée ou jamais ouverte : une seule reconnexion, puis on rejoue la requête.
		return nil, resp.StatusCode, errForbidden
	}
	return b, resp.StatusCode, nil
}

var errForbidden = errors.New("qbittorrent: accès refusé (403)")

// Login ouvre la session. Un mot de passe vide n'est pas envoyé.
func (c *Client) Login(ctx context.Context) error {
	if c.Password == "" {
		return errors.New("qbittorrent: mot de passe absent")
	}
	form := url.Values{"username": {c.User}, "password": {c.Password}}
	b, code, err := c.do(ctx, http.MethodPost, "/api/v2/auth/login", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded", false)
	if err != nil {
		return err
	}
	// qBittorrent 5.x répond 204 (sans corps) en cas de succès et 401 sinon ; les versions 4.x répondent 200 « Ok. ».
	if code == http.StatusNoContent || (code == http.StatusOK && strings.HasPrefix(strings.TrimSpace(string(b)), "Ok")) {
		return nil
	}
	return fmt.Errorf("qbittorrent: connexion refusée (HTTP %d)", code)
}

// req exécute une requête authentifiée et se reconnecte une fois si la session a expiré.
func (c *Client) req(ctx context.Context, method, path string, mkBody func() (io.Reader, string)) ([]byte, error) {
	for attempt := 0; ; attempt++ {
		var body io.Reader
		var ctype string
		if mkBody != nil {
			body, ctype = mkBody()
		}
		b, code, err := c.do(ctx, method, path, body, ctype, true)
		if errors.Is(err, errForbidden) && attempt == 0 {
			if lerr := c.Login(ctx); lerr != nil {
				return nil, lerr
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		if code != http.StatusOK {
			return nil, fmt.Errorf("qbittorrent: %s %s: HTTP %d: %s", method, path, code, snippet(b))
		}
		return b, nil
	}
}

func snippet(b []byte) string {
	s := strings.TrimSpace(string(b))
	if len(s) > 120 {
		s = s[:120]
	}
	return s
}

func (c *Client) Version(ctx context.Context) (string, error) {
	b, err := c.req(ctx, http.MethodGet, "/api/v2/app/version", nil)
	return strings.TrimSpace(string(b)), err
}

// AddOptions décrit un ajout. Exactement un de Torrent (contenu .torrent) ou Magnet est renseigné.
type AddOptions struct {
	Torrent  []byte
	Magnet   string
	Category string
	Tag      string
	SavePath string // vide : défaut de qBittorrent
}

// Add envoie un torrent. qBittorrent 5.x répond « Ok. » ; un échec renvoie « Fails. » (HTTP 200 ou 415).
func (c *Client) Add(ctx context.Context, o AddOptions) error {
	if (len(o.Torrent) == 0) == (o.Magnet == "") {
		return errors.New("qbittorrent: fournir un .torrent ou un magnet, pas les deux")
	}
	mk := func() (io.Reader, string) {
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		_ = w.WriteField("category", o.Category)
		_ = w.WriteField("tags", o.Tag)
		if o.SavePath != "" {
			_ = w.WriteField("savepath", o.SavePath)
		}
		if o.Magnet != "" {
			_ = w.WriteField("urls", o.Magnet)
		} else {
			fw, _ := w.CreateFormFile("torrents", "mediahub.torrent")
			_, _ = fw.Write(o.Torrent)
		}
		_ = w.Close()
		return &buf, w.FormDataContentType()
	}
	b, err := c.req(ctx, http.MethodPost, "/api/v2/torrents/add", mk)
	if err != nil {
		return err
	}
	if strings.Contains(string(b), "Fails") {
		return errors.New("qbittorrent: ajout refusé (torrent invalide ou déjà présent)")
	}
	return nil
}

// List renvoie les torrents d'une catégorie (obligatoire : mediahub ne lit jamais les autres catégories).
func (c *Client) List(ctx context.Context, category string) ([]Torrent, error) {
	if category == "" {
		return nil, errors.New("qbittorrent: catégorie obligatoire")
	}
	b, err := c.req(ctx, http.MethodGet, "/api/v2/torrents/info?category="+url.QueryEscape(category), nil)
	if err != nil {
		return nil, err
	}
	var out []Torrent
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("qbittorrent: réponse illisible: %w", err)
	}
	return out, nil
}

// Delete retire un torrent. deleteFiles supprime aussi les données téléchargées.
func (c *Client) Delete(ctx context.Context, hash string, deleteFiles bool) error {
	if len(hash) != 40 {
		return errors.New("qbittorrent: infohash invalide")
	}
	mk := func() (io.Reader, string) {
		f := url.Values{"hashes": {hash}, "deleteFiles": {fmt.Sprint(deleteFiles)}}
		return strings.NewReader(f.Encode()), "application/x-www-form-urlencoded"
	}
	_, err := c.req(ctx, http.MethodPost, "/api/v2/torrents/delete", mk)
	return err
}

// SetSeedLimit confie à qBittorrent la fin du partage : passé ce temps, il retire le torrent et ses fichiers, même
// sans mediahub. -1 : ni ratio ni inactivité ne l'avancent.
func (c *Client) SetSeedLimit(ctx context.Context, hash string, minutes int) error {
	if len(hash) != 40 {
		return errors.New("qbittorrent: infohash invalide")
	}
	mk := func() (io.Reader, string) {
		f := url.Values{"hashes": {hash}, "ratioLimit": {"-1"}, "seedingTimeLimit": {fmt.Sprint(minutes)}, "inactiveSeedingTimeLimit": {"-1"},
			"shareLimitAction": {"RemoveWithContent"}} // exigé depuis qBittorrent 5.2, ignoré avant
		return strings.NewReader(f.Encode()), "application/x-www-form-urlencoded"
	}
	_, err := c.req(ctx, http.MethodPost, "/api/v2/torrents/setShareLimits", mk)
	return err
}

// SetPaused met un torrent en pause (paused) ou le reprend. qBittorrent 5 dit « stop / start », la version 4 « pause / resume ».
func (c *Client) SetPaused(ctx context.Context, hash string, paused bool) error {
	if len(hash) != 40 {
		return errors.New("qbittorrent: infohash invalide")
	}
	mk := func() (io.Reader, string) {
		return strings.NewReader(url.Values{"hashes": {hash}}.Encode()), "application/x-www-form-urlencoded"
	}
	names := [2]string{"start", "resume"}
	if paused {
		names = [2]string{"stop", "pause"}
	}
	_, err := c.req(ctx, http.MethodPost, "/api/v2/torrents/"+names[0], mk)
	if err != nil && strings.Contains(err.Error(), "HTTP 404") { // qBittorrent 4
		_, err = c.req(ctx, http.MethodPost, "/api/v2/torrents/"+names[1], mk)
	}
	return err
}

// Paused : le torrent est arrêté à la main (qBittorrent 5 : stoppedDL / stoppedUP ; version 4 : pausedDL / pausedUP).
func (t Torrent) Paused() bool {
	return strings.HasPrefix(t.State, "stopped") || strings.HasPrefix(t.State, "paused")
}

// EnsureCategory crée la catégorie si elle n'existe pas (HTTP 409 : déjà là, sans importance).
func (c *Client) EnsureCategory(ctx context.Context, name, savePath string) error {
	mk := func() (io.Reader, string) {
		f := url.Values{"category": {name}, "savePath": {savePath}}
		return strings.NewReader(f.Encode()), "application/x-www-form-urlencoded"
	}
	_, err := c.req(ctx, http.MethodPost, "/api/v2/torrents/createCategory", mk)
	if err != nil && strings.Contains(err.Error(), "HTTP 409") {
		return nil
	}
	return err
}
