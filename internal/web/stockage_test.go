package web

import (
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"mediahub/internal/grab"
)

// L'assistant de stockage : médias du dossier du plus gros au plus petit, saisons en Go, suppression avec les fichiers.
func TestAssistantStockage(t *testing.T) {
	e := setup(t, func(d *Deps) { d.Auto = func() *grab.Service { return &grab.Service{} } })
	base := filepath.ToSlash(t.TempDir())
	root := base + "/Series"
	for _, d := range []string{root + "/Petit", root + "/Grosse", base + "/Series2/Ailleurs"} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.st.DB.Exec(`INSERT INTO arr_config(app,name,json) VALUES('sonarr','rootfolder',?)`, `[{"path":"`+root+`"},{"path":"`+base+`/Series2"}]`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.DB.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,path,raw) VALUES
		(1,'movie',1,'Petit film','a petit film',?,'{}'),(2,'series',2,'Grosse série','grosse',?,'{}'),(3,'series',3,'Ailleurs','ailleurs',?,'{}')`,
		root+"/Petit", root+"/Grosse", base+"/Series2/Ailleurs"); err != nil {
		t.Fatal(err)
	}
	// fichier 11 : double épisode de la saison 1, compté une fois ; 12 : saison 2 ; 13 : spécial ; 14 : sans épisode
	if _, err := e.st.DB.Exec(`INSERT INTO media_file(media_id,src_id,relative_path,size,raw) VALUES
		(1,10,'a',2147483648,'{}'),(2,11,'b',3221225472,'{}'),(2,12,'c',5368709120,'{}'),(2,13,'d',536870912,'{}'),(2,14,'e',1073741824,'{}'),(3,15,'f',1,'{}');
		INSERT INTO episode(media_id,src_id,season,number,title,air_date,monitored,file_src_id) VALUES
		(2,1,1,1,'','',1,11),(2,2,1,2,'','',1,11),(2,3,2,1,'','',1,12),(2,4,0,1,'','',1,13)`); err != nil {
		t.Fatal(err)
	}
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	adresse := "/stockage?dossier=" + url.QueryEscape(root)
	page := func(u string) (int, string) {
		resp, err := e.cli.Get(e.srv.URL + u)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, e.body(t, resp)
	}
	code, b := page(adresse)
	i := 0
	for _, w := range []string{"Grosse série", "9,5 Go", "Saison 1", "3,0 Go", "Saison 2", "5,0 Go", "Épisodes spéciaux", "0,50 Go", "Autres fichiers", "1,0 Go", "Petit film", "2,0 Go"} {
		j := strings.Index(b[i:], w)
		if j < 0 {
			t.Fatalf("%d : %q absent ou mal placé", code, w)
		}
		i += j
	}
	if strings.Contains(b, "Ailleurs") {
		t.Error("un média d'un autre dossier apparaît")
	}
	_, n := page(adresse + "&tri=nom")
	if g, p := strings.Index(n, ">Grosse série<"), strings.Index(n, ">Petit film<"); p < 0 || g < p || !strings.Contains(n, "Trier : ordre alphabétique") {
		t.Error("tri alphabétique")
	}
	if code, _ := page("/stockage?dossier=" + url.QueryEscape(base)); code != 404 {
		t.Errorf("dossier non déclaré : %d", code)
	}
	tok := e.csrf(t, adresse)
	del := func(id string) string {
		resp, err := e.cli.PostForm(e.srv.URL+"/media/"+id+"/supprimer", url.Values{"csrf": {tok}, "fichiers": {"1"}, "retour": {adresse}})
		if err != nil {
			t.Fatal(err)
		}
		e.body(t, resp)
		return resp.Header.Get("Location")
	}
	if l := del("2"); l != adresse {
		t.Errorf("retour : %s", l)
	}
	if _, err := os.Stat(root + "/Grosse"); err == nil {
		t.Error("les fichiers sont toujours là")
	}
	if _, b = page(adresse); strings.Contains(b, "Grosse série") || !strings.Contains(b, "Petit film") {
		t.Error("la liste doit perdre la série supprimée, et elle seule")
	}
	// disque débranché : rien n'est oublié, aucun bouton
	if err := os.Rename(root, base+"/ailleurs"); err != nil {
		t.Fatal(err)
	}
	if l, _ := url.QueryUnescape(del("1")); !strings.Contains(l, "rien n'a été supprimé") {
		t.Errorf("disque absent : %s", l)
	}
	if _, b = page(adresse); !strings.Contains(b, "Petit film") || strings.Contains(b, "/media/1/supprimer") {
		t.Error("disque absent : le média reste, sans bouton de suppression")
	}
}

// La barre : dossiers du plus gros au plus petit, puis le reste occupé, puis les téléchargements en cours ; le libre n'a
// pas de morceau.
func TestBarreStockage(t *testing.T) {
	classes := func(g storageGroup) (out string) {
		for _, x := range g.Segments {
			out += x.Classe + "@" + x.X + " "
		}
		return out
	}
	g := storageGroup{HasVolume: true, Occupe: 50, Prevu: 60, Folders: []folderRow{{Path: "/d/A", Octets: 10}, {Path: "/d/Vide"}, {Path: "/d/B", Octets: 30}}}
	g.barre(100)
	if got := classes(g); got != "part-1@0.000 part-2@30.000 part-autres@40.000 part-prevue@50.000 " {
		t.Errorf("morceaux : %s", got)
	}
	if g.Folders[0].Nom() != "B" || g.Folders[2].Nom() != "Vide" || g.Autres == "" || g.EnCours == "" {
		t.Errorf("ordre : %+v, autres %q", g.Folders, g.Autres)
	}
	// taille du disque inconnue : répartition entre les dossiers, qui remplit la barre
	g = storageGroup{Folders: []folderRow{{Path: "/d/A", Octets: 1}, {Path: "/d/B", Octets: 3}}}
	if g.barre(0); classes(g) != "part-1@0.000 part-2@75.000 " || g.Autres != "" {
		t.Errorf("sans volume : %s %q", classes(g), g.Autres)
	}
	// rien de mesuré : pas de barre
	g = storageGroup{Folders: []folderRow{{Path: "/d/A"}}}
	if g.barre(0); len(g.Segments) != 0 {
		t.Errorf("dossiers vides : %+v", g.Segments)
	}
	// plus de dossiers que de teintes : la dernière sert aux suivants
	g = storageGroup{Folders: make([]folderRow, 7)}
	for i := range g.Folders {
		g.Folders[i].Octets = 1
	}
	if g.barre(0); g.Folders[6].Teinte != teintesParts {
		t.Errorf("teinte : %d", g.Folders[6].Teinte)
	}
}

// app.js pose ces classes sur toute la page pendant une ouverture : une règle seule du même nom changerait ses textes.
func TestClassesOuvertureReservees(t *testing.T) {
	css, err := os.ReadFile("static/css/components.css")
	if err != nil {
		t.Fatal(err)
	}
	if m := regexp.MustCompile(`(?m)^\s*\.(directe|avance|recule|part|vient|gauche|droite)\s*[,{].*`).Find(css); m != nil {
		t.Errorf("règle à renommer : %s", m)
	}
}
