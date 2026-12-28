package grab

import (
	"io/fs"
	"path/filepath"
	"strings"
)

// readers : lectures de fichiers menées de front. Sur un disque occupé, une lecture coûte des secondes ; à quatre,
// chacune revient environ trois fois moins cher (mesuré sur la machine).
const readers = 4

// readAhead lit à l'avance les pistes des vidéos qui attendent leur import : l'import, qui reste un par un, les trouve
// alors en mémoire. Ne touche ni à la base ni aux fichiers.
func (s *Service) readAhead(dirs []string) {
	if s.Probe == nil || s.ImportMode != ModeLive {
		return
	}
	var files []string
	for _, d := range dirs {
		if _, done := s.ahead.LoadOrStore(d, true); done || d == "" {
			continue
		}
		_ = filepath.WalkDir(d, func(p string, e fs.DirEntry, err error) error {
			switch strings.ToLower(filepath.Ext(p)) {
			case ".mkv", ".mp4", ".avi", ".m4v", ".ts":
				if err == nil && !e.IsDir() {
					files = append(files, p)
				}
			}
			return nil
		})
	}
	if len(files) == 0 {
		return
	}
	probe, ch := s.Probe, make(chan string, len(files))
	for _, f := range files {
		ch <- f
	}
	close(ch)
	for range readers {
		go func() {
			for f := range ch {
				_, _ = probe(f, filepath.Base(f))
			}
		}()
	}
}
