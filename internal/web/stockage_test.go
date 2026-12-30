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

// Les tranches se suivent, un dossier seul fait un tour complet, un dossier vide n'a pas de tranche.
func TestCamembert(t *testing.T) {
	fs := []folderRow{{Octets: 3}, {Octets: 0}, {Octets: 1}}
	camembert(fs)
	if !strings.HasPrefix(fs[0].Trace, "M50.369 1.001A49 49 0 1 1 1.001 50.369L") || fs[1].Trace != "" || !strings.HasPrefix(fs[2].Trace, "M1.001 49.631A49 49 0 0 1 49.631 1.001L") {
		t.Errorf("tracés : %+v", fs)
	}
	if fs[0].Pourcent != "75,0 %" || fs[2].Couleur != 3 {
		t.Errorf("part ou couleur : %+v", fs)
	}
	seul := []folderRow{{Octets: 5}}
	if camembert(seul); !strings.HasPrefix(seul[0].Trace, "M50.000 1.000A49 49 0 1 1 49.9") {
		t.Errorf("tour complet : %s", seul[0].Trace)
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
