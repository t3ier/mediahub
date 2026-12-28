// Package importer : import d'un film téléchargé dans la bibliothèque (plan §4.6).
//
// Règles : hardlink d'abord, copie de repli ; jamais d'écrasement ; un fichier remplacé est supprimé
// définitivement, mais seulement une fois le nouveau en place ; un fichier ambigu part en quarantaine ; les
// opérations sont idempotentes (rejouer un import déjà fait ne change rien).
package importer

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

var videoExt = map[string]bool{".mkv": true, ".mp4": true, ".avi": true, ".m4v": true, ".mov": true, ".ts": true, ".wmv": true, ".mpg": true, ".mpeg": true}

// ErrQuarantine : le contenu est ambigu, un humain doit trancher. Le fichier téléchargé n'est pas touché.
type ErrQuarantine struct {
	Reason   string
	SameName bool // un autre fichier porte déjà le nom de destination
}

func (e *ErrQuarantine) Error() string { return "quarantaine: " + e.Reason }

// MinFreeBytes : marge d'espace libre conservée lors d'une copie (100 Mo).
var MinFreeBytes uint64 = 100 << 20

// ErrNoVideo : aucune vidéo exploitable dans le téléchargement.
var ErrNoVideo = errors.New("aucune vidéo dans le téléchargement")

type MovieInput struct {
	Choice   string                // vidéo désignée à la main (nom du fichier) : prise telle quelle, elle remplace le fichier en place
	Progress func(done, total int) // avancement de la mise en place ; peut être nil
	// SameName dit si le nouveau doit remplacer le fichier en place qui porte le même nom (nil : quarantaine).
	SameName    func(old string) bool
	ContentPath string   // fichier ou dossier téléchargé
	MovieDir    string   // dossier du film dans la bibliothèque
	OldFiles    []string // fichiers vidéo actuels du film (chemins absolus), remplacés par l'import
	StagingDir  string   // dossier de copie de repli (même volume que la bibliothèque)
	MinBytes    int64    // taille minimale d'une vidéo (les échantillons sont plus petits)
	DryRun      bool
	// Name donne le nom du fichier dans la bibliothèque, sans extension (renommage à l'import). Nil ou "" : nom d'origine.
	Name func(videoPath string) string
}

type MovieResult struct {
	Dest     string   // fichier vidéo dans la bibliothèque
	Linked   bool     // hardlink (sinon copie)
	Subs     []string // sous-titres importés
	Replaced []string // anciens fichiers supprimés (ou à supprimer, en simulation)
	Already  bool     // l'import était déjà fait
}

type file struct {
	path string
	size int64
}

func walk(root string) ([]file, error) {
	st, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return []file{{root, st.Size()}}, nil
	}
	var out []file
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "_UNPACK_" || d.Name() == "_FAILED_") {
			return fs.SkipDir // dossiers de travail des clients de téléchargement
		}
		if d.Type().IsRegular() {
			if info, e := d.Info(); e == nil {
				out = append(out, file{p, info.Size()})
			}
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].path < out[j].path })
	return out, err
}

var dangerousExt = map[string]bool{".exe": true, ".bat": true, ".cmd": true, ".com": true, ".scr": true, ".lnk": true, ".vbs": true, ".js": true,
	".jar": true, ".msi": true, ".ps1": true, ".sh": true, ".apk": true, ".dll": true, ".iso": true}

// dangerous renvoie le premier fichier à l'extension exécutable (téléchargement piégé), ou "".
func dangerous(files []file) string {
	for _, f := range files {
		if dangerousExt[strings.ToLower(filepath.Ext(f.path))] {
			return filepath.Base(f.path)
		}
	}
	return ""
}

func isSample(p string) bool {
	l := strings.ToLower(filepath.ToSlash(p))
	return strings.Contains(l, "sample") || strings.Contains(l, "/extras/") || strings.Contains(l, "/featurettes/")
}

// pickVideo choisit la vidéo du film. Plusieurs vidéos de taille comparable : quarantaine.
func pickVideo(files []file, minBytes int64) (file, error) {
	var vids []file
	hasArchive := false
	for _, f := range files {
		ext := strings.ToLower(filepath.Ext(f.path))
		if ext == ".rar" || ext == ".zip" || ext == ".7z" {
			hasArchive = true
		}
		if !isSample(f.path) && f.size >= minBytes && videoExtOf(f.path) != "" {
			vids = append(vids, f)
		}
	}
	if len(vids) == 0 {
		if hasArchive {
			return file{}, &ErrQuarantine{Reason: "archive (.rar/.zip/.7z) non gérée"}
		}
		return file{}, ErrNoVideo
	}
	sort.Slice(vids, func(i, j int) bool { return vids[i].size > vids[j].size })
	if len(vids) > 1 && vids[1].size*10 >= vids[0].size*7 { // deuxième vidéo ≥ 70 % de la première
		return file{}, &ErrQuarantine{Reason: fmt.Sprintf("%d vidéos de taille comparable (pack ou doublon)", len(vids))}
	}
	return vids[0], nil
}

// ImportMovie importe la vidéo (et ses sous-titres) dans MovieDir.
func ImportMovie(in MovieInput) (*MovieResult, error) {
	if !in.DryRun {
		recoverAside(in.OldFiles)
	}
	files, err := walk(in.ContentPath)
	if err != nil {
		return nil, fmt.Errorf("lecture du téléchargement: %w", err)
	}
	if bad := dangerous(files); bad != "" {
		return nil, &ErrQuarantine{Reason: "fichier exécutable dans le téléchargement : " + bad}
	}
	choice := files
	if in.Choice != "" {
		choice = nil
		for _, f := range files {
			if filepath.Base(f.path) == in.Choice {
				choice = []file{f}
			}
		}
	}
	vid, err := pickVideo(choice, in.MinBytes)
	if err != nil {
		return nil, err
	}
	stem, ext := stemExt(vid.path)
	newStem := stem
	if in.Name != nil {
		if n := in.Name(vid.path); n != "" {
			newStem = n
		}
	}
	// les sous-titres qui portent le nom de la vidéo suivent son nouveau nom
	subName := func(p string) string {
		b := filepath.Base(p)
		if newStem != stem && strings.HasPrefix(b, stem) {
			return newStem + b[len(stem):]
		}
		return b
	}
	res := &MovieResult{Dest: filepath.Join(in.MovieDir, newStem+ext)}
	var over []string // fichier en place de même nom, à remplacer

	if dst, err := os.Stat(res.Dest); err == nil {
		src, _ := os.Stat(vid.path)
		if os.SameFile(src, dst) {
			res.Already = true // même inode : déjà importé
		} else if (in.SameName != nil || in.Choice != "") && slices.Contains(in.OldFiles, res.Dest) {
			// même nom que le fichier du film qu'on remplace : le meilleur des deux reste
			if in.Choice == "" && !in.SameName(res.Dest) {
				return nil, ErrKept
			}
			over = []string{res.Dest}
		} else if dst.Size() == src.Size() {
			// même nom et même taille mais autre fichier : on ne l'écrase pas, quarantaine.
			return nil, &ErrQuarantine{Reason: "un fichier de même nom existe déjà dans la bibliothèque"}
		} else {
			return nil, &ErrQuarantine{Reason: "un fichier de même nom mais différent existe déjà dans la bibliothèque"}
		}
	}

	if in.DryRun {
		for _, f := range files {
			if strings.ToLower(filepath.Ext(f.path)) == ".srt" && !isSample(f.path) {
				res.Subs = append(res.Subs, filepath.Join(in.MovieDir, subName(f.path)))
			}
		}
		for _, o := range in.OldFiles {
			if o != res.Dest {
				res.Replaced = append(res.Replaced, o)
			}
		}
		return res, nil
	}

	// l'ancien fichier est mis de côté ; tout retour avant sa suppression lui rend son nom
	olds, err := setAside(in.OldFiles, []string{vid.path}, []string{res.Dest})
	if err != nil {
		return nil, fmt.Errorf("remplacement de l'ancien fichier: %w", err)
	}
	defer olds.restore()
	// l'ancien fichier de même nom est écarté à part (une destination n'est jamais touchée par setAside)
	under, err := setAside(over, []string{vid.path}, nil)
	if err != nil {
		return nil, fmt.Errorf("remplacement de l'ancien fichier: %w", err)
	}
	done := false
	defer func() {
		if !done {
			under.discard()
		}
	}()

	if !res.Already {
		if err := os.MkdirAll(in.MovieDir, 0o775); err != nil {
			return nil, err
		}
		linked, err := place(vid.path, res.Dest, in.StagingDir)
		if err != nil {
			return nil, err
		}
		res.Linked = linked
	}
	if in.Progress != nil {
		in.Progress(1, 1)
	}
	for _, f := range files {
		if strings.ToLower(filepath.Ext(f.path)) != ".srt" || isSample(f.path) {
			continue
		}
		dst := filepath.Join(in.MovieDir, subName(f.path))
		if _, err := os.Lstat(dst); err == nil {
			continue // jamais d'écrasement
		}
		if _, err := place(f.path, dst, in.StagingDir); err == nil {
			res.Subs = append(res.Subs, dst)
		}
	}
	// Remplacement : seulement après la réussite de l'import du nouveau fichier.
	if res.Replaced, err = append(olds, under...).remove([]string{res.Dest}); err != nil {
		return nil, err
	}
	done = true
	return res, nil
}

var linkFn = os.Link // remplacé dans les tests pour faire échouer la mise en place

// place crée dst depuis src : hardlink, sinon copie via le dossier de staging puis renommage atomique.
// Ne remplace jamais un fichier existant.
func place(src, dst, staging string) (linked bool, err error) {
	if _, e := os.Lstat(dst); e == nil {
		return false, fmt.Errorf("%s existe déjà", filepath.Base(dst))
	}
	if err := linkFn(src, dst); err == nil {
		return true, nil
	}
	return false, copyVia(src, dst, staging)
}

// copyVia copie src dans le dossier de staging (même volume que dst), synchronise sur disque puis renomme.
func copyVia(src, dst, staging string) error {
	if err := os.MkdirAll(staging, 0o775); err != nil {
		return err
	}
	// Une copie consomme de la place (pas un hardlink) : on garde au moins MinFreeBytes de marge, comme
	// « minimumFreeSpaceWhenImporting » de Sonarr/Radarr (100 Mo).
	if st, err := os.Stat(src); err == nil {
		if free, ok := freeBytes(staging); ok && free < uint64(st.Size())+MinFreeBytes {
			return fmt.Errorf("espace disque insuffisant pour copier %s (%d Mo libres, %d Mo requis plus la marge)", filepath.Base(src), free>>20, st.Size()>>20)
		}
	}
	tmp, err := os.CreateTemp(staging, "mh-*.part")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	in, err := os.Open(src)
	if err != nil {
		tmp.Close()
		return err
	}
	defer in.Close()
	if _, err := io.Copy(tmp, in); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	_ = os.Chmod(tmp.Name(), 0o664)
	if err := os.Rename(tmp.Name(), dst); err != nil {
		return err
	}
	return nil
}

// PruneEmpty supprime les sous-dossiers vides de root (jamais root lui-même ni un dossier contenant quoi que ce soit).
func PruneEmpty(root string) int {
	n := 0
	var walk func(string)
	walk = func(d string) {
		des, err := os.ReadDir(d)
		if err != nil {
			return
		}
		for _, e := range des {
			if e.IsDir() {
				sub := filepath.Join(d, e.Name())
				walk(sub)
				if os.Remove(sub) == nil { // échoue si non vide : c'est voulu
					n++
				}
			}
		}
	}
	walk(root)
	return n
}
