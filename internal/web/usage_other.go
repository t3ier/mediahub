//go:build !linux

package web

import "io/fs"

// fileUse : hors Linux, la taille logique du fichier.
func fileUse(fi fs.FileInfo, _ map[[2]uint64]bool) int64 { return fi.Size() }
