package web

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mediahub/internal/grab"
	"mediahub/internal/qbit"
)

func TestMeasureAttributesFilesToRoots(t *testing.T) {
	parent := t.TempDir()
	a, b := filepath.Join(parent, "Animes"), filepath.Join(parent, "Films")
	for _, d := range []string{a, b, filepath.Join(parent, "autre")} {
		os.MkdirAll(d, 0o755)
	}
	os.WriteFile(filepath.Join(a, "x.mkv"), make([]byte, 10000), 0o644)
	os.WriteFile(filepath.Join(b, "y.mkv"), make([]byte, 20000), 0o644)
	os.WriteFile(filepath.Join(parent, "autre", "z.bin"), make([]byte, 5000), 0o644)
	r := measure(parent, []string{filepath.ToSlash(a), filepath.ToSlash(b)})
	if r.roots[filepath.ToSlash(a)] < 10000 || r.roots[filepath.ToSlash(b)] < 20000 || r.roots[filepath.ToSlash(a)] >= r.roots[filepath.ToSlash(b)] {
		t.Fatalf("par dossier: %v", r.roots)
	}
	if r.parent < r.roots[filepath.ToSlash(a)]+r.roots[filepath.ToSlash(b)]+5000 {
		t.Fatalf("le parent doit inclure ses dossiers et le reste : %d / %v", r.parent, r.roots)
	}
}

func TestStorageShowsEveryRootGroupedByParent(t *testing.T) {
	e := setup(t)
	p := t.TempDir()
	a, b := filepath.Join(p, "Animes"), filepath.Join(p, "Series")
	os.MkdirAll(a, 0o755)
	os.MkdirAll(b, 0o755)
	e.st.DB.Exec(`INSERT INTO arr_config(app,name,json) VALUES('sonarr','rootfolder',?),('radarr','rootfolder','[]')`,
		`[{"path":"`+filepath.ToSlash(a)+`"},{"path":"`+filepath.ToSlash(b)+`"}]`)
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	var body string
	for i := 0; i < 50; i++ { // le calcul tourne en arrière-plan
		resp, _ := e.cli.Get(e.srv.URL + "/")
		body = e.body(t, resp)
		if !strings.Contains(body, "calcul de l") {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	for _, want := range []string{filepath.ToSlash(a), filepath.ToSlash(b), filepath.ToSlash(p), " utilisés</span>"} {
		if !strings.Contains(body, want) {
			t.Errorf("tableau de bord sans %q", want)
		}
	}
}

// Disque non monté : le point de montage existe mais aucun dossier racine n'y est. Aucun chiffre de volume ne doit
// s'afficher (il serait celui du disque système).
func TestStorageHidesVolumeWhenNotMounted(t *testing.T) {
	e := setup(t)
	p := filepath.ToSlash(t.TempDir()) // point de montage vide
	e.st.DB.Exec(`INSERT INTO arr_config(app,name,json) VALUES('sonarr','rootfolder',?),('radarr','rootfolder','[]')`, `[{"path":"`+p+`/Series"}]`)
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	resp, _ := e.cli.Get(e.srv.URL + "/")
	body := e.body(t, resp)
	if !strings.Contains(body, "Disque non détecté") {
		t.Fatal("le problème de montage doit être dit")
	}
	for _, bad := range []string{"Occupation du volume", " libres<", "calcul de l", "data-actualise", " utilisés<"} {
		if strings.Contains(body, bad) {
			t.Errorf("%q ne doit pas apparaître pour un disque non monté", bad)
		}
	}
}

// Le disque est là (le dossier parent contient autre chose) mais les dossiers racines manquent : on le dit autrement.
func TestStorageTellsMissingFoldersFromMissingDisk(t *testing.T) {
	e := setup(t)
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "autre"), 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.ToSlash(dir)
	e.st.DB.Exec(`INSERT INTO arr_config(app,name,json) VALUES('sonarr','rootfolder',?),('radarr','rootfolder','[]')`, `[{"path":"`+p+`/Series"}]`)
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	resp, _ := e.cli.Get(e.srv.URL + "/")
	if body := e.body(t, resp); !strings.Contains(body, "Dossiers introuvables") || strings.Contains(body, "Disque non détecté") {
		t.Fatal("dossiers manquants sur un disque présent : attendu « dossiers introuvables »")
	}
}

// La barre du stockage reste neutre tant que 40 % du disque sont libres, puis va du jaune au rouge.
func TestNiveauDisque(t *testing.T) {
	for libre, want := range map[float64]string{100: "", 40: "", 39.9: "jaunit", 30: "jaunit", 29: "jaune", 20: "jaune", 19: "orange", 10: "orange", 9.9: "rouge", 0: "rouge"} {
		if got := niveauDisque(libre); got != want {
			t.Errorf("%v %% libres : %q, attendu %q", libre, got, want)
		}
	}
}

// torrentsFixes répond toujours la même liste.
type torrentsFixes struct {
	clientTorrent
	liste []qbit.Torrent
}

func (c *torrentsFixes) List(context.Context, string) ([]qbit.Torrent, error) { return c.liste, nil }

// Place à venir : ce qui reste à écrire selon qBittorrent, dossier par dossier ; rien quand il ne répond pas.
func TestATelecharger(t *testing.T) {
	q := &torrentsFixes{}
	e := setup(t)
	app := &Server{Deps: Deps{Store: e.st, Auto: func() *grab.Service { return &grab.Service{Q: q, Categories: map[string]string{"movie": "mh"}} }}}
	if _, err := e.st.DB.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,path,raw) VALUES(1,'movie',1,'A','a','/data/Films/A','{}'),(2,'movie',2,'B','b','/data2/Films/B','{}');
		INSERT INTO download(kind,media_src_id,title,indexer,info_hash,category,size,state,grabbed_at) VALUES
		('movie',1,'x','i','AA','mh',100,'downloading','x'),('movie',1,'x','i','bb','mh',50,'grabbed','x'),
		('movie',1,'x','i','cc','mh',1000,'imported','x'),('movie',1,'x','i','dd','mh',1000,'downloading','x'),
		('movie',2,'x','i','ee','mh',7,'downloading','x')`); err != nil {
		t.Fatal(err)
	}
	if n := app.aTelecharger(context.Background())("/data"); n != 0 {
		t.Errorf("qBittorrent muet : %d", n)
	}
	// aa : 30 restants ; bb : contenu inconnu, taille annoncée ; cc : déjà importé ; dd : absent de qBittorrent ; ee : autre dossier
	q.liste = []qbit.Torrent{{Hash: "aa", Size: 100, AmountLeft: 30}, {Hash: "bb"}, {Hash: "cc", Size: 1000, AmountLeft: 5}, {Hash: "ee", Size: 7, AmountLeft: 7}}
	if n := app.aTelecharger(context.Background())("/data"); n != 80 {
		t.Errorf("reste à écrire : %d, attendu 80", n)
	}
}
