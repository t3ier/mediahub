package renumber

import (
	"context"
	"path/filepath"
	"testing"

	"mediahub/internal/store"
	"mediahub/internal/tmdb"
)

func TestBuildMatching(t *testing.T) {
	old := []Old{
		{ID: 1, Season: 1, Number: 1, Title: "A", AirDate: "2020-01-01", FileSrc: 10},
		{ID: 2, Season: 1, Number: 2, Title: "B", AirDate: "2020-01-08", FileSrc: 11},
		{ID: 3, Season: 1, Number: 3, Title: "C", AirDate: "2020-01-15", FileSrc: 12}, // décalé d'un jour côté TMDB
		{ID: 4, Season: 1, Number: 4, Title: "D", AirDate: "2020-01-22", FileSrc: 13},
		{ID: 5, Season: 1, Number: 5, Title: "E", AirDate: "2020-01-22", FileSrc: 14}, // deux épisodes le même jour
		{ID: 6, Season: 1, Number: 6, Title: "F", AirDate: "1999-01-01", FileSrc: 15}, // sans équivalent
	}
	nu := []tmdb.Episode{
		{ID: 101, Season: 1, Number: 1, Title: "A", AirDate: "2020-01-01"},
		{ID: 102, Season: 1, Number: 2, Title: "B", AirDate: "2020-01-08"},
		{ID: 103, Season: 2, Number: 1, Title: "C", AirDate: "2020-01-16"},
		{ID: 104, Season: 2, Number: 2, Title: "D", AirDate: "2020-01-22"},
		{ID: 105, Season: 2, Number: 3, Title: "E", AirDate: "2020-01-22"},
		{ID: 106, Season: 2, Number: 4, Title: "Z", AirDate: "2030-01-01"},
	}
	p := Build(old, nu)
	want := map[int64][3]any{1: {1, 1, "date"}, 2: {1, 2, "date"}, 3: {2, 1, "date±1"}, 4: {2, 2, "titre"}, 5: {2, 3, "titre"}}
	for _, m := range p.Matches {
		w, ok := want[m.Old.ID]
		if !ok {
			if m.New != nil {
				t.Errorf("%d ne devrait pas être rattaché", m.Old.ID)
			}
			continue
		}
		if m.New == nil || m.New.Season != w[0] || m.New.Number != w[1] || m.Method != w[2] {
			t.Errorf("%d : %+v", m.Old.ID, m)
		}
	}
	if len(p.Blocking) != 1 || p.NewOnly != 1 {
		t.Fatalf("blocage=%v nouveaux=%d", p.Blocking, p.NewOnly)
	}
}

func TestApply(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	db := st.DB
	db.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,path,raw,series_type,monitored) VALUES(1,'series',1,'S','s','/x','{}','anime',1)`)
	db.Exec(`INSERT INTO episode(media_id,src_id,season,number,title,air_date,monitored,file_src_id) VALUES(1,1,1,1,'A','2020-01-01',0,10),(1,2,1,2,'B','2020-01-08',1,0)`)
	nu := []tmdb.Episode{{ID: 7, Season: 1, Number: 1, Title: "A", AirDate: "2020-01-01"}, {ID: 8, Season: 1, Number: 2, Title: "B", AirDate: "2020-01-08"}, {ID: 9, Season: 1, Number: 3, Title: "C", AirDate: "2030-01-01"}}
	if _, err := Apply(db, 1, nu); err != nil {
		t.Fatal(err)
	}
	var n, file, abs, mon int
	db.QueryRow(`SELECT COUNT(*) FROM episode WHERE media_id=1`).Scan(&n)
	db.QueryRow(`SELECT file_src_id, absolute, monitored FROM episode WHERE number=1`).Scan(&file, &abs, &mon)
	if n != 3 || file != 10 || abs != 1 || mon != 0 {
		t.Fatalf("n=%d file=%d abs=%d mon=%d", n, file, abs, mon)
	}
	// un fichier sans équivalent : refus, rien de modifié
	db.Exec(`UPDATE episode SET file_src_id=99 WHERE number=3`)
	if _, err := Apply(db, 1, nu[:2]); err == nil {
		t.Fatal("migration avec fichier orphelin acceptée")
	}
	db.QueryRow(`SELECT COUNT(*) FROM episode WHERE media_id=1`).Scan(&n)
	if n != 3 {
		t.Fatal("état modifié malgré le refus")
	}
}

// Saison 17 devenue saison 2 : le spécial diffusé le même jour ne prend pas la place, le numéro absolu rattache un
// épisode sans date commune, et l'ancien numéro reste lu. Avec un téléchargement en cours, la série attend.
func TestMigrateAll(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	db := st.DB
	db.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,path,raw,series_type,monitored,tmdb_id) VALUES(1,'series',1,'S','s','/x','{}','anime',1,5)`)
	db.Exec(`INSERT INTO episode(media_id,src_id,season,number,title,air_date,monitored,file_src_id,absolute) VALUES
		(1,1,1,1,'A','2004-01-01',1,10,1),(1,2,17,1,'B','2022-01-08',1,0,2),(1,3,17,2,'C','2022-01-15',1,0,3)`)
	db.Exec(`INSERT INTO setting(key,value) VALUES('missing.done','{"1:17":"x","2:1":"y"}')`)
	db.Exec(`INSERT INTO download(kind,media_src_id,title,state,indexer,info_hash,category,grabbed_at) VALUES('series',1,'r','downloading','i','h','c','2026-01-01')`)
	nu := []tmdb.Episode{{ID: 1, Season: 1, Number: 1, Title: "A", AirDate: "2004-01-01"}, {ID: 9, Season: 0, Number: 1, Title: "Spécial", AirDate: "2022-01-08"},
		{ID: 2, Season: 2, Number: 1, Title: "B", AirDate: "2022-01-08"}, {ID: 3, Season: 2, Number: 2, Title: "autre", AirDate: ""}}
	fetch := func(context.Context, int) ([]tmdb.Episode, error) { return nu, nil }
	rep, err := MigrateAll(context.Background(), db, fetch)
	if err != nil || len(rep.Waiting) != 1 {
		t.Fatalf("attente : %+v %v", rep, err)
	}
	db.Exec(`UPDATE download SET state='imported'`)
	if rep, err = MigrateAll(context.Background(), db, fetch); err != nil || len(rep.Done) != 1 {
		t.Fatalf("migration : %+v %v", rep, err)
	}
	var special, moved int
	db.QueryRow(`SELECT monitored FROM episode WHERE season=0`).Scan(&special)
	db.QueryRow(`SELECT COUNT(*) FROM episode WHERE season=2 AND monitored=1`).Scan(&moved)
	if special != 0 || moved != 2 {
		t.Fatalf("spécial suivi=%d, saison 2 suivie=%d", special, moved)
	}
	if s, n, ok := Translate(db, 1, 17, []int{2}); !ok || s != 2 || n[0] != 2 {
		t.Fatalf("ancien numéro : %d %v %v", s, n, ok)
	}
	if _, _, ok := Translate(db, 1, 1, []int{1}); ok {
		t.Fatal("une saison existante ne se traduit pas")
	}
	if Ambiguous(db, 1, 17, []int{1}) {
		t.Fatal("une saison disparue se traduit, elle n'est pas ambiguë")
	}
	p := &Plan{Matches: []Match{{Old: Old{Season: 2, Number: 1}, New: &tmdb.Episode{Season: 1, Number: 21}}}}
	if err := SaveAmbiguous(db, 2, p, []tmdb.Episode{{Season: 2, Number: 1}}); err != nil || !Ambiguous(db, 2, 2, []int{1}) || !Ambiguous(db, 2, 2, nil) || Ambiguous(db, 2, 2, []int{5}) {
		t.Fatal("numéro réutilisé non signalé", err)
	}
	var done string
	db.QueryRow(`SELECT value FROM setting WHERE key='missing.done'`).Scan(&done)
	if done != `{"2:1":"y"}` {
		t.Fatalf("recherches oubliées : %s", done)
	}
}
