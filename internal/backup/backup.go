// Package backup crée des sauvegardes cohérentes de la base SQLite (VACUUM INTO),
// vérifie leur intégrité et applique la rétention.
package backup

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const prefix = "mediahub-"
const suffix = ".db"

// MaxKeep : nombre maximal de sauvegardes conservées, quelle que soit la configuration.
const MaxKeep = 7

// Run écrit une sauvegarde dans dir, la vérifie, puis supprime les plus anciennes au-delà de keep.
// Elle renvoie le chemin du fichier créé. Une sauvegarde invalide est supprimée et signalée en erreur.
func Run(db *sql.DB, dir string, keep int, at time.Time) (string, error) {
	if keep <= 0 || keep > MaxKeep {
		keep = MaxKeep
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", fmt.Errorf("création de %s: %w", dir, err)
	}
	dst := filepath.Join(dir, prefix+at.UTC().Format("20060102-150405")+suffix)
	for i := 0; i < 120; i++ { // deux sauvegardes dans la même seconde : on décale d'une seconde
		if _, err := os.Stat(dst); err != nil {
			break
		}
		at = at.Add(time.Second)
		dst = filepath.Join(dir, prefix+at.UTC().Format("20060102-150405")+suffix)
	}
	if _, err := os.Stat(dst); err == nil {
		return "", fmt.Errorf("la sauvegarde %s existe déjà", dst)
	}
	// VACUUM INTO n'accepte pas de paramètre lié : on échappe les apostrophes.
	q := "VACUUM INTO '" + strings.ReplaceAll(filepath.ToSlash(dst), "'", "''") + "'"
	if _, err := db.Exec(q); err != nil {
		os.Remove(dst)
		return "", fmt.Errorf("sauvegarde: %w", err)
	}
	// SQLite crée un fichier lisible par tous ; il contient les mots de passe hachés et les sessions
	if err := os.Chmod(dst, 0o600); err != nil {
		os.Remove(dst)
		return "", fmt.Errorf("sauvegarde: %w", err)
	}
	if err := Verify(dst); err != nil {
		os.Remove(dst)
		return "", fmt.Errorf("sauvegarde invalide, supprimée: %w", err)
	}
	if err := prune(dir, keep); err != nil {
		return dst, fmt.Errorf("rétention: %w", err)
	}
	return dst, nil
}

// Verify ouvre le fichier et exécute PRAGMA integrity_check.
func Verify(path string) error {
	db, err := sql.Open("sqlite", path+"?_pragma=query_only(1)")
	if err != nil {
		return err
	}
	defer db.Close()
	var res string
	if err := db.QueryRow(`PRAGMA integrity_check`).Scan(&res); err != nil {
		return err
	}
	if res != "ok" {
		return fmt.Errorf("integrity_check: %s", res)
	}
	return nil
}

// Prune supprime les sauvegardes au-delà des MaxKeep plus récentes.
func Prune(dir string) error { return prune(dir, MaxKeep) }

func prune(dir string, keep int) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), prefix) && strings.HasSuffix(e.Name(), suffix) {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names) // le nom contient la date : ordre chronologique
	for len(names) > keep {
		if err := os.Remove(filepath.Join(dir, names[0])); err != nil {
			return err
		}
		names = names[1:]
	}
	return nil
}

// Latest renvoie le chemin et la date de la sauvegarde la plus récente, ou "" s'il n'y en a pas.
func Latest(dir string) (string, time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", time.Time{}
	}
	var best string
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), prefix) && strings.HasSuffix(e.Name(), suffix) && e.Name() > best {
			best = e.Name()
		}
	}
	if best == "" {
		return "", time.Time{}
	}
	t, err := time.Parse("20060102-150405", strings.TrimSuffix(strings.TrimPrefix(best, prefix), suffix))
	if err != nil {
		return filepath.Join(dir, best), time.Time{}
	}
	return filepath.Join(dir, best), t
}

// Info décrit un fichier de sauvegarde.
type Info struct {
	Name string
	At   time.Time
	Size int64
}

// List renvoie les sauvegardes de dir, de la plus récente à la plus ancienne.
func List(dir string) []Info {
	des, _ := os.ReadDir(dir)
	var out []Info
	for _, d := range des {
		n := d.Name()
		if d.IsDir() || !strings.HasPrefix(n, prefix) || !strings.HasSuffix(n, suffix) {
			continue
		}
		if fi, err := d.Info(); err == nil {
			out = append(out, Info{n, fi.ModTime(), fi.Size()})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name > out[j].Name })
	return out
}

const pendingName = "restore.pending"

// Stage prépare la restauration de la sauvegarde `name` (dans dir) au prochain démarrage : vérifie le fichier puis dépose un marqueur dans dataDir.
func Stage(dir, dataDir, name string) error {
	if name != filepath.Base(name) || !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, suffix) {
		return fmt.Errorf("nom de sauvegarde invalide")
	}
	p := filepath.Join(dir, name)
	if err := Verify(p); err != nil {
		return fmt.Errorf("sauvegarde inutilisable : %w", err)
	}
	return os.WriteFile(filepath.Join(dataDir, pendingName), []byte(p), 0o600)
}

// ApplyPending applique une restauration en attente, avant l'ouverture de la base. L'ancienne base est conservée à côté
// (mediahub.db.avant-restauration-…). Renvoie le fichier restauré ("" si rien à faire).
func ApplyPending(dataDir string, now time.Time) (string, error) {
	marker := filepath.Join(dataDir, pendingName)
	b, err := os.ReadFile(marker)
	if err != nil {
		return "", nil
	}
	src := strings.TrimSpace(string(b))
	defer os.Remove(marker)
	if err := Verify(src); err != nil {
		return "", fmt.Errorf("restauration annulée, sauvegarde invalide : %w", err)
	}
	db := filepath.Join(dataDir, "mediahub.db")
	keep := db + ".avant-restauration-" + now.UTC().Format("20060102-150405")
	if err := os.Rename(db, keep); err != nil {
		return "", fmt.Errorf("mise de côté de la base actuelle : %w", err)
	}
	for _, ext := range []string{"-wal", "-shm"} {
		_ = os.Rename(db+ext, keep+ext)
	}
	data, err := os.ReadFile(src)
	if err == nil {
		err = os.WriteFile(db, data, 0o640)
	}
	if err != nil {
		_ = os.Rename(keep, db) // retour arrière
		return "", err
	}
	return src, nil
}
