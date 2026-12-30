package web

import (
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os"
	"path"
	"slices"
	"sort"
	"strings"

	"mediahub/internal/addmedia"
	"mediahub/internal/store"
)

// Assistant de stockage : le camembert des dossiers racines (accueil), puis les médias d'un dossier, du plus gros au plus petit.

// couleursParts : nombre de couleurs du camembert (--serie-1 à --serie-8) ; au-delà, un dossier est gris.
const couleursParts = 8

// Nom : le dernier élément du chemin (le chemin entier reste au survol).
func (f folderRow) Nom() string { return path.Base(f.Path) }

// Lien : la page des médias du dossier.
func (f folderRow) Lien() string { return "/stockage?dossier=" + url.QueryEscape(f.Path) }

// camembert calcule la couleur, le pourcentage et le tracé de chaque dossier. La couleur suit le dossier, pas sa taille.
func camembert(fs []folderRow) {
	var total float64
	for _, f := range fs {
		total += float64(f.Octets)
	}
	debut := 0.0
	for i := range fs {
		f := &fs[i]
		if i < couleursParts {
			f.Couleur = i + 1
		}
		if total == 0 || f.Octets <= 0 {
			continue
		}
		part := float64(f.Octets) / total
		f.Pourcent = virgule(fmt.Sprintf("%.1f %%", 100*part))
		f.Trace = trancheSVG(debut, debut+part)
		debut += part
	}
}

// trancheSVG : tracé d'une part de camembert (fractions de tour, depuis midi) dans un dessin de 100 sur 100.
func trancheSVG(a, b float64) string {
	const c, r = 50.0, 49.0
	if b-a > 0.9999 { // un arc ne sait pas faire un tour complet : deux demi-tours
		return fmt.Sprintf("M%g %gA%g %g 0 1 1 %g %gA%g %g 0 1 1 %g %gZ", c, c-r, r, r, c, c+r, r, r, c, c-r)
	}
	point := func(t float64) (float64, float64) {
		s, k := math.Sincos(2 * math.Pi * t)
		return c + r*s, c - r*k
	}
	x1, y1 := point(a)
	x2, y2 := point(b)
	grand := 0
	if b-a > 0.5 {
		grand = 1
	}
	return fmt.Sprintf("M%g %gL%.3f %.3fA%g %g 0 %d 1 %.3f %.3fZ", c, c, x1, y1, r, r, grand, x2, y2)
}

// goSize : une taille toujours en Go, pour que toutes les lignes se comparent.
func goSize(n int64) string {
	g := float64(n) / (1 << 30)
	if g < 1 {
		return virgule(fmt.Sprintf("%.2f Go", g))
	}
	return virgule(fmt.Sprintf("%.1f Go", g))
}

type poidsSaison struct {
	Numero      int // -1 : fichiers sans épisode connu
	Nom, Taille string
	octets      int64
}

type poidsMedia struct {
	ID            int64
	Titre, Taille string
	Serie         bool
	Saisons       []poidsSaison
	Partage       bool // un torrent importé est encore dans qBittorrent : il garde sa copie des fichiers
	octets        int64
}

type stockageData struct {
	Dossier, Taille, Retour string
	Medias                  []poidsMedia
	Absent                  bool // disque ou dossier absent : rien ne peut être supprimé
	CanDelete               bool
}

func dirExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// stockage affiche les médias d'un dossier racine, triés par la place qu'ils prennent.
func (s *Server) stockage(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	dir := r.URL.Query().Get("dossier")
	if !slices.Contains(addmedia.Roots(s.Store.DB), dir) {
		s.notFound(w, r, sess)
		return
	}
	ms, err := s.poids(dir)
	if err != nil {
		s.fail(w, err)
		return
	}
	d := stockageData{Dossier: dir, Medias: ms, Retour: folderRow{Path: dir}.Lien(), CanDelete: s.canDelete(), Absent: !dirExists(dir)}
	var total int64
	for _, m := range ms {
		total += m.octets
	}
	d.Taille = goSize(total)
	nom := path.Base(dir)
	s.render(w, "stockage", http.StatusOK, view{Title: nom, Crumbs: []crumb{{"Accueil", "/"}, {nom, ""}}, User: sess.UserName, CSRF: sess.CSRF, Flash: r.URL.Query().Get("m"), Data: d})
}

// poids : la place prise par chaque média du dossier, par saison pour une série. Un fichier qui contient plusieurs
// épisodes compte une seule fois. Un média sans fichier n'apparaît pas.
func (s *Server) poids(dir string) ([]poidsMedia, error) {
	prefix := strings.TrimRight(dir, "/") + "/"
	rows, err := s.Store.DB.Query(`SELECT m.id, m.title, m.kind, f.size,
			COALESCE((SELECT MIN(e.season) FROM episode e WHERE e.media_id=m.id AND e.file_src_id=f.src_id), -1),
			EXISTS (SELECT 1 FROM download d WHERE d.kind=m.kind AND d.media_src_id=m.src_id AND d.state='imported')
		FROM media m JOIN media_file f ON f.media_id=m.id
		WHERE substr(m.path, 1, length(?))=?`, prefix, prefix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	par := map[int64]*poidsMedia{}
	for rows.Next() {
		var id, size int64
		var titre, kind string
		var saison int
		var partage bool
		if err := rows.Scan(&id, &titre, &kind, &size, &saison, &partage); err != nil {
			return nil, err
		}
		m := par[id]
		if m == nil {
			m = &poidsMedia{ID: id, Titre: titre, Serie: kind == "series", Partage: partage}
			par[id] = m
		}
		m.octets += size
		if !m.Serie {
			continue
		}
		i := slices.IndexFunc(m.Saisons, func(x poidsSaison) bool { return x.Numero == saison })
		if i < 0 {
			i = len(m.Saisons)
			m.Saisons = append(m.Saisons, poidsSaison{Numero: saison})
		}
		m.Saisons[i].octets += size
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]poidsMedia, 0, len(par))
	for _, m := range par {
		m.Taille = goSize(m.octets)
		rang := func(n int) int { // spéciaux puis fichiers sans épisode, après les vraies saisons
			if n <= 0 {
				return math.MaxInt32 - n
			}
			return n
		}
		sort.Slice(m.Saisons, func(i, j int) bool { return rang(m.Saisons[i].Numero) < rang(m.Saisons[j].Numero) })
		for i := range m.Saisons {
			x := &m.Saisons[i]
			switch x.Taille = goSize(x.octets); x.Numero {
			case -1:
				x.Nom = "Autres fichiers"
			case 0:
				x.Nom = "Épisodes spéciaux"
			default:
				x.Nom = fmt.Sprintf("Saison %d", x.Numero)
			}
		}
		out = append(out, *m)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].octets != out[j].octets {
			return out[i].octets > out[j].octets
		}
		return out[i].Titre < out[j].Titre
	})
	return out, nil
}
