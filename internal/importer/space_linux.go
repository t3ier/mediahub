//go:build linux

package importer

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// freeBytes : octets disponibles sur le volume de path (ok=false si inconnu).
func freeBytes(path string) (uint64, bool) {
	f, _, ok := Space(path)
	return f, ok
}

// Space : octets libres et totaux du volume contenant path.
func Space(path string) (free, total uint64, ok bool) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(path, &st); err != nil {
		return 0, 0, false
	}
	return st.Bavail * uint64(st.Bsize), st.Blocks * uint64(st.Bsize), true
}

// Mounted : path est un point de montage (son volume diffère de celui du dossier parent). Un point de montage vide,
// disque absent, appartient encore au disque système.
func Mounted(path string) bool {
	var a, b syscall.Stat_t
	if syscall.Stat(path, &a) != nil || syscall.Stat(filepath.Dir(strings.TrimRight(path, "/")), &b) != nil {
		return false
	}
	return a.Dev != b.Dev
}

// VolumeProblem dit pourquoi le volume qui porte path n'est pas utilisable, ou "" s'il l'est (ou si on ne sait pas).
// Un disque décroché reste « monté » : le système répond encore sur sa taille et sur ce qu'il a en mémoire. On lit donc
// l'état du périphérique lui-même, et on regarde si le système de fichiers est repassé en lecture seule après erreur.
func VolumeProblem(path string) string {
	var st syscall.Stat_t
	if err := syscall.Stat(path, &st); err != nil {
		if err == syscall.EIO {
			return "disque hors ligne (erreurs d'entrée/sortie)"
		}
		return ""
	}
	maj, min := (st.Dev>>8)&0xfff|(st.Dev>>32)&^0xfff, st.Dev&0xff|(st.Dev>>12)&^0xff
	base := fmt.Sprintf("/sys/dev/block/%d:%d/", maj, min)
	for _, p := range []string{base + "device/state", base + "../device/state"} { // disque entier, ou partition
		if b, err := os.ReadFile(p); err == nil {
			if s := strings.TrimSpace(string(b)); s != "running" && s != "live" && s != "" { // « live » : état d'un disque NVMe sain
				return "disque hors ligne (erreurs d'entrée/sortie)"
			}
			break
		}
	}
	var fs syscall.Statfs_t
	if syscall.Statfs(path, &fs) == nil && fs.Flags&1 != 0 /* ST_RDONLY */ {
		return "disque en lecture seule"
	}
	return ""
}
