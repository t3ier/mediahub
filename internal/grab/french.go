package grab

import (
	"io/fs"
	"path/filepath"
	"strings"

	"mediahub/internal/decision"
)

// withoutFrench : première vidéo du téléchargement dont toutes les pistes audio sont identifiées et aucune n'est
// française, quand le profil du média exige le français (il pénalise « Sans audio français »). Vide : rien à redire.
// Un choix fait dans « Résoudre » passe outre. Le contrôle a lieu avant que l'ancien fichier soit touché.
func (s *Service) withoutFrench(id int, kind string, media int, content string) string {
	if s.Probe == nil || s.choices(id) != nil || !s.requiresFrench(kind, media) {
		return ""
	}
	var found string
	_ = filepath.WalkDir(content, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || found != "" || strings.Contains(strings.ToLower(d.Name()), "sample") {
			return nil
		}
		switch strings.ToLower(filepath.Ext(p)) {
		case ".mkv", ".mp4", ".avi", ".m4v", ".ts":
		default:
			return nil
		}
		info, err := s.Probe(p, d.Name())
		if err != nil || info == nil || info.AudioLanguages == "" || info.AudioUntagged {
			return nil
		}
		for _, l := range strings.Split(info.AudioLanguages, "/") {
			switch l {
			case "fre", "fra", "und", "mis", "mul", "zxx", "":
				return nil
			}
		}
		found = d.Name()
		return nil
	})
	return found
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
