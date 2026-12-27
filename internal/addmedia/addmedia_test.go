package addmedia

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"mediahub/internal/match"
	"mediahub/internal/store"
	"mediahub/internal/tmdb"
)

type fake struct{}

func (fake) Details(_ context.Context, kind string, id int) (*tmdb.Details, error) {
	if kind == "movie" {
		return &tmdb.Details{ID: id, Kind: kind, Title: "Dune : Deuxième partie", TitleEN: "Dune: Part Two", Original: "Dune: Part Two", Year: 2024, Runtime: 166,
			Status: "released", ImdbID: "tt15239678", OrigLang: "en", Alternates: []string{"Dune: Part Two", "Dune 2"}, Poster: "https://img/x.jpg"}, nil
	}
	return &tmdb.Details{ID: id, Kind: kind, Title: "Silo", TitleEN: "Silo", Year: 2023, Runtime: 50, Status: "continuing", TvdbID: 403245, OrigLang: "en"}, nil
}
func (fake) Episodes(_ context.Context, _ int) ([]tmdb.Episode, error) {
	return []tmdb.Episode{{ID: 1, Season: 0, Number: 1, Title: "Spécial"}, {ID: 2, Season: 1, Number: 1, Title: "Freedom Day", AirDate: "2023-05-05"},
		{ID: 3, Season: 1, Number: 2, Title: "Holston's Pick", AirDate: "2999-01-01"}}, nil
}

func TestAdd(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	db := st.DB
	db.Exec(`INSERT INTO quality_profile(app,src_id,name,raw) VALUES('radarr',8,'VF - Films','{}'),('sonarr',13,'VF - Séries','{}')`)
	db.Exec(`INSERT INTO arr_config(app,name,json) VALUES('radarr','rootfolder','[{"path":"/data/Films"}]'),('sonarr','rootfolder','[{"path":"/data/Series"}]')`)
	now := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)

	id, err := Add(context.Background(), db, fake{}, "movie", 693134, Options{ProfileID: 8, RootFolder: "/data/Films", Monitored: true, Now: now})
	if err != nil {
		t.Fatal(err)
	}
	var path, raw string
	var src int
	db.QueryRow(`SELECT path, raw, src_id FROM media WHERE id=?`, id).Scan(&path, &raw, &src)
	if src != -693134 || path != "/data/Films/Dune Part Two (2024) {tmdb-693134}" {
		t.Fatalf("%d %s", src, path)
	}
	// le film est reconnu par le moteur de correspondance, y compris sous son titre anglais
	lib := &match.Library{}
	if err := lib.AddMovie([]byte(raw)); err != nil {
		t.Fatal(err)
	}
	if m, _ := lib.MatchMovie([]string{"Dune Part Two"}, 2024, "", 0); m == nil || m.ID != -693134 {
		t.Fatalf("correspondance attendue: %+v", m)
	}
	if _, err := Add(context.Background(), db, fake{}, "movie", 693134, Options{ProfileID: 8, RootFolder: "/data/Films", Now: now}); err != ErrExists {
		t.Fatalf("doublon: %v", err)
	}
	if _, err := Add(context.Background(), db, fake{}, "movie", 5, Options{ProfileID: 99, RootFolder: "/data/Films"}); err == nil {
		t.Fatal("profil inconnu")
	}
	if _, err := Add(context.Background(), db, fake{}, "movie", 5, Options{ProfileID: 8, RootFolder: "/etc"}); err == nil {
		t.Fatal("dossier racine hors configuration")
	}

	sid, err := Add(context.Background(), db, fake{}, "series", 125988, Options{ProfileID: 13, RootFolder: "/data/Series", Monitored: true, Monitor: "future", Now: now})
	if err != nil {
		t.Fatal(err)
	}
	rows, _ := db.Query(`SELECT season, number, monitored FROM episode WHERE media_id=? ORDER BY season, number`, sid)
	var got [][3]int
	for rows.Next() {
		var a, b, c int
		rows.Scan(&a, &b, &c)
		got = append(got, [3]int{a, b, c})
	}
	// spécial non surveillé ; épisode passé non surveillé (« future ») ; épisode à venir surveillé
	want := [][3]int{{0, 1, 0}, {1, 1, 0}, {1, 2, 1}}
	if len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("épisodes: %v", got)
	}
	var tvdb int
	db.QueryRow(`SELECT tvdb_id FROM media WHERE id=?`, sid).Scan(&tvdb)
	if tvdb != 403245 {
		t.Fatal("tvdb")
	}
}

func TestFolderName(t *testing.T) {
	if got := FolderName(`Mission: Impossible - "Fallout"?`, 2018, 353081); got != `Mission Impossible - Fallout (2018) {tmdb-353081}` {
		t.Fatal(got)
	}
}
