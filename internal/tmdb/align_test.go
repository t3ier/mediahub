package tmdb

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"mediahub/internal/store"
)

// Saisons passées découpées autrement : la suite est ajoutée quand les dates de la saison en cours concordent, avec le
// même numéro de saison (une saison) ou une numérotation continue chez TMDB (JJK) ; rien si les dates diffèrent.
func TestRefreshAlignsByAirDates(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	db := st.DB
	ep := func(m, s, n int, air string) {
		if _, err := db.Exec(`INSERT INTO episode(media_id,src_id,season,number,title,air_date,monitored,absolute) VALUES(?,?,?,?,'t',?,1,0)`, m, m*1000+s*100+n, s, n, air); err != nil {
			t.Fatal(err)
		}
	}
	for id, tmdb := range map[int]int{1: 111, 2: 222, 3: 333} {
		if _, err := db.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,tmdb_id,path,monitored,status,raw) VALUES(?,'series',?,'s','s',?,'/x',1,'continuing','{}')`, id, id, tmdb); err != nil {
			t.Fatal(err)
		}
	}
	dates := []string{"2026-01-02", "2026-01-09", "2026-01-16"}
	ep(1, 1, 1, "2025-01-01") // chez TMDB la saison 1 en a 2 : découpage différent
	for i, d := range dates {
		ep(1, 2, i+1, d)
		ep(2, 2, i+1, d)
		ep(3, 2, i+1, d)
	}
	ep(2, 3, 1, "") // saison annoncée, sans date
	season := func(id int, from int, days ...string) string {
		out := ""
		for i, d := range days {
			if i > 0 {
				out += ","
			}
			out += fmt.Sprintf(`{"id":%d,"episode_number":%d,"air_date":%q}`, id+i, from+i, d)
		}
		return `{"episodes":[` + out + `]}`
	}
	var later []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tv/111":
			fmt.Fprint(w, `{"seasons":[{"season_number":1,"episode_count":2},{"season_number":2,"episode_count":4}]}`)
		case "/tv/111/season/2":
			fmt.Fprint(w, season(1100, 1, dates[0], dates[1], dates[2], "2026-01-23"))
		case "/tv/222", "/tv/333":
			fmt.Fprint(w, `{"seasons":[{"season_number":1,"episode_count":14}]}`)
		case "/tv/222/season/1":
			fmt.Fprint(w, season(2200, 11, append([]string{dates[0], dates[1], dates[2], "2026-01-23"}, later...)...))
		case "/tv/333/season/1":
			fmt.Fprint(w, season(3300, 11, "2020-05-01", "2020-05-08", "2020-05-15"))
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	sum, err := RefreshEpisodes(context.Background(), db, &Client{Base: srv.URL, Key: "k", HTTP: srv.Client()})
	if err != nil || sum.Errors != 0 || sum.Added != 2 || len(sum.Divergent) != 1 {
		t.Fatalf("%+v %v", sum, err)
	}
	// la suite arrive après une longue pause dans la saison TMDB précédente : elle va dans la saison annoncée, et
	// l'actualisation suivante continue dans cette saison avec une seule date connue.
	later = []string{"2026-09-04"}
	for step, want := range []int{1, 2} {
		if _, err := RefreshEpisodes(context.Background(), db, &Client{Base: srv.URL, Key: "k", HTTP: srv.Client()}); err != nil {
			t.Fatal(err)
		}
		var n int
		db.QueryRow(`SELECT COUNT(*) FROM episode WHERE media_id=2 AND season=3 AND air_date<>''`).Scan(&n)
		if n != want {
			t.Fatalf("passe %d : %d épisodes datés en saison 3, voulu %d", step, n, want)
		}
		later = []string{"2026-09-04", "2026-09-11"}
	}

	for _, m := range []int{1, 2} {
		var n int
		db.QueryRow(`SELECT COUNT(*) FROM episode WHERE media_id=? AND season=2 AND number=4 AND air_date='2026-01-23'`, m).Scan(&n)
		if n != 1 {
			t.Fatalf("série %d : épisode suivant absent", m)
		}
	}
}

// TMDB numérote en continu (11, 12… puis 14 à la saison suivante) : la bibliothèque repart à 1 à chaque saison.
func TestRefreshAbsoluteNumbering(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	db := st.DB
	db.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,tmdb_id,path,monitored,status,raw) VALUES(1,'series',1,'s','s',111,'/x',1,'continuing','{}')`)
	for s, days := range map[int][]string{1: {"2025-01-01", "2025-01-08"}, 2: {"2026-01-02", "2026-01-09", "2026-01-16"}} {
		for i, d := range days {
			db.Exec(`INSERT INTO episode(media_id,src_id,season,number,title,air_date,monitored,absolute) VALUES(1,?,?,?,'t',?,1,?)`, s*100+i, s, i+1, d, (s-1)*2+i+1)
		}
	}
	third := `{"id":14,"episode_number":14,"air_date":"2026-07-03"}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/tv/111":
			fmt.Fprint(w, `{"seasons":[{"season_number":1,"episode_count":2},{"season_number":2,"episode_count":3},{"season_number":3,"episode_count":2}]}`)
		case "/tv/111/season/2":
			fmt.Fprint(w, `{"episodes":[{"id":11,"episode_number":11,"air_date":"2026-01-02"},{"id":12,"episode_number":12,"air_date":"2026-01-09"},{"id":13,"episode_number":13,"air_date":"2026-01-16"}]}`)
		case "/tv/111/season/3":
			fmt.Fprint(w, `{"episodes":[`+third+`]}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	for range 2 {
		if _, err := RefreshEpisodes(context.Background(), db, &Client{Base: srv.URL, Key: "k", HTTP: srv.Client()}); err != nil {
			t.Fatal(err)
		}
		third = `{"id":14,"episode_number":14,"air_date":"2026-07-03"},{"id":15,"episode_number":15,"air_date":"2026-07-10"}`
	}
	var got string
	db.QueryRow(`SELECT group_concat(number||':'||absolute) FROM (SELECT number, absolute FROM episode WHERE season=3 ORDER BY number)`).Scan(&got)
	if got != "1:6,2:7" {
		t.Fatalf("saison 3 : %q", got)
	}
}
