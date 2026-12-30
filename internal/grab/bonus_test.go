package grab

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mediahub/internal/observe"
	"mediahub/internal/qbit"
	"mediahub/internal/torrent"
)

// bonus règle le score bonus d'un indexeur.
func (e *env) bonus(name string, points int) {
	if _, err := e.st.DB.Exec(`INSERT INTO arr_config(app,name,json) VALUES('sonarr','indexer',?)`,
		fmt.Sprintf(`[{"name":%q,"fields":[{"name":"mhBonus","value":%d}]}]`, name, points)); err != nil {
		e.t.Fatal(err)
	}
}

// Le bonus d'indexeur compte comme un format personnalisé ; le score enregistré reste sans lui.
func TestBonusIndexeur(t *testing.T) {
	e := newEnv(t, 1)
	e.bonus("favori", 500)
	points := observe.Bonuses(e.st.DB)
	bonus := func(c observe.Candidate) observe.Candidate { c.Result.Bonus = points[c.Item.Indexer]; return c }
	n, errs := e.svc.Process(context.Background(), []observe.Candidate{
		bonus(e.cand("/a.torrent", "public", 1000, 5, 50, "")), bonus(e.cand("/b.torrent", "favori", 700, 5, 3, ""))}, e.now)
	if n != 1 || len(errs) != 0 || e.count(`SELECT COUNT(*) FROM download WHERE indexer='favori' AND score=700`) != 1 {
		t.Fatalf("la release favorisée doit être prise, son score enregistré sans le bonus (n=%d %v)", n, errs)
	}
	// la release écartée ne revient pas pendant le téléchargement ; une release nettement meilleure passe
	if e.svc.overlap(bonus(e.cand("/a.torrent", "public", 1000, 5, 50, ""))) == "" {
		t.Error("l'avance de l'indexeur favorisé doit tenir")
	}
	if why := e.svc.overlap(bonus(e.cand("/c.torrent", "public", 1300, 5, 50, ""))); why != "" {
		t.Errorf("release nettement meilleure refusée : %s", why)
	}
	// la même release du même indexeur a le même score : elle ne relance rien
	if e.svc.overlap(bonus(e.cand("/b.torrent", "favori", 700, 5, 3, ""))) == "" {
		t.Error("à score égal, rien ne doit être relancé")
	}
}

// Un pack favorisé garde aussi son avance face aux épisodes isolés.
func TestBonusPack(t *testing.T) {
	e := newEnv(t, 1)
	e.svc.MinGain = func(observe.Candidate) int { return 300 }
	a, b := e.cand("/a.torrent", "public", 1000, 5, 5, ""), e.cand("/b.torrent", "favori", 600, 5, 5, "")
	if !e.svc.improves(a, b) {
		t.Fatal("sans bonus, +400 suffit")
	}
	b.Result.Bonus = 300
	if e.svc.improves(a, b) {
		t.Error("l'avance du bonus doit compter dans l'écart minimal")
	}
	a.Result.Score, a.Result.Bonus, b.Result.Bonus = 700, 300, 0
	if !e.svc.improves(a, b) {
		t.Error("700 + 300 contre 600 : l'écart de 400 suffit")
	}
}

// Le fichier en place vaut 2550 ; la même note chez un indexeur à 300 points l'emporte, à la recherche comme à l'import,
// puis plus rien ne le remplace : ni la même release, ni une release à 2850 tout compris.
func TestBonusImport(t *testing.T) {
	e := newEnv(t, 1)
	e.bonus("favori", 300)
	dir := filepath.Join(e.root, "Films", "Film (2024) {tmdb-1}")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "Film.mkv"), []byte("ancien"), 0o644)
	if _, err := e.st.DB.Exec(`INSERT INTO media_file(media_id,src_id,relative_path,size,quality,custom_format_score,raw) VALUES(1,1,'Film.mkv',10,'WEBDL-1080p',2550,'{"quality":{"quality":{"id":5}}}')`); err != nil {
		t.Fatal(err)
	}
	if e.svc.replacesFile(1, "Film.mkv", "movie", 10, 5, 2550, "public") || !e.svc.replacesFile(1, "Film.mkv", "movie", 10, 5, 2550, "favori") {
		t.Fatal("à l'import, seul le bonus fait la différence")
	}
	c := e.cand("/a.torrent", "favori", 2550, 5, 5, "")
	c.Result.Bonus = 300
	if n, errs := e.svc.Process(context.Background(), []observe.Candidate{c}, e.now); n != 1 || len(errs) != 0 {
		t.Fatal(n, errs)
	}
	hash, _ := torrent.InfoHash([]byte(torrentA))
	dl := filepath.Join(e.root, "downloads", "x")
	os.MkdirAll(dl, 0o755)
	os.WriteFile(filepath.Join(dl, "Film.mkv"), []byte(strings.Repeat("v", 5000)), 0o644) // même nom que l'ancien fichier
	e.q.list["mh-films"] = []qbit.Torrent{{Hash: hash, Category: "mh-films", ContentPath: dl, State: "stalledUP", Progress: 1}}
	for i := 0; i < 2; i++ {
		e.now = e.now.Add(time.Minute)
		if err := e.svc.Track(context.Background(), e.now); err != nil {
			t.Fatal(err)
		}
	}
	if e.count(`SELECT COUNT(*) FROM media_file WHERE media_id=1 AND src_id<0 AND custom_format_score=2550`) != 1 {
		t.Fatal("la release favorisée doit avoir remplacé le fichier")
	}
	var id int64
	var rel string
	_ = e.st.DB.QueryRow(`SELECT id, relative_path FROM media_file WHERE media_id=1`).Scan(&id, &rel)
	if observe.FileBonuses(e.st.DB, 1)[id] != 300 {
		t.Error("le score affiché doit compter le bonus")
	}
	if e.svc.replacesFile(1, rel, "movie", 10, 5, 2550, "favori") || e.svc.replacesFile(1, rel, "movie", 10, 5, 2850, "public") {
		t.Error("à score égal, bonus compris, le fichier doit rester")
	}
	if e.svc.eligible(c) == "" {
		t.Error("la même release ne doit pas être reprise")
	}
}

// Un torrent resté sans source 24 h ne bloque plus une autre release, mais n'est pas redemandé lui-même.
func TestSansSource(t *testing.T) {
	e := newEnv(t, 1)
	ctx := context.Background()
	un := e.cand("/a.torrent", "public", 1000, 5, 1, "")
	autre := e.cand("/b.torrent", "prive", 700, 5, 9, "")
	if n, errs := e.svc.Process(ctx, []observe.Candidate{un}, e.now); n != 1 || len(errs) != 0 {
		t.Fatal(n, errs)
	}
	var hash string
	_ = e.st.DB.QueryRow(`SELECT info_hash FROM download`).Scan(&hash)
	etat := func(state string, progress float64, h int) {
		e.q.list["mh-films"] = []qbit.Torrent{{Hash: hash, State: state, Progress: progress}}
		if err := e.svc.Track(ctx, e.now.Add(time.Duration(h)*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		state string
		h     int
	}{{"stalledDL", 23}, {"queuedDL", 48}} {
		if etat(c.state, 0, c.h); e.svc.overlap(autre) == "" {
			t.Fatalf("%+v : doit encore bloquer", c)
		}
	}
	etat("stalledDL", 0, 25)
	if why := e.svc.overlap(autre); why != "" {
		t.Error("sans source depuis 24 h :", why)
	}
	if e.svc.overlap(un) == "" {
		t.Error("la release bloquée ne doit pas être redemandée")
	}
	if etat("downloading", 0.1, 26); e.svc.overlap(autre) == "" || e.count(`SELECT COUNT(*) FROM download WHERE detail<>''`) != 0 {
		t.Error("le téléchargement a repris : il compte de nouveau")
	}
	etat("stalledDL", 0, 27)
}

// Pack de saison : à formats égaux, le bonus de son indexeur suffit à remplacer les fichiers en place, une seule fois.
func TestBonusPackImport(t *testing.T) {
	e, dir := seriesEnv(t)
	e.bonus("favori", 300)
	os.MkdirAll(filepath.Join(dir, "Season 01"), 0o755)
	for n := 1; n <= 3; n++ {
		rel := fmt.Sprintf("Season 01/ancien S01E%02d.mkv", n)
		os.WriteFile(filepath.Join(dir, rel), []byte("ancien"), 0o644)
		if _, err := e.st.DB.Exec(`INSERT INTO media_file(media_id,src_id,relative_path,size,quality,custom_format_score,raw) VALUES(2,?,?,10,'WEBDL-1080p',2550,'{"quality":{"quality":{"id":5}}}')`, 9000+n, rel); err != nil {
			t.Fatal(err)
		}
		if _, err := e.st.DB.Exec(`UPDATE episode SET file_src_id=?, air_date='2020-01-01' WHERE media_id=2 AND number=?`, 9000+n, n); err != nil {
			t.Fatal(err)
		}
	}
	const title = "Ma.Serie.S01.1080p.WEB-DL-PACK"
	pack := func(indexer string) observe.Candidate {
		c := e.seriesCand("/a.torrent", title, 1, nil)
		c.Item.Indexer, c.Result.Score, c.Result.Bonus = indexer, 2550, observe.Bonuses(e.st.DB)[indexer]
		return c
	}
	if e.svc.eligible(pack("public")) == "" {
		t.Fatal("sans bonus, le pack n'apporte rien")
	}
	want := map[int][]int{1: {1, 2, 3}}
	if n, errs := e.svc.ProcessSeries(context.Background(), []observe.Candidate{pack("favori")}, want, e.now); n != 1 || len(errs) != 0 {
		t.Fatal(n, errs)
	}
	dl := filepath.Join(e.root, "downloads", title)
	os.MkdirAll(dl, 0o755)
	for n := 1; n <= 3; n++ {
		os.WriteFile(filepath.Join(dl, fmt.Sprintf("Ma.Serie.S01E%02d.1080p.WEB-DL-PACK.mkv", n)), []byte(strings.Repeat("v", 5000)), 0o644)
	}
	hash, _ := torrent.InfoHash([]byte(torrentA))
	e.q.list["mh-series"] = []qbit.Torrent{{Hash: hash, Category: "mh-series", ContentPath: dl, State: "stalledUP", Progress: 1}}
	for i := 0; i < 2; i++ {
		e.now = e.now.Add(time.Minute)
		if err := e.svc.Track(context.Background(), e.now); err != nil {
			t.Fatal(err)
		}
	}
	if n := e.count(`SELECT COUNT(*) FROM media_file WHERE media_id=2 AND src_id<0`); n != 3 {
		t.Fatalf("%d fichiers remplacés sur 3", n)
	}
	autre := pack("favori")
	autre.Item.Title += "2"
	if n, _ := e.svc.ProcessSeries(context.Background(), []observe.Candidate{pack("favori"), autre}, want, e.now); n != 0 {
		t.Error("à score égal, bonus compris, plus rien ne doit être téléchargé")
	}
}
