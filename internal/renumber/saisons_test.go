package renumber

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"mediahub/internal/store"
	"mediahub/internal/tmdb"
)

type faux struct {
	base, rangs []tmdb.Episode
	group       string
}

func (f faux) Episodes(context.Context, int) ([]tmdb.Episode, error) { return f.base, nil }
func (f faux) Saisons(context.Context, int, string) ([]tmdb.Episode, string, error) {
	if f.group == "" {
		return f.base, "", nil
	}
	return f.rangs, f.group, nil
}

// soloEnv : une série de 5 épisodes en saison 1, avec leurs fichiers, et un spécial sans fichier.
func soloEnv(t *testing.T) (*store.Store, faux) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	st.DB.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,path,raw,series_type,monitored,tmdb_id) VALUES(1,'series',1,'Solo','solo','/data/Animes/Solo','{}','anime',1,77),(2,'series',2,'Autre','autre','/data/Series/Autre','{}','standard',1,78)`)
	f := faux{group: "g"}
	for i := 1; i <= 5; i++ {
		e := tmdb.Episode{ID: i, Season: 1, Number: i, Title: fmt.Sprint("E", i), AirDate: fmt.Sprintf("2024-01-%02d", i)}
		f.base = append(f.base, e)
		if i > 3 {
			e.Season, e.Number = 2, i-3
		}
		f.rangs = append(f.rangs, e)
		for m := 1; m <= 2; m++ {
			st.DB.Exec(`INSERT INTO episode(media_id,src_id,season,number,title,air_date,monitored,file_src_id,absolute) VALUES(?,?,1,?,?,?,1,?,?)`, m, -i, i, fmt.Sprint("E", i), e.AirDate, 500+i, i)
		}
	}
	sp := tmdb.Episode{ID: 9, Season: 0, Number: 1, Title: "Final", AirDate: "2024-01-06"}
	f.base = append(f.base, sp)
	sp.Season, sp.Number = 2, 3 // le découpage en fait le dernier épisode de la saison 2
	f.rangs = append(f.rangs, sp)
	for m := 1; m <= 2; m++ {
		st.DB.Exec(`INSERT INTO episode(media_id,src_id,season,number,title,air_date,monitored) VALUES(?,-9,0,1,'Final','2024-01-06',0)`, m)
	}
	return st, f
}

func etat(st *store.Store, id int) string {
	rows, _ := st.DB.Query(`SELECT season||':'||number||'='||file_src_id||'/'||monitored||'/'||absolute FROM episode WHERE media_id=? ORDER BY season, number`, id)
	defer rows.Close()
	var out []string
	for rows.Next() {
		var s string
		rows.Scan(&s)
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

func TestNumerotationParDossier(t *testing.T) {
	ctx := context.Background()
	st, f := soloEnv(t)
	avant := etat(st, 1)
	if r, err := AlignAll(ctx, st.DB, f); err != nil || len(r.Done) != 0 || etat(st, 1) != avant {
		t.Fatalf("sans réglage, rien ne change : %+v %v", r, err)
	}
	if err := SetMode(st.DB, "/data/Animes", TVDB); err != nil {
		t.Fatal(err)
	}
	// un téléchargement en cours : la série attend
	if _, err := st.DB.Exec(`INSERT INTO download(kind,media_src_id,title,state,indexer,info_hash,category,grabbed_at) VALUES('series',1,'r','downloading','i','h','c','2026-01-01')`); err != nil {
		t.Fatal(err)
	}
	if r, _ := AlignAll(ctx, st.DB, f); len(r.Waiting) != 1 || etat(st, 1) != avant {
		t.Fatalf("attente : %+v", r)
	}
	st.DB.Exec(`DELETE FROM download`)
	r, err := AlignAll(ctx, st.DB, f)
	if err != nil || len(r.Done) != 1 {
		t.Fatalf("%+v %v", r, err)
	}
	want := "1:1=501/1/1 1:2=502/1/2 1:3=503/1/3 2:1=504/1/4 2:2=505/1/5 2:3=0/1/6"
	if got := etat(st, 1); got != want {
		t.Errorf("saisons : %s", got)
	}
	if etat(st, 2) != avant {
		t.Error("une série d'un autre dossier a changé")
	}
	if ids := ToRename(st.DB); len(ids) != 1 || ids[0] != 1 {
		t.Errorf("à renommer : %v", ids)
	}
	Renamed(st.DB, 1)
	// une release numérotée comme TMDB reste reconnue ; S01E02 et S02E01 sont lus tels quels
	if s, e, ok := Translate(st.DB, 1, 1, []int{4, 5}); !ok || s != 2 || e[0] != 1 || e[1] != 2 {
		t.Errorf("S01E04E05 : %d %v %v", s, e, ok)
	}
	for _, c := range [][2]int{{1, 2}, {2, 1}} {
		if _, _, ok := Translate(st.DB, 1, c[0], []int{c[1]}); ok {
			t.Errorf("%v traduit à tort", c)
		}
	}
	// second passage : rien à faire
	if r, _ := AlignAll(ctx, st.DB, f); len(r.Done)+len(r.Blocked) != 0 || len(ToRename(st.DB)) != 0 {
		t.Errorf("second passage : %+v", r)
	}
	// nouvel épisode : ajouté à sa place, rien à renommer
	n := tmdb.Episode{ID: 10, Season: 1, Number: 6, Title: "E6", AirDate: "2024-01-09"}
	f.base = append(f.base, n)
	n.Season, n.Number = 2, 4
	f.rangs = append(f.rangs, n)
	if AlignAll(ctx, st.DB, f); !strings.HasSuffix(etat(st, 1), " 2:4=0/1/7") || len(ToRename(st.DB)) != 0 {
		t.Errorf("nouvel épisode : %s", etat(st, 1))
	}
	// découpage retiré par TMDB : la numérotation reste
	g := f
	g.group = ""
	if r, _ := AlignAll(ctx, st.DB, g); len(r.Blocked) != 1 || !strings.Contains(etat(st, 1), "2:1=504") {
		t.Errorf("découpage disparu : %+v", r)
	}
	// le dossier change de chemin, puis revient à TMDB
	if MoveMode(st.DB, "/data/Animes", "/data/A"); Mode(st.DB, "/data/A") != TVDB || Mode(st.DB, "/data/Animes") != TMDB {
		t.Error("format perdu avec le chemin")
	}
	MoveMode(st.DB, "/data/A", "/data/Animes")
	SetMode(st.DB, "/data/Animes", TMDB)
	if AlignAll(ctx, st.DB, f); !strings.Contains(etat(st, 1), "1:4=504/1/4 1:5=505/1/5 1:6=0/1/7") {
		t.Errorf("retour à TMDB : %s", etat(st, 1))
	}
	if s, e, ok := Translate(st.DB, 1, 2, []int{1}); !ok || s != 1 || e[0] != 4 {
		t.Errorf("S02E01 après retour : %d %v %v", s, e, ok)
	}
}

// Un découpage suivi que TMDB bouleverse n'est repris qu'après confirmation.
func TestDecoupageBouleverse(t *testing.T) {
	ctx := context.Background()
	st, _ := soloEnv(t)
	st.DB.Exec(`DELETE FROM episode`)
	f := faux{group: "g"}
	for i := 1; i <= maxAuto+10; i++ {
		f.base = append(f.base, tmdb.Episode{ID: i, Season: 1, Number: i, AirDate: "2020-01-01"})
		st.DB.Exec(`INSERT INTO episode(media_id,src_id,season,number,title,air_date,monitored,file_src_id) VALUES(1,?,1,?,'','2020-01-01',1,?)`, -i, i, 500+i)
	}
	f.rangs = append([]tmdb.Episode(nil), f.base...)
	SetMode(st.DB, "/data/Animes", TVDB)
	AlignAll(ctx, st.DB, f)
	for i := range f.rangs {
		f.rangs[i].Season = 2
	}
	if r, _ := AlignAll(ctx, st.DB, f); len(r.Blocked) != 1 || !strings.HasPrefix(etat(st, 1), "1:1=501") {
		t.Fatalf("sans confirmation : %+v", r)
	}
	SetMode(st.DB, "/data/Animes", TVDB)
	if r, _ := AlignAll(ctx, st.DB, f); len(r.Done) != 1 || !strings.HasPrefix(etat(st, 1), "2:1=501") {
		t.Fatalf("confirmé : %+v", r)
	}
	if err := SetMode(st.DB, "/x", "autre"); err == nil || errors.Is(err, ErrBusy) {
		t.Error("format inconnu accepté")
	}
}

// Le choix fait pour une série passe avant celui de son dossier, dans les deux sens, sans laisser de numéro « douteux ».
func TestChoixParSerie(t *testing.T) {
	ctx := context.Background()
	st, f := soloEnv(t)
	avant := etat(st, 1)
	SetMode(st.DB, "/data/Animes", TVDB)
	AlignAll(ctx, st.DB, f)
	if etat(st, 1) == avant {
		t.Fatal("dossier non suivi")
	}
	if err := SetChoice(st.DB, 1, TMDB); err != nil {
		t.Fatal(err)
	}
	if AlignAll(ctx, st.DB, f); !strings.HasPrefix(etat(st, 1), "0:1=0/") || !strings.Contains(etat(st, 1), "1:4=504/1/4 1:5=505/1/5") || Ambiguous(st.DB, 1, 1, []int{1, 2, 3, 4, 5}) {
		t.Errorf("choix TMDB : %s", etat(st, 1))
	}
	if r, _ := AlignAll(ctx, st.DB, f); len(r.Done) != 0 {
		t.Error("second passage : rien à faire")
	}
	SetChoice(st.DB, 2, TVDB) // dossier resté à TMDB
	if AlignAll(ctx, st.DB, f); !strings.Contains(etat(st, 2), "2:1=504") {
		t.Errorf("choix TheTVDB : %s", etat(st, 2))
	}
	if SetChoice(st.DB, 1, "autre") == nil {
		t.Error("format inconnu accepté")
	}
	if Forget(st.DB, 1); Choice(st.DB, 1) != "" || Choice(st.DB, 2) != TVDB {
		t.Error("oubli d'une série supprimée")
	}
}
