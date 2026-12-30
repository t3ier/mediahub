package web

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"mediahub/internal/addmedia"
	"mediahub/internal/importer"
)

// Espace réellement occupé par les dossiers racines.
// Le parcours d'un gros volume prend du temps : il tourne en arrière-plan et son résultat est gardé 30 minutes.

const usageTTL = 30 * time.Minute

type usageRes struct {
	at     time.Time
	parent int64
	roots  map[string]int64
}

type usageCache struct {
	mu      sync.Mutex
	res     map[string]usageRes // par dossier parent
	running map[string]bool
}

// get renvoie le dernier résultat connu pour le parent et lance un nouveau calcul s'il est absent ou périmé.
func (c *usageCache) get(parent string, roots []string) (usageRes, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.res == nil {
		c.res, c.running = map[string]usageRes{}, map[string]bool{}
	}
	r, ok := c.res[parent]
	if (!ok || time.Since(r.at) > usageTTL) && !c.running[parent] {
		c.running[parent] = true
		go func() {
			nr := measure(parent, roots)
			c.mu.Lock()
			c.res[parent] = nr
			delete(c.running, parent)
			c.mu.Unlock()
		}()
	}
	return r, ok
}

// measure parcourt le parent une seule fois et attribue chaque fichier au dossier racine qui le contient.
func measure(parent string, roots []string) usageRes {
	out := usageRes{at: time.Now(), roots: map[string]int64{}}
	seen := map[[2]uint64]bool{}
	_ = filepath.WalkDir(parent, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		n := fileUse(fi, seen)
		out.parent += n
		p = filepath.ToSlash(p)
		for _, r := range roots {
			if p == r || strings.HasPrefix(p, strings.TrimRight(r, "/")+"/") {
				out.roots[r] += n
				break
			}
		}
		return nil
	})
	return out
}

// Court : le chemin coupé à 22 caractères, pour que la pastille de droite ne le recouvre pas (chemin entier au survol).
func (f folderRow) Court() string {
	if r := []rune(f.Path); len(r) > 22 {
		return string(r[:22]) + "..."
	}
	return f.Path
}

type folderRow struct {
	Path, Used   string
	Count, Share int
	Missing      bool
}

// storageGroup : un dossier parent (ex. /data), son volume, et les dossiers racines qu'il contient.
type storageGroup struct {
	Parent, ParentUsed string
	Free, Total        string
	Pct                int
	Niveau             string // couleur de la barre
	Pending, HasVolume bool
	Problem            string // disque non monté, hors ligne ou en lecture seule : aucun chiffre n'est affiché
	Folders            []folderRow
}

// niveauDisque : couleur de la barre selon la part libre du disque (%). Rouge sous 10 %, la réserve par défaut.
func niveauDisque(libre float64) string {
	switch {
	case libre < 10:
		return "rouge"
	case libre < 20:
		return "orange"
	case libre < 30:
		return "jaune"
	case libre < 40:
		return "jaunit"
	}
	return ""
}

// storageGroups regroupe tous les dossiers racines par dossier parent.
func (s *Server) storageGroups() []storageGroup {
	var order []string
	seen := map[string]bool{}
	for _, p := range addmedia.Roots(s.Store.DB) {
		p = strings.TrimRight(p, "/\\")
		if p == "" {
			p = "/"
		}
		if !seen[p] {
			seen[p], order = true, append(order, p)
		}
	}
	byParent := map[string][]string{}
	var parents []string
	for _, p := range order {
		par := filepath.ToSlash(filepath.Dir(p))
		if par == "/" || par == "." || par == p {
			par = p // pas de parent exploitable : le dossier est son propre groupe
		}
		if _, ok := byParent[par]; !ok {
			parents = append(parents, par)
		}
		byParent[par] = append(byParent[par], p)
	}
	sort.Strings(parents)
	var out []storageGroup
	for _, par := range parents {
		g := storageGroup{Parent: par}
		// Aucun dossier racine présent : le disque n'est pas monté. Le dossier parent existe quand même (point de montage
		// vide) et la mesure donnerait l'espace du disque système : on n'affiche rien plutôt qu'un chiffre faux.
		present := 0
		for _, p := range byParent[par] {
			if _, err := os.Stat(p); err == nil {
				present++
			}
		}
		if present == 0 {
			// Point de montage absent ou vide : le disque n'est pas là. S'il contient autre chose, ce sont les dossiers
			// qui manquent.
			g.Problem = "dossiers introuvables"
			if entries, err := os.ReadDir(par); err != nil || len(entries) == 0 {
				g.Problem = "disque non détecté"
			}
		} else if pb := importer.VolumeProblem(par); pb != "" {
			g.Problem = pb
		}
		if _, err := os.Stat(par); err == nil && (g.Problem == "" || g.Problem == "disque en lecture seule") {
			if free, total, ok := importer.Space(par); ok && total > 0 {
				g.HasVolume, g.Free, g.Total = true, humanSize(int64(free)), humanSize(int64(total))
				g.Pct = int(100 * (total - free) / total)
				g.Niveau = niveauDisque(100 * float64(free) / float64(total))
			}
		}
		res, ready := usageRes{}, true // disque absent ou hors ligne : rien à mesurer, rien à attendre
		if g.Problem == "" || g.Problem == "disque en lecture seule" {
			res, ready = s.usage.get(par, byParent[par])
		}
		g.Pending = !ready
		if ready {
			g.ParentUsed = humanSize(res.parent)
		}
		for _, p := range byParent[par] {
			f := folderRow{Path: p}
			_ = s.Store.DB.QueryRow(`SELECT COUNT(*) FROM media WHERE path LIKE ? || '/%'`, strings.TrimRight(p, "/")).Scan(&f.Count)
			if _, err := os.Stat(p); err != nil {
				f.Missing = true
			}
			if ready && !g.HasVolume && g.Problem != "" {
				// pas de chiffre pour un disque absent
			} else if ready {
				u := res.roots[p]
				f.Used = humanSize(u)
				if res.parent > 0 {
					f.Share = int(100 * u / res.parent)
				}
			}
			g.Folders = append(g.Folders, f)
		}
		out = append(out, g)
	}
	return out
}
