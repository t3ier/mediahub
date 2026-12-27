package web

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
)

// Changement de dossier d'un média : on déplace (renommage) quand l'ancien dossier est joignable et modifiable, on
// copie quand il ne peut pas être déplacé (autre disque, lecture seule), et on ne touche à rien quand il est
// injoignable : les prochains téléchargements arriveront simplement dans le nouveau dossier.

var (
	renameFn = os.Rename // remplaçable par les tests
	moving   sync.Map    // id du média -> struct{} : copie en cours
)

// treeSize : nombre de fichiers et d'octets d'une arborescence.
func treeSize(root string) (files int, bytes int64, err error) {
	err = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() {
			info, e := d.Info()
			if e != nil {
				return e
			}
			files++
			bytes += info.Size()
		}
		return nil
	})
	return
}

// copyTree copie src vers dst (dst ne doit pas exister) : dossiers, fichiers, liens symboliques.
func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		to := filepath.Join(dst, rel)
		switch {
		case d.IsDir():
			return os.MkdirAll(to, 0o775)
		case d.Type()&fs.ModeSymlink != 0:
			l, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(l, to)
		case d.Type().IsRegular():
			return copyFile(p, to)
		}
		return nil // sockets, périphériques : ignorés
	})
}

func copyFile(src, dst string) (err error) {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	info, err := in.Stat()
	if err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, info.Mode().Perm()|0o200)
	if err != nil {
		return err
	}
	defer func() {
		if e := out.Close(); err == nil {
			err = e
		}
	}()
	_, err = io.Copy(out, in)
	return err
}

// copyThenSwitch copie src dans dst via un dossier temporaire, vérifie le résultat (même nombre de fichiers et d'octets),
// puis le met en place. Renvoie le nombre de fichiers. Rien n'est supprimé ici.
func copyThenSwitch(src, dst string) (int, error) {
	files, size, err := treeSize(src)
	if err != nil {
		return 0, err
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o775); err != nil {
		return 0, fmt.Errorf("dossier racine inaccessible : %w", err)
	}
	tmp := dst + ".mh-copie"
	_ = os.RemoveAll(tmp) // reste d'une copie interrompue
	if err := copyTree(src, tmp); err != nil {
		_ = os.RemoveAll(tmp)
		return 0, fmt.Errorf("copie interrompue : %w", err)
	}
	if f, b, err := treeSize(tmp); err != nil || f != files || b != size {
		_ = os.RemoveAll(tmp)
		return 0, errors.New("la copie ne correspond pas à l'original (fichiers ou tailles différents)")
	}
	if f, b, err := treeSize(src); err != nil || f != files || b != size {
		_ = os.RemoveAll(tmp)
		return 0, errors.New("l'original a changé pendant la copie : recommence")
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.RemoveAll(tmp)
		return 0, err
	}
	return files, nil
}
