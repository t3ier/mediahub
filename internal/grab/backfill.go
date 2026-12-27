package grab

import "path/filepath"

// BackfillInfo lit les pistes des fichiers qui n'en ont pas encore (importés avant la lecture, ou lecture
// interrompue). skip retient les échecs pour ne pas les relire sans fin.
func (s *Service) BackfillInfo(max int, skip map[int64]bool) (done int) {
	if s.Probe == nil {
		return 0
	}
	rows, err := s.DB.Query(`SELECT f.id, m.path, f.relative_path, COALESCE(f.scene_name,'') FROM media_file f
		JOIN media m ON m.id=f.media_id WHERE COALESCE(f.media_info,'')='' ORDER BY f.id DESC`)
	if err != nil {
		return 0
	}
	type file struct {
		id          int64
		path, scene string
	}
	var todo []file
	for rows.Next() && len(todo) < max {
		var f file
		var dir, rel string
		if rows.Scan(&f.id, &dir, &rel, &f.scene) == nil && !skip[f.id] {
			f.path = filepath.Join(dir, filepath.FromSlash(rel))
			todo = append(todo, f)
		}
	}
	rows.Close()
	for _, f := range todo {
		info, err := s.Probe(f.path, f.scene)
		if err != nil || info == nil {
			skip[f.id] = true
			continue
		}
		if _, err := s.DB.Exec(`UPDATE media_file SET media_info=? WHERE id=?`, infoJSON(info), f.id); err == nil {
			done++
		}
	}
	return done
}
