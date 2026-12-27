//go:build linux

package web

import (
	"errors"
	"syscall"
)

// refusEcriture : pourquoi le service ne peut pas écrire dans ce dossier (nil s'il le peut). Tient compte du système de
// fichiers en lecture seule et du bac à sable systemd (ReadWritePaths).
func refusEcriture(p string) refus {
	err := syscall.Access(p, 2)
	switch {
	case err == nil:
		return refusAucun
	case errors.Is(err, syscall.EROFS):
		return refusLectureSeule
	default:
		return refusDroits
	}
}
