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

// Assistant de stockage : la barre du disque, découpée par dossier racine (accueil, réglages), puis les médias d'un
// dossier, du plus gros au plus petit.

// teintesParts : nombre de teintes de la barre (.part-1 à .part-5, de la plus forte à la plus pâle) ; les dossiers
// suivants gardent la dernière. L'ordre de la barre est celui de la liste : la teinte n'est jamais seule à désigner.
const teintesParts = 5

// Nom : le dernier élément du chemin (le chemin entier reste au survol).
func (f folderRow) Nom() string { return path.Base(f.Path) }

// Lien : la page des médias du dossier.
func (f folderRow) Lien() string { return "/stockage?dossier=" + url.QueryEscape(f.Path) }

// segment : un morceau de la barre, en centièmes du disque.
type segment struct {
	Classe, Titre string
	X, Largeur    string
}

// barre classe les dossiers du plus gros au plus petit et découpe la barre : un morceau par dossier, le reste de
// l'espace occupé, puis la place que prendront les téléchargements en cours. Ce qui n'est pas couvert est libre.
// total : taille du disque ; 0 si elle est inconnue, la barre montre alors la répartition entre les dossiers.
func (g *storageGroup) barre(total int64) {
	fs := g.Folders
	sort.SliceStable(fs, func(i, j int) bool { return fs[i].Octets > fs[j].Octets })
	var somme int64
	for _, f := range fs {
		somme += f.Octets
	}
	ref := float64(max(total, somme))
	if ref == 0 {
		return
	}
	x := 0.0
	pose := func(classe, titre string, part float64) {
		if part = min(part, 100-x); part <= 0 {
			return
		}
		jour := min(0.15, part/4) // fin espace entre deux morceaux
		g.Segments = append(g.Segments, segment{classe, titre, fmt.Sprintf("%.3f", x), fmt.Sprintf("%.3f", part-jour)})
		x += part
	}
	for i := range fs {
		f := &fs[i]
		f.Teinte = min(i+1, teintesParts)
		pose(fmt.Sprintf("part-%d", f.Teinte), f.Nom()+" : "+f.Used, 100*float64(f.Octets)/ref)
	}
	if !g.HasVolume {
		return
	}
	if reste := g.Occupe - x; reste >= 0.1 {
		g.Autres = humanSize(int64(reste / 100 * ref))
		pose("part-autres", "Autres fichiers : "+g.Autres, reste)
	}
	if g.Prevu > x {
		g.EnCours = humanSize(int64((g.Prevu - x) / 100 * ref))
		pose("part-prevue", "Téléchargements en cours : "+g.EnCours, g.Prevu-x)
	}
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
	Lien                    string // la page, sans son tri
	Medias                  []poidsMedia
	Absent                  bool // disque ou dossier absent : rien ne peut être supprimé
	CanDelete               bool
	ParNom                  bool // tri alphabétique ; sinon du plus gros au plus petit
}

func dirExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.IsDir()
}

// stockage affiche les médias d'un dossier racine, par taille ou par ordre alphabétique (?tri=nom).
func (s *Server) stockage(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	dir := r.URL.Query().Get("dossier")
	if !slices.Contains(addmedia.Roots(s.Store.DB), dir) {
		s.notFound(w, r, sess)
		return
	}
	parNom := r.URL.Query().Get("tri") == "nom"
	ms, err := s.poids(dir, parNom)
	if err != nil {
		s.fail(w, err)
		return
	}
	d := stockageData{Dossier: dir, Medias: ms, Retour: folderRow{Path: dir}.Lien(), CanDelete: s.canDelete(), Absent: !dirExists(dir), ParNom: parNom, Lien: folderRow{Path: dir}.Lien()}
	if parNom { // la suppression revient sur la page telle qu'elle était triée
		d.Retour += "&tri=nom"
	}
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
func (s *Server) poids(dir string, parNom bool) ([]poidsMedia, error) {
	prefix := strings.TrimRight(dir, "/") + "/"
	rows, err := s.Store.DB.Query(`SELECT m.id, m.title, m.kind, f.size,
			COALESCE((SELECT MIN(e.season) FROM episode e WHERE e.media_id=m.id AND e.file_src_id=f.src_id), -1),
			EXISTS (SELECT 1 FROM download d WHERE d.kind=m.kind AND d.media_src_id=m.src_id AND d.state='imported')
		FROM media m JOIN media_file f ON f.media_id=m.id
		WHERE substr(m.path, 1, length(?))=? ORDER BY `+triTitre+`, m.id`, prefix, prefix)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	par := map[int64]*poidsMedia{}
	var ordre []*poidsMedia // alphabétique, comme la bibliothèque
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
			par[id], ordre = m, append(ordre, m)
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
	for _, m := range ordre {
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
	if !parNom {
		sort.SliceStable(out, func(i, j int) bool { return out[i].octets > out[j].octets })
	}
	return out, nil
}
