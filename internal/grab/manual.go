package grab

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"mediahub/internal/parser"
)

// qualityID cherche l'identifiant d'une qualité par son nom dans les définitions importées (app : sonarr ou radarr).
func (s *Service) qualityID(app, name string) int {
	var raw string
	if s.DB.QueryRow(`SELECT json FROM arr_config WHERE app=? AND name='qualitydefinition'`, app).Scan(&raw) != nil {
		return 0
	}
	var defs []struct {
		Quality struct {
			ID   int    `json:"id"`
			Name string `json:"name"`
		} `json:"quality"`
	}
	if json.Unmarshal([]byte(raw), &defs) != nil {
		return 0
	}
	for _, d := range defs {
		if d.Quality.Name == name {
			return d.Quality.ID
		}
	}
	return 0
}

// ManualImport importe un dossier ou un fichier choisi par l'utilisateur pour un média, avec les mêmes garanties
// que l'import automatique (hardlink, quarantaine si ambigu, jamais d'écrasement). L'import doit être en mode live.
// Renvoie l'état final et le détail.
func (s *Service) ManualImport(ctx context.Context, kind string, mediaSrc int, path string, now time.Time) (state, detail string, err error) {
	if s.ImportMode != ModeLive {
		return "", "", fmt.Errorf("l'import n'est pas actif (automation.import_mode: live requis)")
	}
	if _, err := os.Stat(path); err != nil {
		return "", "", fmt.Errorf("chemin introuvable")
	}
	var known int
	if err := s.DB.QueryRow(`SELECT 1 FROM media WHERE kind=? AND src_id=?`, kind, mediaSrc).Scan(&known); err != nil {
		return "", "", fmt.Errorf("média inconnu")
	}
	title := filepath.Base(path)
	app, qname := "radarr", parser.ParseRadarr(title).Quality.Name
	if kind == "series" {
		app, qname = "sonarr", parser.ParseQuality(title).Name
	}
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	var season any
	res, err := s.DB.Exec(`INSERT INTO download(kind,media_src_id,season,episodes,title,indexer,info_hash,category,quality,quality_id,formats,languages,score,size,state,detail,grabbed_at,completed_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,'[]','[]',0,0,'completed','import manuel',?,?)`, kind, mediaSrc, season, "", title, "import manuel", "manual:"+hex.EncodeToString(b),
		"", qname, s.qualityID(app, qname), now.UTC().Format(time.RFC3339), now.UTC().Format(time.RFC3339))
	if err != nil {
		return "", "", err
	}
	id, _ := res.LastInsertId()
	if err := s.importOne(int(id), path, now); err != nil {
		_, _ = s.DB.Exec(`UPDATE download SET state='failed', detail=? WHERE id=?`, err.Error(), id)
		return "failed", err.Error(), err
	}
	_ = s.DB.QueryRow(`SELECT state, detail FROM download WHERE id=?`, id).Scan(&state, &detail)
	return state, detail, nil
}
