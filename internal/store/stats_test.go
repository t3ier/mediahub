package store

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// Des statistiques restées à « un seul fichier » faisaient parcourir toute la table des fichiers pour chaque épisode
// lu. Elles sont refaites à l'ouverture et par Analyze : la jointure repasse par l'index.
func TestStatistiquesRefaites(t *testing.T) {
	p := filepath.Join(t.TempDir(), "t.db")
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	fill := func(from, to int) {
		t.Helper()
		tx, _ := s.DB.Begin()
		for i := from; i < to; i++ {
			if _, err := tx.Exec(`INSERT INTO media_file(media_id, src_id, relative_path, raw) VALUES(1,?,?,'{}')`, i, fmt.Sprint(i)); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(`INSERT INTO episode(media_id, src_id, season, number, file_src_id) VALUES(1,?,1,?,?)`, i, i, i); err != nil {
				t.Fatal(err)
			}
		}
		if err := tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	plan := func() string {
		t.Helper()
		rows, err := s.DB.Query(`EXPLAIN QUERY PLAN SELECT e.number, f.raw FROM episode e JOIN media m ON m.id=e.media_id
			LEFT JOIN media_file f ON f.media_id=m.id AND f.src_id=e.file_src_id AND e.file_src_id<>0
			WHERE m.kind='series' AND m.src_id=7 AND e.season=1`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var out []string
		for rows.Next() {
			var a, b, c int
			var d string
			_ = rows.Scan(&a, &b, &c, &d)
			out = append(out, d)
		}
		return strings.Join(out, " ; ")
	}
	if _, err := s.DB.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,path,raw) VALUES(1,'series',7,'x','x','/x','{}')`); err != nil {
		t.Fatal(err)
	}
	fill(1, 2)
	if _, err := s.DB.Exec(`ANALYZE`); err != nil { // statistiques prises avec un seul fichier
		t.Fatal(err)
	}
	fill(2, 800)
	if got := plan(); !strings.Contains(got, "SCAN f") {
		t.Skipf("le planificateur n'a pas besoin de statistiques ici : %s", got)
	}
	s.Analyze()
	if got := plan(); !strings.Contains(got, "SEARCH f USING INDEX") {
		t.Errorf("après Analyze : %s", got)
	}
	// même chose à l'ouverture : la mise à jour profite tout de suite aux bases dont les statistiques sont anciennes
	if _, err := s.DB.Exec(`DELETE FROM sqlite_stat1 WHERE tbl='media_file'; INSERT INTO sqlite_stat1 VALUES('media_file','sqlite_autoindex_media_file_1','1 1 1')`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if s, err = Open(p); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if got := plan(); !strings.Contains(got, "SEARCH f USING INDEX") {
		t.Errorf("après réouverture : %s", got)
	}
}
