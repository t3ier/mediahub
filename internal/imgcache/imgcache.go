// Package imgcache garde sur disque les affiches de la bibliothèque (téléchargées une fois depuis TMDB/TheTVDB,
// converties en WebP si l'outil cwebp existe) et supprime celles des médias qui ne sont plus dans la bibliothèque.
package imgcache

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Tailles servies (largeur en pixels) : affiches, puis grandes images de fond (fiche, accueil).
var (
	Sizes         = []int{92, 185, 342}
	BackdropSizes = []int{342, 780, 1280, 1920}
)

// Hôtes autorisés : mediahub ne sert pas de relais ouvert.
var hosts = map[string]bool{"image.tmdb.org": true, "artworks.thetvdb.com": true, "www.thetvdb.com": true, "thetvdb.com": true, "assets.fanart.tv": true}

var tmdbSize = regexp.MustCompile(`/t/p/(?:w\d+|original)/`)

type Cache struct {
	Dir    string
	client *http.Client
	mu     sync.Mutex
	flight map[string]*call
	warm   sync.Mutex
}

type call struct {
	done chan struct{}
	path string
	err  error
}

func New(dir string) *Cache {
	return &Cache{Dir: dir, client: &http.Client{Timeout: 15 * time.Second}, flight: map[string]*call{}}
}

// Source valide l'adresse d'origine et l'adapte à la largeur demandée (TMDB propose w92, w185, w342…).
func Source(raw string, width int) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || !hosts[u.Host] {
		return "", false
	}
	if u.Host == "image.tmdb.org" && width > 1280 { // au-delà de w1280, TMDB ne propose que l'original
		u.Path = tmdbSize.ReplaceAllString(u.Path, "/t/p/original/")
		u.Fragment = fmt.Sprintf("w%d", width)
	} else if u.Host == "image.tmdb.org" {
		u.Path = tmdbSize.ReplaceAllString(u.Path, fmt.Sprintf("/t/p/w%d/", width))
	} else {
		// Les autres sites (TheTVDB…) n'ont qu'une taille, énorme : le fragment (jamais envoyé au site) distingue
		// chaque largeur dans le cache, et download() réduit l'image à cette largeur.
		u.Fragment = fmt.Sprintf("w%d", width)
	}
	return u.String(), true
}

func Key(src string) string { h := sha256.Sum256([]byte(src)); return hex.EncodeToString(h[:])[:24] }

// Get renvoie le fichier en cache (le télécharge si besoin). Les demandes identiques simultanées n'en font qu'une.
func (c *Cache) Get(ctx context.Context, raw string, width int) (string, error) {
	src, ok := Source(raw, width)
	if !ok {
		return "", fmt.Errorf("adresse d'image non autorisée")
	}
	key := Key(src)
	for _, ext := range []string{".webp", ".img"} {
		if _, err := os.Stat(filepath.Join(c.Dir, key+ext)); err == nil {
			return filepath.Join(c.Dir, key+ext), nil
		}
	}
	c.mu.Lock()
	if f, ok := c.flight[key]; ok {
		c.mu.Unlock()
		select {
		case <-f.done:
			return f.path, f.err
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	f := &call{done: make(chan struct{})}
	c.flight[key] = f
	c.mu.Unlock()
	f.path, f.err = c.download(src, key)
	c.mu.Lock()
	delete(c.flight, key)
	c.mu.Unlock()
	close(f.done)
	return f.path, f.err
}

func (c *Cache) download(src, key string) (string, error) {
	if err := os.MkdirAll(c.Dir, 0o750); err != nil {
		return "", err
	}
	resize := ""
	if u, perr := url.Parse(src); perr == nil && u.Fragment != "" {
		resize = strings.TrimPrefix(u.Fragment, "w")
		u.Fragment = ""
		src = u.String()
	}
	resp, err := c.client.Get(src)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), "image/") {
		return "", fmt.Errorf("image : statut %d", resp.StatusCode)
	}
	orig := filepath.Join(c.Dir, key+".src")
	f, err := os.Create(orig)
	if err != nil {
		return "", err
	}
	_, err = io.Copy(f, io.LimitReader(resp.Body, 10<<20))
	f.Close()
	if err != nil {
		os.Remove(orig)
		return "", err
	}
	if bin, err := exec.LookPath("cwebp"); err == nil {
		out := filepath.Join(c.Dir, key+".webp")
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		args := []string{"-quiet", "-q", "80"}
		if resize != "" {
			args = append(args, "-resize", resize, "0") // hauteur proportionnelle
		}
		tmp := out + ".part" // jamais de fichier à moitié écrit sous le nom servi
		if exec.CommandContext(ctx, bin, append(args, orig, "-o", tmp)...).Run() == nil && os.Rename(tmp, out) == nil {
			os.Remove(orig)
			return out, nil
		}
		os.Remove(tmp)
	}
	final := filepath.Join(c.Dir, key+".img")
	return final, os.Rename(orig, final)
}

// libraryImages : adresses d'un type d'image (« poster », « fanart ») pour tous les médias de la bibliothèque.
func libraryImages(db *sql.DB, cover string) ([]string, error) {
	rows, err := db.Query(`SELECT json_extract(j.value,'$.remoteUrl') FROM media m, json_each(m.raw,'$.images') j
		WHERE json_extract(j.value,'$.coverType')=? AND json_extract(j.value,'$.remoteUrl') <> ''`, cover)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var u string
		if rows.Scan(&u) == nil {
			out = append(out, u)
		}
	}
	return out, rows.Err()
}

type job struct {
	u string
	w int
}

// libraryJobs : chaque image de la bibliothèque dans chacune de ses tailles.
func libraryJobs(db *sql.DB) (out []job, err error) {
	for _, k := range []struct {
		cover string
		sizes []int
	}{{"poster", Sizes}, {"fanart", BackdropSizes}} {
		urls, err := libraryImages(db, k.cover)
		if err != nil {
			return nil, err
		}
		for _, u := range urls {
			for _, w := range k.sizes {
				out = append(out, job{u, w})
			}
		}
	}
	return out, nil
}

// Warm télécharge à l'avance les affiches de la bibliothèque (trois tailles), doucement : 3 à la fois.
// Un seul passage à la fois ; les images déjà en cache sont ignorées sans réseau.
func (c *Cache) Warm(ctx context.Context, db *sql.DB, progress ...func(done, total int)) (fetched, failed int) {
	if !c.warm.TryLock() {
		return
	}
	defer c.warm.Unlock()
	jobs, err := libraryJobs(db)
	if err != nil {
		return
	}
	ch := make(chan job)
	var wg sync.WaitGroup
	var mu sync.Mutex
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := range ch {
				src, _ := Source(j.u, j.w)
				if c.has(src) {
					continue
				}
				_, err := c.Get(ctx, j.u, j.w)
				mu.Lock()
				if err != nil {
					failed++
				} else {
					fetched++
				}
				mu.Unlock()
			}
		}()
	}
loop:
	for i, j := range jobs {
		if i%25 == 0 {
			for _, p := range progress {
				p(i, len(jobs))
			}
		}
		select {
		case ch <- j:
		case <-ctx.Done():
			break loop
		}
	}
	close(ch)
	wg.Wait()
	return
}

func (c *Cache) has(src string) bool {
	for _, ext := range []string{".webp", ".img"} {
		if _, err := os.Stat(filepath.Join(c.Dir, Key(src)+ext)); err == nil {
			return true
		}
	}
	return false
}

// Purge supprime les images qui ne correspondent plus à aucun média de la bibliothèque. Les images récentes
// (minAge) sont gardées : ce sont celles des résultats de recherche affichés à l'instant.
func (c *Cache) Purge(db *sql.DB, minAge time.Duration) (removed int, err error) {
	jobs, err := libraryJobs(db)
	if err != nil {
		return 0, err
	}
	keep := map[string]bool{}
	for _, j := range jobs {
		if src, ok := Source(j.u, j.w); ok {
			keep[Key(src)] = true
		}
	}
	entries, err := os.ReadDir(c.Dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	for _, e := range entries {
		name := e.Name()
		key := strings.TrimSuffix(name, filepath.Ext(name))
		if e.IsDir() || keep[key] {
			continue
		}
		info, err := e.Info()
		if err != nil || time.Since(info.ModTime()) < minAge {
			continue
		}
		if os.Remove(filepath.Join(c.Dir, name)) == nil {
			removed++
		}
	}
	return removed, nil
}
