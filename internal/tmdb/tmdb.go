// Package tmdb actualise la liste des épisodes des séries depuis TMDB (nouveaux épisodes, dates de diffusion).
//
// Garde-fou : la bibliothèque vient de Sonarr (numérotation TVDB). Pour certaines séries (animes surtout) la
// numérotation TMDB est différente ; ajouter des épisodes TMDB à une liste TVDB créerait des épisodes fantômes.
// On n'ajoute donc rien tant que la saison précédente n'a pas exactement le même nombre d'épisodes des deux
// côtés, et la série est signalée comme « numérotation divergente ».
package tmdb

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

type Client struct {
	Base string // https://api.themoviedb.org/3
	Key  string
	HTTP *http.Client

	mu     sync.Mutex
	cache  map[string]cached
	flight map[string]*call
}

// Les appels identiques arrivant ensemble n'en font qu'un (singleflight), et une réponse est gardée 60 s :
// l'utilisateur qui tape, rafraîchit ou rouvre une fiche ne déclenche pas dix fois la même requête TMDB.
type cached struct {
	body []byte
	at   time.Time
}
type call struct {
	done chan struct{}
	body []byte
	err  error
}

const cacheTTL = 60 * time.Second

// BaseURL : adresse de l'API (remplacée dans les tests).
var BaseURL = "https://api.themoviedb.org/3"

func New(key string) *Client {
	return &Client{Base: BaseURL, Key: key, HTTP: &http.Client{Timeout: 15 * time.Second}}
}

// Check vérifie la clé auprès de TMDB.
func (c *Client) Check(ctx context.Context) error {
	err := c.get(ctx, "/configuration", &struct{}{})
	if err != nil && strings.HasSuffix(err.Error(), "HTTP 401") {
		return errors.New("TMDB refuse cette clé")
	}
	return err
}

func (c *Client) get(ctx context.Context, path string, out any) error {
	return c.getQ(ctx, path, "en-US", nil, out)
}

func (c *Client) getQ(ctx context.Context, path, lang string, extra url.Values, out any) error {
	q := url.Values{}
	for k, v := range extra {
		q[k] = v
	}
	q.Set("language", lang)
	q.Set("api_key", c.Key)
	u := c.Base + path + "?" + q.Encode()
	body, err := c.fetch(ctx, path, u)
	if err != nil {
		return err
	}
	return json.Unmarshal(body, out)
}

func (c *Client) fetch(ctx context.Context, path, u string) ([]byte, error) {
	c.mu.Lock()
	if c.cache == nil {
		c.cache, c.flight = map[string]cached{}, map[string]*call{}
	}
	if e, ok := c.cache[u]; ok && time.Since(e.at) < cacheTTL {
		c.mu.Unlock()
		return e.body, nil
	}
	if f, ok := c.flight[u]; ok {
		c.mu.Unlock()
		select {
		case <-f.done:
			return f.body, f.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	f := &call{done: make(chan struct{})}
	c.flight[u] = f
	c.mu.Unlock()

	f.body, f.err = c.do(ctx, path, u)

	c.mu.Lock()
	delete(c.flight, u)
	if f.err == nil {
		for k, e := range c.cache { // purge des entrées périmées : la mémoire reste bornée
			if time.Since(e.at) >= cacheTTL {
				delete(c.cache, k)
			}
		}
		c.cache[u] = cached{f.body, time.Now()}
	}
	c.mu.Unlock()
	close(f.done)
	return f.body, f.err
}

func (c *Client) do(ctx context.Context, path, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("TMDB %s: connexion impossible", path) // l'URL contient la clé : jamais dans l'erreur
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
		return nil, fmt.Errorf("TMDB %s: HTTP %d", path, resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 8<<20))
}

type tvDetails struct {
	Seasons []struct {
		SeasonNumber int `json:"season_number"`
		EpisodeCount int `json:"episode_count"`
	} `json:"seasons"`
}

type seasonDetails struct {
	Episodes []struct {
		ID      int    `json:"id"`
		Number  int    `json:"episode_number"`
		Name    string `json:"name"`
		AirDate string `json:"air_date"`
		Runtime int    `json:"runtime"`
	} `json:"episodes"`
}

type Summary struct {
	Series    int
	Added     int
	Divergent []string // séries dont la numérotation diffère : ni les numéros ni les dates ne concordent, rien n'a été ajouté
	Errors    int
}

// RefreshEpisodes ajoute les épisodes manquants des séries, terminées comprises (l'état enregistré n'est jamais relu, et une
// série peut reprendre). Ne supprime jamais un épisode et ne complète que
// la date (et le titre) d'un épisode annoncé sans date.
func RefreshEpisodes(ctx context.Context, db *sql.DB, c *Client, progress ...func(done, total int)) (Summary, error) {
	var sum Summary
	rows, err := db.Query(`SELECT id, title, tmdb_id, monitored, status='ended' FROM media WHERE kind='series' AND tmdb_id IS NOT NULL AND tmdb_id>0
		AND NOT EXISTS (SELECT 1 FROM setting s WHERE s.key='numbering.ordre.'||media.id) ORDER BY id`) // celles-là : renumber.AlignAll
	if err != nil {
		return sum, err
	}
	type ser struct {
		id        int64
		title     string
		tmdb      int
		monitored int
		ended     bool
	}
	var list []ser
	for rows.Next() {
		var s ser
		if rows.Scan(&s.id, &s.title, &s.tmdb, &s.monitored, &s.ended) == nil {
			list = append(list, s)
		}
	}
	rows.Close()
	for i, s := range list {
		if ctx.Err() != nil {
			return sum, ctx.Err()
		}
		for _, p := range progress {
			p(i, len(list))
		}
		sum.Series++
		added, why, err := refreshOne(ctx, db, c, s.id, s.tmdb, s.monitored)
		switch {
		case err != nil:
			sum.Errors++
		case why != "" && !s.ended: // terminée : rien n'est attendu, la différence n'est pas signalée
			sum.Divergent = append(sum.Divergent, s.title+" ("+why+")")
		default:
			sum.Added += added
		}
	}
	return sum, nil
}

// insertEpisode : TMDB déplace parfois un épisode en gardant son identifiant, unique dans la série. Un épisode spécial sans
// fichier suit ; tout autre reste en place, sans faire échouer l'actualisation du reste de la série.
const insertEpisode = `INSERT INTO episode(media_id,src_id,season,number,title,air_date,monitored,runtime,absolute) VALUES(?,?,?,?,?,?,?,?,?)
	ON CONFLICT(media_id,src_id) DO UPDATE SET season=excluded.season, number=excluded.number, title=excluded.title, air_date=excluded.air_date,
		monitored=excluded.monitored, absolute=excluded.absolute WHERE episode.season=0 AND episode.file_src_id=0`

func refreshOne(ctx context.Context, db *sql.DB, c *Client, mediaID int64, tmdbID, monitored int) (added int, why string, err error) {
	known := map[int]map[int]bool{}
	rows, err := db.Query(`SELECT season, number FROM episode WHERE media_id=? AND season>=1`, mediaID)
	if err != nil {
		return 0, "", err
	}
	for rows.Next() {
		var s, n int
		if rows.Scan(&s, &n) == nil {
			if known[s] == nil {
				known[s] = map[int]bool{}
			}
			known[s][n] = true
		}
	}
	rows.Close()
	if len(known) == 0 {
		return 0, "", nil
	}
	last := 0
	for s := range known {
		if s > last {
			last = s
		}
	}
	var tv tvDetails
	if err := c.get(ctx, fmt.Sprintf("/tv/%d", tmdbID), &tv); err != nil {
		return 0, "", err
	}
	counts := map[int]int{}
	maxTmdb := 0
	for _, s := range tv.Seasons {
		counts[s.SeasonNumber] = s.EpisodeCount
		if s.SeasonNumber > maxTmdb {
			maxTmdb = s.SeasonNumber
		}
	}
	// même découpage (la saison précédente a le même nombre d'épisodes, la dernière n'en a pas moins chez TMDB) : la
	// suite se lit par numéro. Sinon, les dates de diffusion de la saison en cours disent où reprendre.
	// Une série déjà numérotée comme TMDB se complète par numéro dans toutes ses saisons, même les anciennes.
	numbered := false
	_ = db.QueryRow(`SELECT m.src_id<0 OR EXISTS(SELECT 1 FROM setting s WHERE s.key='numbering.tmdb.'||m.id) FROM media m WHERE m.id=?`, mediaID).Scan(&numbered)
	why = ""
	if prev, ok := known[last-1]; !numbered && ok && counts[last-1] != len(prev) {
		why = fmt.Sprintf("saison %d : %d épisodes chez TMDB, %d dans la bibliothèque", last-1, counts[last-1], len(prev))
	} else if !numbered && counts[last] < len(known[last]) {
		why = fmt.Sprintf("saison %d : %d épisodes chez TMDB, %d dans la bibliothèque", last, counts[last], len(known[last]))
	}
	if why == "" && !numbered && counts[last] > 0 { // mêmes comptes mais numéros continus (1156…) : par les dates aussi
		var sd seasonDetails
		if err := c.get(ctx, fmt.Sprintf("/tv/%d/season/%d", tmdbID, last), &sd); err != nil {
			return 0, "", err
		}
		if low := lowest(&sd); low > 1 && !known[last][low] {
			why = fmt.Sprintf("saison %d : numérotation continue chez TMDB", last)
		}
	}
	if why != "" {
		added, ok, err := alignByDates(ctx, db, c, mediaID, tmdbID, monitored, tv)
		if err != nil || ok {
			return added, "", err
		}
		return 0, why, nil
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return 0, "", err
	}
	defer tx.Rollback()
	var maxAbs int
	_ = tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(absolute),0) FROM episode WHERE media_id=? AND season>0`, mediaID).Scan(&maxAbs)
	var seasons []int
	for s := last; s <= maxTmdb; s++ {
		if s >= 1 {
			seasons = append(seasons, s)
		}
	}
	if numbered {
		for s := 1; s < last; s++ {
			if counts[s] > len(known[s]) {
				seasons = append(seasons, s)
			}
		}
	}
	sort.Ints(seasons)
	for _, s := range seasons {
		var sd seasonDetails
		if err := c.get(ctx, fmt.Sprintf("/tv/%d/season/%d", tmdbID, s), &sd); err != nil {
			return 0, "", err
		}
		for _, e := range sd.Episodes {
			if e.Number < 1 {
				continue
			}
			if known[s][e.Number] {
				if err := fillDate(ctx, tx, mediaID, s, e.Number, e.Name, e.AirDate); err != nil {
					return 0, "", err
				}
				continue
			}
			abs, suivi := 0, monitored
			if maxAbs > 0 && s >= last { // série numérotée en absolu : la suite continue la séquence
				maxAbs++
				abs = maxAbs
			}
			if len(known[s]) > 0 && monitored == 1 { // une saison que l'on ne suit pas reste non suivie
				_ = tx.QueryRowContext(ctx, `SELECT MAX(monitored) FROM episode WHERE media_id=? AND season=?`, mediaID, s).Scan(&suivi)
			}
			res, err := tx.Exec(insertEpisode,
				mediaID, -e.ID, s, e.Number, e.Name, e.AirDate, suivi, e.Runtime, abs)
			if err != nil {
				return 0, "", err
			}
			n, _ := res.RowsAffected()
			added += int(n)
		}
	}
	return added, "", tx.Commit()
}
