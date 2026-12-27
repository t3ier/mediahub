package importer

import (
	"io"
	"os"
	"path/filepath"
	"strings"
)

// videoExtOf donne l'extension vidéo d'un fichier : la sienne si elle est connue, sinon celle que dit son contenu
// (certains torrents livrent la vidéo sans extension). Vide si ce n'est pas une vidéo.
func videoExtOf(p string) string {
	ext := strings.ToLower(filepath.Ext(p))
	if videoExt[ext] {
		return ext
	}
	if dangerousExt[ext] || ext == ".rar" || ext == ".zip" || ext == ".7z" || ext == ".srt" {
		return ""
	}
	f, err := os.Open(p)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := make([]byte, 12)
	if _, err := io.ReadFull(f, h); err != nil {
		return ""
	}
	switch {
	case string(h[:4]) == "\x1a\x45\xdf\xa3":
		return ".mkv"
	case string(h[4:8]) == "ftyp":
		return ".mp4"
	case string(h[:4]) == "RIFF" && string(h[8:]) == "AVI ":
		return ".avi"
	}
	return ""
}

// stemExt découpe le nom d'une vidéo. Sans extension vidéo reconnue, tout le nom est le radical : filepath.Ext
// couperait « …x265-GROUPE » au dernier point.
func stemExt(p string) (string, string) {
	base := filepath.Base(p)
	if e := filepath.Ext(base); videoExt[strings.ToLower(e)] {
		return strings.TrimSuffix(base, e), e
	}
	return base, videoExtOf(p)
}
