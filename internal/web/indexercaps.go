package web

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"mediahub/internal/feed"
)

// Catégories des indexeurs Torznab (requête t=caps), comme la liste proposée par Sonarr et Radarr. Elles se choisissent toujours
// par des cases : quand l'indexeur ne répond pas (Prowlarr renvoie 429 à un indexeur limité), la dernière liste reçue, gardée en
// base, sert ; sinon la liste standard Torznab. Gardées une heure en mémoire, un échec n'est retenté qu'après deux minutes.

var standardCats = []feed.Category{
	{ID: 2000, Name: "Films"}, {ID: 2010, Name: "Films/Étrangers"}, {ID: 2020, Name: "Films/Autres"}, {ID: 2030, Name: "Films/SD"},
	{ID: 2040, Name: "Films/HD"}, {ID: 2045, Name: "Films/UHD"}, {ID: 2050, Name: "Films/BluRay"}, {ID: 2060, Name: "Films/3D"},
	{ID: 2070, Name: "Films/DVD"}, {ID: 2080, Name: "Films/WEB-DL"}, {ID: 5000, Name: "Séries"}, {ID: 5010, Name: "Séries/WEB-DL"},
	{ID: 5020, Name: "Séries/Étrangères"}, {ID: 5030, Name: "Séries/SD"}, {ID: 5040, Name: "Séries/HD"}, {ID: 5045, Name: "Séries/UHD"},
	{ID: 5050, Name: "Séries/Autres"}, {ID: 5060, Name: "Séries/Sport"}, {ID: 5070, Name: "Séries/Anime"}, {ID: 5080, Name: "Séries/Documentaires"},
	{ID: 8000, Name: "Autres"},
}

type catChoice struct {
	ID      int
	Name    string
	Checked bool
}

type capsEntry struct {
	cats []feed.Category
	at   time.Time
	ok   bool
}

type capsCache struct {
	mu  sync.Mutex
	res map[string]capsEntry
}

func (c *capsCache) get(key string) (capsEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.res[key]
	if !ok || time.Since(e.at) > map[bool]time.Duration{true: time.Hour, false: 2 * time.Minute}[e.ok] {
		return capsEntry{}, false
	}
	return e, true
}

func (c *capsCache) set(key string, e capsEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.res == nil {
		c.res = map[string]capsEntry{}
	}
	c.res[key] = e
}

// fillCategories ajoute à chaque indexeur (hors Nyaa) la liste de ses catégories, celles déjà choisies cochées.
// Les indexeurs sont interrogés en même temps, 4 secondes au plus.
func (s *Server) fillCategories(ctx context.Context, rows []idxRow) {
	shared, _ := s.Cfg.ProwlarrKey()
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	client := &http.Client{Timeout: 4 * time.Second}
	var wg sync.WaitGroup
	for i := range rows {
		r := &rows[i]
		if r.Impl == "Nyaa" {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			cats, source := s.indexerCats(ctx, client, r, shared)
			r.CatList, r.CatSource = checkedCats(cats, r.Cats), source
		}()
	}
	wg.Wait()
}

// indexerCats : les catégories annoncées par l'indexeur ("indexeur"), sinon la dernière liste reçue ("memoire"), sinon la liste standard.
func (s *Server) indexerCats(ctx context.Context, client *http.Client, r *idxRow, shared string) ([]feed.Category, string) {
	if r.URL == "" {
		return standardCats, "standard"
	}
	ck := r.URL + "|" + r.APIPath
	key := r.key // clé propre à l'indexeur, sinon celle de Prowlarr
	if key == "" {
		key = shared
	}
	e, ok := s.caps.get(ck)
	if !ok && key != "" {
		cats, err := feed.Caps(ctx, client, feed.Source{Kind: "torznab", BaseURL: r.URL, APIPath: r.APIPath, APIKey: key})
		e = capsEntry{cats: cats, at: time.Now(), ok: err == nil && len(cats) > 0}
		s.caps.set(ck, e)
		if e.ok {
			if b, err := json.Marshal(cats); err == nil {
				_ = s.Store.SetSetting("caps:"+ck, string(b))
			}
		}
	}
	if e.ok {
		return e.cats, "indexeur"
	}
	var kept []feed.Category
	if v, found, err := s.Store.Setting("caps:" + ck); err == nil && found && json.Unmarshal([]byte(v), &kept) == nil && len(kept) > 0 {
		return kept, "memoire"
	}
	return standardCats, "standard"
}

// checkedCats coche les catégories choisies ; celles qui ne sont plus dans la liste restent, à la fin et dans leur ordre.
func checkedCats(cats []feed.Category, chosenList string) (out []catChoice) {
	var order []int
	chosen := map[int]bool{}
	for _, p := range strings.Split(chosenList, ",") {
		if n, err := strconv.Atoi(strings.TrimSpace(p)); err == nil && !chosen[n] {
			chosen[n] = true
			order = append(order, n)
		}
	}
	for _, c := range cats {
		out = append(out, catChoice{c.ID, c.Name, chosen[c.ID]})
		delete(chosen, c.ID)
	}
	for _, n := range order {
		if chosen[n] {
			out = append(out, catChoice{n, "Propre à l'indexeur", true})
		}
	}
	return out
}
