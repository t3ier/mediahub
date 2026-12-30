package tmdb

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"mediahub/internal/store"
)

func TestRefreshEpisodes(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	db := st.DB
	ins := func(id, tmdb int, title, status string) {
		db.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,tmdb_id,path,monitored,status,raw) VALUES(?,'series',?,?,?,?,'/x',1,?,'{}')`, id, id, title, title, tmdb, status)
	}
	ep := func(m, src, s, n int) {
		db.Exec(`INSERT INTO episode(media_id,src_id,season,number,title,monitored) VALUES(?,?,?,?,?,1)`, m, src, s, n, "t")
	}
	ins(1, 111, "Alignee", "continuing")    // S1 : 2 épisodes, S2 : 1 connu ; TMDB S2 en a 3
	ins(2, 222, "Divergente", "continuing") // S1 : 2 connus mais TMDB en annonce 5 : numérotation différente
	ins(3, 333, "Finie", "ended")
	ins(4, 444, "Numerotee", "ended") // numérotation TMDB : une saison passée incomplète se complète
	db.Exec(`INSERT INTO setting(key,value) VALUES('numbering.tmdb.4','x')`)
	ep(4, 1, 1, 1)
	ep(4, 2, 2, 1)
	ep(4, -908, 0, 1) // spécial que TMDB range maintenant en saison 1
	ep(4, -905, 2, 9) // même identifiant sous un autre numéro : ne bloque rien
	ep(1, 1, 1, 1)
	ep(1, 2, 1, 2)
	ep(1, 3, 2, 1)
	ep(2, 1, 1, 1)
	ep(2, 2, 1, 2)
	ep(2, 3, 2, 1)
	ep(3, 1, 1, 1)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("api_key") != "k" {
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/tv/111":
			fmt.Fprint(w, `{"seasons":[{"season_number":0,"episode_count":2},{"season_number":1,"episode_count":2},{"season_number":2,"episode_count":3}]}`)
		case "/tv/111/season/2":
			fmt.Fprint(w, `{"episodes":[{"id":901,"episode_number":1,"name":"Un"},{"id":902,"episode_number":2,"name":"Deux","air_date":"2026-12-20","runtime":24},{"id":903,"episode_number":3,"name":"Trois","air_date":"2026-12-27"}]}`)
		case "/tv/333":
			fmt.Fprint(w, `{"seasons":[{"season_number":1,"episode_count":1}]}`)
		case "/tv/333/season/1", "/tv/444/season/2":
			fmt.Fprint(w, `{"episodes":[{"id":905,"episode_number":1,"name":"Un"}]}`)
		case "/tv/444":
			fmt.Fprint(w, `{"seasons":[{"season_number":1,"episode_count":3},{"season_number":2,"episode_count":1}]}`)
		case "/tv/444/season/1":
			fmt.Fprint(w, `{"episodes":[{"id":906,"episode_number":1,"name":"Un"},{"id":907,"episode_number":2,"name":"Oublié","air_date":"2020-01-08"},{"id":908,"episode_number":3,"name":"Ancien spécial"}]}`)
		case "/tv/222":
			fmt.Fprint(w, `{"seasons":[{"season_number":1,"episode_count":5},{"season_number":2,"episode_count":3}]}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	c := &Client{Base: srv.URL, Key: "k", HTTP: srv.Client()}
	sum, err := RefreshEpisodes(context.Background(), db, c)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Series != 4 || sum.Added != 4 || len(sum.Divergent) != 1 || !strings.HasPrefix(sum.Divergent[0], "Divergente (saison 1 : 5 épisodes chez TMDB, 2") || sum.Errors != 0 {
		t.Fatalf("%+v", sum)
	}
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM episode WHERE media_id=1 AND season=2`).Scan(&n)
	if n != 3 {
		t.Fatalf("série alignée : %d épisodes en saison 2", n)
	}
	if db.QueryRow(`SELECT COUNT(*) FROM episode WHERE media_id=4 AND season=1 AND number=2 AND monitored=1`).Scan(&n); n != 1 {
		t.Fatal("épisode diffusé d'une saison passée non ajouté")
	}
	if db.QueryRow(`SELECT COUNT(*) FROM episode WHERE media_id=4 AND src_id=-908 AND season=1 AND number=3`).Scan(&n); n != 1 {
		t.Fatal("épisode spécial déplacé par TMDB : il doit suivre")
	}
	var title, air string
	var rt int
	db.QueryRow(`SELECT title, air_date, runtime FROM episode WHERE media_id=1 AND number=2 AND season=2`).Scan(&title, &air, &rt)
	if title != "Deux" || air != "2026-12-20" || rt != 24 {
		t.Fatalf("épisode ajouté : %q %q %d", title, air, rt)
	}
	db.QueryRow(`SELECT COUNT(*) FROM episode WHERE media_id=2`).Scan(&n)
	if n != 3 {
		t.Fatal("série divergente : rien ne doit être ajouté")
	}
	// rejouer : aucun doublon
	sum, _ = RefreshEpisodes(context.Background(), db, c)
	if sum.Added != 0 {
		t.Fatalf("rejeu : %+v", sum)
	}
	// la clé n'apparaît jamais dans les erreurs
	bad := &Client{Base: srv.URL, Key: "mauvaise", HTTP: srv.Client()}
	if err := bad.get(context.Background(), "/tv/111", &tvDetails{}); err == nil || strings.Contains(err.Error(), "mauvaise") {
		t.Fatalf("erreur attendue sans la clé : %v", err)
	}
}
