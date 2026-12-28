package grab

import (
	"io/fs"
	"path/filepath"
	"strings"

	"mediahub/internal/decision"
)

// withoutFrench : parmi les vidéos qui vont être importées, la première dont toutes les pistes audio sont identifiées
// et aucune n'est française, quand le profil du média exige le français. Les bonus ne comptent pas. Un choix fait
// dans « Résoudre » passe outre. Le contrôle a lieu avant que l'ancien fichier soit touché.
func (s *Service) withoutFrench(id int, kind string, media int, content string) string {
	if s.Probe == nil || s.choices(id) != nil || !s.requiresFrench(kind, media) {
		return ""
	}
	var paths, names []string
	var biggest string
	var size int64
	_ = filepath.WalkDir(content, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.Contains(strings.ToLower(d.Name()), "sample") {
			return nil
		}
		switch strings.ToLower(filepath.Ext(p)) {
		case ".mkv", ".mp4", ".avi", ".m4v", ".ts":
		default:
			return nil
		}
		paths, names = append(paths, p), append(names, d.Name())
		if i, err := d.Info(); err == nil && i.Size() > size {
			biggest, size = p, i.Size()
		}
		return nil
	})
	if kind == "series" {
		matches, err := s.Preview(id, names)
		if err != nil {
			return ""
		}
		kept := paths[:0]
		for i, m := range matches {
			if m.Import {
				kept = append(kept, paths[i])
			}
		}
		paths = kept
	} else if biggest != "" {
		paths = []string{biggest}
	}
	for _, p := range paths {
		if info, err := s.Probe(p, filepath.Base(p)); err == nil && info != nil && noFrench(info.AudioLanguages, info.AudioUntagged) {
			return filepath.Base(p)
		}
	}
	return ""
}

// noFrench : toutes les pistes ont une langue connue et aucune n'est le français.
func noFrench(languages string, untagged bool) bool {
	if languages == "" || untagged {
		return false
	}
	for _, l := range strings.Split(languages, "/") {
		switch l {
		case "fre", "fra", "und", "mis", "mul", "zxx", "":
			return false
		}
	}
	return true
}

func (s *Service) requiresFrench(kind string, media int) bool {
	app := "radarr"
	if kind == "series" {
		app = "sonarr"
	}
	var format int
	var raw []byte
	if s.DB.QueryRow(`SELECT src_id FROM custom_format WHERE app=? AND name=?`, app, fmtSansFR).Scan(&format) != nil ||
		s.DB.QueryRow(`SELECT p.raw FROM quality_profile p JOIN media m ON m.quality_profile_id=p.src_id WHERE p.app=? AND m.kind=? AND m.src_id=?`, app, kind, media).Scan(&raw) != nil {
		return false
	}
	p, err := decision.ParseProfile(raw)
	return err == nil && p.Score([]int{format}) < 0
}
