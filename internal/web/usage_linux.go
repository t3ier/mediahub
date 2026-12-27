//go:build linux

package web

import (
	"io/fs"
	"syscall"
)

// fileUse : octets réellement occupés sur le disque par un fichier (blocs alloués ; un fichier à liens physiques
// multiples n'est compté qu'une fois, comme le fait `du`).
func fileUse(fi fs.FileInfo, seen map[[2]uint64]bool) int64 {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fi.Size()
	}
	if st.Nlink > 1 {
		k := [2]uint64{uint64(st.Dev), uint64(st.Ino)}
		if seen[k] {
			return 0
		}
		seen[k] = true
	}
	return int64(st.Blocks) * 512
}
