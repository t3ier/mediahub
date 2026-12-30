package web

// Ce qui se télécharge en ce moment, pour l'accueil, la bibliothèque et les fiches.

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"sync"
	"time"

	"mediahub/internal/qbit"
)

type liveDL struct {
	Count, Active int // téléchargements en file, dont ceux qui avancent
}

// L'état des torrents est partagé quelques secondes entre les pages et les visiteurs : interroger qBittorrent pour
// des centaines de torrents à chaque affichage ralentirait l'accueil et les fiches.
const torrentsFresh = 3 * time.Second

var (
	torrentsMu    sync.Mutex
	torrentsCache = map[*Server]torrentsEntry{}
)

type torrentsEntry struct {
	at   time.Time
	list map[string]qbit.Torrent
}

func (s *Server) torrents(ctx context.Context, read func(context.Context) map[string]qbit.Torrent) map[string]qbit.Torrent {
	torrentsMu.Lock()
	c, ok := torrentsCache[s]
	torrentsMu.Unlock()
	if ok && time.Since(c.at) < torrentsFresh {
		return c.list
	}
	list := read(ctx)
	if len(list) > 0 { // un échec n'est pas mémorisé
		torrentsMu.Lock()
		torrentsCache[s] = torrentsEntry{time.Now(), list}
		torrentsMu.Unlock()
	}
	return list
}

func (s *Server) forgetTorrents() {
	torrentsMu.Lock()
	delete(torrentsCache, s)
	torrentsMu.Unlock()
}

// inQueue : médias (identifiant mediahub) qui ont un téléchargement en file.
func (s *Server) inQueue() map[int64]bool {
	out := map[int64]bool{}
	rows, err := s.Store.DB.Query(`SELECT DISTINCT m.id FROM download d JOIN media m ON m.kind=d.kind AND m.src_id=d.media_src_id WHERE d.state IN ('grabbed','downloading','completed')`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			out[id] = true
		}
	}
	return out
}

// liveQueue lit la file (toute, ou celle d'un média si mediaID > 0) avec l'avancement donné par qBittorrent.
func (s *Server) liveQueue(ctx context.Context, mediaID int64) (rows []dlRow) {
	q := `SELECT d.id, d.state, d.info_hash, d.size, m.id, m.title, d.season, d.episodes,
		COALESCE((SELECT json_extract(j.value,'$.remoteUrl') FROM json_each(m.raw,'$.images') j WHERE json_extract(j.value,'$.coverType')='poster' LIMIT 1),'')
		FROM download d JOIN media m ON m.kind=d.kind AND m.src_id=d.media_src_id WHERE d.state IN ('grabbed','downloading','completed')`
	var args []any
	if mediaID > 0 {
		q, args = q+` AND m.id=?`, append(args, mediaID)
	}
	res, err := s.Store.DB.Query(q, args...)
	if err != nil {
		return nil
	}
	for res.Next() {
		var x dlRow
		var season *int
		var eps string
		if res.Scan(&x.ID, &x.State, &x.Hash, &x.Bytes, &x.MediaID, &x.Target, &season, &eps, &x.Poster) == nil {
			if season != nil {
				var nums []int
				_ = json.Unmarshal([]byte(eps), &nums)
				sort.Ints(nums)
				x.Scope = scopeText(*season, nums)
			}
			rows = append(rows, x)
		}
	}
	res.Close()                                                    // la base n'a qu'une connexion
	ctx, cancel := context.WithTimeout(ctx, 1200*time.Millisecond) // l'accueil et les fiches n'attendent pas plus
	defer cancel()
	s.queueProgress(ctx, rows)
	return rows
}

func summarize(rows []dlRow) *liveDL {
	if len(rows) == 0 {
		return nil
	}
	l := &liveDL{Count: len(rows)}
	for _, x := range rows {
		if x.Speed != "" {
			l.Active++
		}
	}
	return l
}

// topActive : les n lignes les plus avancées parmi celles qui avancent vraiment.
func topActive(rows []dlRow, n int) []dlRow {
	var out []dlRow
	for _, x := range rows {
		if x.Speed != "" && x.Pct < 100 {
			out = append(out, x)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Pct > out[j].Pct })
	return out[:min(n, len(out))]
}

// queued : ce qui est en file, par média (« 12 »), saison entière (« 12:3 ») et épisode (« 12:3:7 »).
func (s *Server) queued() map[string]bool {
	out := map[string]bool{}
	for k := range s.queuedSince() {
		out[k] = true
	}
	return out
}

// queuedSince : comme queued, avec la date du lancement le plus récent.
func (s *Server) queuedSince() map[string]string {
	out := map[string]string{}
	rows, err := s.Store.DB.Query(`SELECT m.id, d.season, d.episodes, d.seasons, d.grabbed_at FROM download d JOIN media m ON m.kind=d.kind AND m.src_id=d.media_src_id WHERE d.state IN ('grabbed','downloading','completed') ORDER BY d.grabbed_at`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var season *int
		var eps, seasons, at string
		if rows.Scan(&id, &season, &eps, &seasons, &at) != nil {
			continue
		}
		var nums, packs []int
		_ = json.Unmarshal([]byte(eps), &nums)
		_ = json.Unmarshal([]byte(seasons), &packs)
		switch {
		case len(packs) > 0:
			for _, n := range packs {
				out[fmt.Sprintf("%d:%d", id, n)] = at
			}
		case season == nil:
			out[fmt.Sprint(id)] = at
		case len(nums) == 0:
			out[fmt.Sprintf("%d:%d", id, *season)] = at
		default:
			for _, n := range nums {
				out[fmt.Sprintf("%d:%d:%d", id, *season, n)] = at
			}
		}
	}
	return out
}
