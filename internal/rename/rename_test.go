package rename

import (
	"os"
	"path/filepath"
	"testing"

	"mediahub/internal/store"
)

func TestPlanApply(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	db := st.DB
	dir := filepath.Join(root, "Ma Serie (2020)")
	db.Exec(`INSERT INTO arr_config(app,name,json) VALUES('sonarr','config_naming',?)`, `{"colonReplacementFormat":4,"multiEpisodeStyle":5,
	 "standardEpisodeFormat":"{Series TitleYear} - S{season:00}E{episode:00} - {Episode CleanTitle:90} {[Quality Full]}{-Release Group}","seasonFolderFormat":"Season {season:00}"}`)
	db.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,year,path,raw,series_type) VALUES(1,'series',1,'Ma Serie','ma serie',2020,?,'{}','standard')`, dir)
	db.Exec(`INSERT INTO episode(media_id,src_id,season,number,title,file_src_id) VALUES (1,1,1,1,'Pilote',10),(1,2,1,2,'Suite',11)`)
	for i, rel := range []string{"Ma.Serie.S01E01.1080p.WEB-GRP.mkv", "Season 01/Ma Serie (2020) - S01E02 - Suite [WEBDL-1080p]-GRP.mkv"} {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("x"), 0o644)
		db.Exec(`INSERT INTO media_file(media_id,src_id,relative_path,quality,release_group,scene_name,raw) VALUES(1,?,?,'WEBDL-1080p','GRP','x','{"quality":{"quality":{"id":3},"revision":{"version":1,"real":0}}}')`, 10+i, rel)
	}
	os.WriteFile(filepath.Join(dir, "Ma.Serie.S01E01.1080p.WEB-GRP.fr.srt"), []byte("s"), 0o644)

	moves, err := Plan(db, 1)
	if err != nil || len(moves) != 1 || moves[0].New != "Season 01/Ma Serie (2020) - S01E01 - Pilote [WEBDL-1080p]-GRP.mkv" || moves[0].Conflict != "" {
		t.Fatalf("%v %+v", err, moves)
	}
	if _, err := os.Stat(filepath.Join(dir, "Ma.Serie.S01E01.1080p.WEB-GRP.mkv")); err != nil {
		t.Fatal("l'aperçu ne doit rien modifier")
	}
	n, errs := Apply(db, 1)
	if n != 1 || len(errs) != 0 {
		t.Fatalf("%d %v", n, errs)
	}
	for _, f := range []string{"Season 01/Ma Serie (2020) - S01E01 - Pilote [WEBDL-1080p]-GRP.mkv", "Season 01/Ma Serie (2020) - S01E01 - Pilote [WEBDL-1080p]-GRP.fr.srt"} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(f))); err != nil {
			t.Errorf("manque %s", f)
		}
	}
	var rel string
	db.QueryRow(`SELECT relative_path FROM media_file WHERE src_id=10`).Scan(&rel)
	if rel != "Season 01/Ma Serie (2020) - S01E01 - Pilote [WEBDL-1080p]-GRP.mkv" {
		t.Fatal(rel)
	}
	if m, _ := Plan(db, 1); len(m) != 0 {
		t.Fatalf("idempotent: %+v", m)
	}
	// conflit : la destination existe déjà
	db.Exec(`UPDATE media_file SET relative_path='autre.mkv' WHERE src_id=11`)
	os.WriteFile(filepath.Join(dir, "autre.mkv"), []byte("y"), 0o644)
	m, _ := Plan(db, 1)
	if len(m) != 1 || m[0].Conflict == "" {
		t.Fatalf("conflit attendu: %+v", m)
	}
}

// Le numéro absolu d'un anime doit survivre au renommage.
func TestPlanAbsolute(t *testing.T) {
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	db := st.DB
	db.Exec(`INSERT INTO arr_config(app,name,json) VALUES('sonarr','config_naming',?)`, `{"animeEpisodeFormat":"{Series TitleYear} - S{season:00}E{episode:00} - {absolute:000} - {Episode CleanTitle:90}","seasonFolderFormat":"Season {season:00}"}`)
	db.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,year,path,raw,series_type) VALUES(1,'series',1,'Bleach','bleach',2004,?,'{}','anime')`, root)
	db.Exec(`INSERT INTO episode(media_id,src_id,season,number,absolute,title,file_src_id) VALUES(1,1,1,21,21,'Entrée',10)`)
	db.Exec(`INSERT INTO media_file(media_id,src_id,relative_path,raw) VALUES(1,10,'Season 02/x.mkv','{}')`)
	m, err := Plan(db, 1)
	if err != nil || len(m) != 1 || m[0].New != "Season 01/Bleach (2004) - S01E21 - 021 - Entrée.mkv" {
		t.Fatalf("%v %+v", err, m)
	}
}
