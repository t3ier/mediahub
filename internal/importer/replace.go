package importer

import (
	"crypto/sha1"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Remplacement d'un fichier : l'ancien est renommé de côté, le nouveau mis en place, puis l'ancien supprimé
// définitivement. Il n'est jamais supprimé avant : en cas d'échec, il reprend son nom.

// asideSuffix : ce n'est pas une extension vidéo, un fichier de côté n'est donc jamais pris pour un média.
const asideSuffix = ".mh-ancien"

type oldFile struct{ orig, tmp string } // tmp == orig : c'est la source de l'import, elle garde son nom jusqu'à la fin

type oldFiles []oldFile

// asidePath : nom déterministe, dans le même dossier (même volume), pour qu'un import rejoué après un arrêt brutal
// retrouve le fichier mis de côté.
func asidePath(p string) string {
	base := filepath.Base(p)
	if len(base)+len(asideSuffix) > 255 { // nom déjà à la limite du système de fichiers
		base = fmt.Sprintf("%x", sha1.Sum([]byte(base)))
	}
	return filepath.Join(filepath.Dir(p), base+asideSuffix)
}

// isDest : old est une destination de l'import (y compris à la casse près sur un disque qui l'ignore).
func isDest(old string, dests []string) bool {
	for _, d := range dests {
		if old == d {
			return true
		}
		if strings.EqualFold(old, d) {
			a, e1 := os.Stat(old)
			b, e2 := os.Stat(d)
			if e1 == nil && e2 == nil && os.SameFile(a, b) {
				return true
			}
		}
	}
	return false
}

// recoverAside rend leur nom aux fichiers qu'un import interrompu a laissés de côté. À faire avant tout le reste :
// l'import rejoué peut s'arrêter (quarantaine, téléchargement disparu) avant d'arriver au remplacement.
func recoverAside(olds []string) {
	for _, old := range olds {
		oldFiles{{old, asidePath(old)}}.restore()
	}
}

// setAside met de côté les anciens fichiers. srcs : sources de l'import ; dests : destinations, jamais touchées.
func setAside(olds, srcs, dests []string) (out oldFiles, err error) {
	defer func() {
		if err != nil {
			out.restore()
			out = nil
		}
	}()
	seen := map[string]bool{}
	for _, old := range olds {
		if seen[old] || isDest(old, dests) {
			continue
		}
		seen[old] = true
		tmp := asidePath(old)
		_, errOld := os.Lstat(old)
		_, errTmp := os.Lstat(tmp)
		switch {
		case errors.Is(errOld, fs.ErrNotExist): // déjà parti : rien à remplacer
		case errOld != nil:
			return out, errOld
		case slices.Contains(srcs, old):
			out = append(out, oldFile{old, old})
		case errTmp == nil:
			return out, fmt.Errorf("%s existe déjà : à vérifier à la main", tmp)
		default:
			if err := os.Rename(old, tmp); err != nil {
				return out, err
			}
			out = append(out, oldFile{old, tmp})
		}
	}
	return out, nil
}

// restore rend leur nom aux fichiers mis de côté. Sans effet sur ceux déjà supprimés.
func (o oldFiles) restore() {
	for _, f := range o {
		if f.tmp == f.orig {
			continue
		}
		if _, err := os.Lstat(f.orig); errors.Is(err, fs.ErrNotExist) {
			_ = os.Rename(f.tmp, f.orig)
		}
	}
}

// discard abandonne un remplacement sous le même nom : le nouveau fichier posé est retiré, l'ancien reprend sa place.
func (o oldFiles) discard() {
	for _, f := range o {
		if _, err := os.Lstat(f.tmp); err == nil && f.tmp != f.orig {
			_ = os.Remove(f.orig)
			_ = os.Rename(f.tmp, f.orig)
		}
	}
}

// ErrKept : le fichier en place, de même nom, est au moins aussi bon ; rien n'est importé.
var ErrKept = errors.New("un fichier au moins aussi bon est déjà en place")

// remove supprime définitivement les anciens fichiers, seulement si toutes les destinations sont bien là. Renvoie les
// chemins supprimés ; un fichier qui résiste reprend son nom.
func (o oldFiles) remove(dests []string) ([]string, error) {
	for _, d := range dests {
		if _, err := os.Stat(d); err != nil {
			return nil, fmt.Errorf("nouveau fichier absent, ancien conservé: %w", err)
		}
	}
	var done []string
	for _, f := range o {
		if err := os.Remove(f.tmp); err != nil {
			oldFiles{f}.restore()
			continue
		}
		done = append(done, f.orig)
	}
	return done, nil
}
