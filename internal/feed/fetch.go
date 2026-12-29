package feed

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Source décrit un indexeur à interroger.
type Source struct {
	Name       string
	Kind       string // "torznab" ou "nyaa"
	BaseURL    string
	APIPath    string
	APIKey     string // jamais journalisée
	Categories []int
	Extra      string // paramètres additionnels (Nyaa : « &cats=1_0&filter=1 »)
}

// URL construit l'adresse du flux RSS (page la plus récente, 100 résultats comme Sonarr/Radarr).
func (s Source) URL() string {
	base := strings.TrimRight(s.BaseURL, "/")
	if s.Kind == "nyaa" {
		return base + "/?page=rss" + s.Extra
	}
	cats := make([]string, len(s.Categories))
	for i, c := range s.Categories {
		cats[i] = strconv.Itoa(c)
	}
	q := url.Values{}
	q.Set("t", "search")
	q.Set("cat", strings.Join(cats, ","))
	q.Set("extended", "1")
	q.Set("apikey", s.APIKey)
	q.Set("offset", "0")
	q.Set("limit", "100")
	return base + s.APIPath + "?" + q.Encode()
}

// SearchURL construit une recherche textuelle. kind : "movie" (catégories 2xxx) ou "series" (5xxx) ; si l'indexeur
// n'en annonce aucune, toutes ses catégories sont utilisées.
func (s Source) SearchURL(term, kind string) string {
	base := strings.TrimRight(s.BaseURL, "/")
	if s.Kind == "nyaa" {
		return base + "/?page=rss" + s.Extra + "&q=" + url.QueryEscape(term)
	}
	prefix := byte('5')
	if kind == "movie" {
		prefix = '2'
	}
	var cats []string
	for _, c := range s.Categories {
		if c >= 1000 && strconv.Itoa(c)[0] == prefix {
			cats = append(cats, strconv.Itoa(c))
		}
	}
	if len(cats) == 0 {
		for _, c := range s.Categories {
			cats = append(cats, strconv.Itoa(c))
		}
	}
	q := url.Values{}
	q.Set("t", "search")
	q.Set("q", term)
	q.Set("cat", strings.Join(cats, ","))
	q.Set("extended", "1")
	q.Set("apikey", s.APIKey)
	q.Set("offset", "0")
	q.Set("limit", "100")
	return base + s.APIPath + "?" + q.Encode()
}

// Fetch lit le flux d'un indexeur. Les erreurs ne contiennent jamais l'URL (clé API).
func Fetch(ctx context.Context, c *http.Client, s Source) ([]Item, error) {
	return fetchURL(ctx, c, s, s.URL())
}

// Search interroge l'indexeur avec une recherche textuelle (mêmes garanties que Fetch).
func Search(ctx context.Context, c *http.Client, s Source, term, kind string) ([]Item, error) {
	return fetchURL(ctx, c, s, s.SearchURL(term, kind))
}

// ErrPause : l'indexeur a répondu « trop de requêtes » (HTTP 429) ; aucune requête ne lui est envoyée avant la fin du
// repos. Les appelants ne la comptent ni ne la journalisent : le 429 d'origine l'a déjà été.
var ErrPause = errors.New("en pause après trop de requêtes (HTTP 429)")

type pause struct {
	until time.Time
	d     time.Duration
}

var (
	pauseMu sync.Mutex
	pauses  = map[string]pause{}
)

// rest met l'indexeur au repos : le double de la durée précédente, de 1 min à 1 h, ou la durée annoncée (Retry-After)
// si elle est plus longue. Une annonce de quelques secondes ne raccourcit pas le repos : l'indexeur refuserait encore.
func rest(key, retryAfter string) {
	pauseMu.Lock()
	defer pauseMu.Unlock()
	p := pauses[key]
	if time.Now().Before(p.until) {
		return // requête partie avant le début du repos
	}
	p.d = max(2*p.d, time.Minute)
	if n, err := strconv.Atoi(retryAfter); err == nil && n > 0 {
		p.d = max(p.d, time.Duration(n)*time.Second)
	}
	p.d = min(p.d, time.Hour)
	p.until = time.Now().Add(p.d)
	pauses[key] = p
}

func resting(key string) bool {
	pauseMu.Lock()
	defer pauseMu.Unlock()
	return time.Now().Before(pauses[key].until)
}

// AllResting : tous ces indexeurs sont en pause après un « trop de requêtes » ; une recherche ne demanderait rien.
func AllResting(ss []Source) bool {
	for _, s := range ss {
		if !resting(s.Name + "|" + s.BaseURL + s.APIPath) {
			return false
		}
	}
	return len(ss) > 0
}

// AnyResting : au moins un de ces indexeurs est en pause.
func AnyResting(ss []Source) bool {
	for _, s := range ss {
		if resting(s.Name + "|" + s.BaseURL + s.APIPath) {
			return true
		}
	}
	return false
}

func awake(key string) {
	pauseMu.Lock()
	defer pauseMu.Unlock()
	delete(pauses, key)
}

func fetchURL(ctx context.Context, c *http.Client, s Source, u string) ([]Item, error) {
	key := s.Name + "|" + s.BaseURL + s.APIPath
	if resting(key) {
		return nil, fmt.Errorf("%s: %w", s.Name, ErrPause)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, fmt.Errorf("requête invalide pour %s", s.Name)
	}
	req.Header.Set("User-Agent", "mediahub")
	resp, err := c.Do(req)
	if err != nil {
		// url.Error contient l'URL : on ne garde que la cause.
		if ue, ok := err.(*url.Error); ok {
			err = ue.Err
		}
		return nil, fmt.Errorf("%s: %w", s.Name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		rest(key, resp.Header.Get("Retry-After"))
	} else if resp.StatusCode == http.StatusOK {
		awake(key)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: HTTP %d", s.Name, resp.StatusCode)
	}
	body := io.LimitReader(resp.Body, 16<<20)
	if s.Kind == "nyaa" {
		return ParseNyaa(s.Name, body)
	}
	return ParseTorznab(s.Name, body)
}

const dayFmt = "2006-01-02"

// Record enregistre le résultat d'une lecture : compteur de requêtes par indexeur et par jour.
func Record(db *sql.DB, indexer string, now time.Time, items int, fetchErr error) error {
	msg := ""
	errs := 0
	if fetchErr != nil {
		errs, msg = 1, fetchErr.Error()
	}
	_, err := db.Exec(`INSERT INTO indexer_stat(indexer, day, requests, errors, items, last_error) VALUES(?,?,1,?,?,?)
		ON CONFLICT(indexer, day) DO UPDATE SET requests = requests + 1, errors = errors + excluded.errors,
		items = items + excluded.items, last_error = CASE WHEN excluded.errors > 0 THEN excluded.last_error ELSE last_error END`,
		indexer, now.Format(dayFmt), errs, items, msg)
	return err
}

// Save enregistre les releases vues (mise à jour de last_seen pour celles déjà connues) et renvoie les nouvelles.
func Save(db *sql.DB, items []Item, now time.Time) (added int, err error) {
	ts := now.UTC().Format(time.RFC3339)
	tx, err := db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	for _, it := range items {
		var cats []string
		for _, c := range it.Categories {
			cats = append(cats, strconv.Itoa(c))
		}
		pub := ""
		if !it.PublishDate.IsZero() {
			pub = it.PublishDate.UTC().Format(time.RFC3339)
		}
		res, err := tx.Exec(`INSERT INTO release(indexer, guid_hash, title, size, seeders, leechers, protocol, info_hash, publish_date, categories, first_seen, last_seen)
			VALUES(?,?,?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT(indexer, guid_hash) DO UPDATE SET last_seen = excluded.last_seen, seeders = excluded.seeders, leechers = excluded.leechers`,
			it.Indexer, it.GUIDHash, it.Title, it.Size, it.Seeders, it.Leechers, it.Protocol, it.InfoHash, pub, strings.Join(cats, ","), ts, ts)
		if err != nil {
			return 0, err
		}
		var first string
		if err := tx.QueryRow(`SELECT first_seen FROM release WHERE indexer=? AND guid_hash=?`, it.Indexer, it.GUIDHash).Scan(&first); err == nil && first == ts {
			added++
		}
		_ = res
	}
	return added, tx.Commit()
}

// Test interroge l'indexeur une fois et renvoie le nombre de résultats (la clé n'apparaît jamais dans l'erreur).
func Test(ctx context.Context, c *http.Client, s Source) (int, error) {
	items, err := Fetch(ctx, c, s)
	return len(items), err
}
