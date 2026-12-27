package web

import (
	"net/url"
	"strconv"
	"strings"
	"testing"
)

// Sélection multiple de la bibliothèque : cases et barre d'actions présentes, suivi en lot, suppression confirmée.
func TestLibraryBulk(t *testing.T) {
	e := setup(t)
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	if _, err := e.st.DB.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,path,monitored,raw) VALUES
		(1,'series',10,'Ma Série','ma serie','/inexistant/s',1,'{}'),(2,'movie',20,'Mon Film','mon film','/inexistant/f',1,'{}'),(3,'movie',30,'Autre Film','autre film','/inexistant/a',1,'{}')`); err != nil {
		t.Fatal(err)
	}
	resp, _ := e.cli.Get(e.srv.URL + "/bibliotheque?type=tout")
	page := e.body(t, resp)
	for _, want := range []string{`action="/bibliotheque/lot"`, `form="lot" name="id" value="1"`, `data-lot-tout="lot"`, `class="affiche-coche"`, `value="rechercher"`, `value="supprimer"`, `>Dossier`, `title="/inexistant"`} {
		if !strings.Contains(page, want) {
			t.Errorf("bibliothèque sans %q", want)
		}
	}
	monitored := func(id int) (n int) {
		if err := e.st.DB.QueryRow(`SELECT monitored FROM media WHERE id=?`, id).Scan(&n); err != nil {
			return -1
		}
		return
	}
	post := func(v url.Values) {
		t.Helper()
		v.Set("csrf", e.csrf(t, "/bibliotheque"))
		resp, err := e.cli.PostForm(e.srv.URL+"/bibliotheque/lot", v)
		if err != nil {
			t.Fatal(err)
		}
		e.body(t, resp)
	}
	post(url.Values{"id": {"2", "3"}, "action": {"supprimer"}})
	if monitored(2) != -1 || monitored(3) != -1 || monitored(1) == -1 {
		t.Errorf("suppression en lot : restent %d %d, série %d", monitored(2), monitored(3), monitored(1))
	}
}

// Nombre d'éléments par page : 50 par défaut, 100, 200, 500 ou tout, choisi par un sélecteur.
func TestLibraryPerPage(t *testing.T) {
	e := setup(t)
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	for i := 1; i <= 120; i++ {
		if _, err := e.st.DB.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,path,monitored,raw) VALUES(?,'movie',?,?,?,'/inexistant',1,'{}')`,
			i, i, "Film "+strconv.Itoa(i), "film "+strconv.Itoa(1000+i)); err != nil {
			t.Fatal(err)
		}
	}
	for par, want := range map[string]int{"": 50, "100": 100, "200": 120, "tout": 120, "9999": 50} {
		resp, _ := e.cli.Get(e.srv.URL + "/bibliotheque?type=movie&par=" + par)
		page := e.body(t, resp)
		if n := strings.Count(page, `form="lot" name="id"`); n != want {
			t.Errorf("par=%q : %d éléments affichés, attendu %d", par, n, want)
		}
		if !strings.Contains(page, ` name="par" data-auto-envoi`) {
			t.Errorf("par=%q : sélecteur absent", par)
		}
	}
	resp, _ := e.cli.Get(e.srv.URL + "/bibliotheque?type=movie&par=100")
	if page := e.body(t, resp); !strings.Contains(page, `<option value="100" selected>`) || !strings.Contains(page, "par=100&amp;page=2") {
		t.Error("le choix « 100 par page » doit être conservé dans le sélecteur et dans les liens de pagination")
	}
}

// Application installable sur l'écran d'accueil (iOS, Android) et mise à jour automatique d'une page restée ouverte.
func TestInstallableWebApp(t *testing.T) {
	e := setup(t)
	resp, _ := e.cli.Get(e.srv.URL + "/login")
	page := e.body(t, resp)
	for _, want := range []string{`rel="apple-touch-icon" href="/static/img/app-180.`, `name="apple-mobile-web-app-capable" content="yes"`, `rel="manifest"`, `data-build="`, `viewport-fit=cover`} {
		if !strings.Contains(page, want) {
			t.Errorf("page sans %q", want)
		}
	}
	if resp.Header.Get("Cache-Control") != "no-store" {
		t.Error("les pages ne doivent jamais être mises en cache : c'est ce qui garantit la mise à jour de l'application installée")
	}
	build := page[strings.Index(page, `data-build="`)+12:]
	build = build[:strings.Index(build, `"`)]
	resp, _ = e.cli.Get(e.srv.URL + "/healthz")
	if h := e.body(t, resp); !strings.Contains(h, `"build":"`+build+`"`) {
		t.Errorf("/healthz doit annoncer le même identifiant de version que la page (%s) : %s", build, h)
	}
	resp, _ = e.cli.Get(e.srv.URL + "/manifest.webmanifest")
	m := e.body(t, resp)
	for _, want := range []string{`"display":"standalone"`, `"start_url":"/"`, `"sizes":"192x192"`, `"sizes":"512x512"`, `"purpose":"maskable"`} {
		if !strings.Contains(m, want) {
			t.Errorf("manifeste sans %s", want)
		}
	}
	icon := page[strings.Index(page, `/static/img/app-180.`):]
	icon = icon[:strings.Index(icon, `"`)]
	resp, _ = e.cli.Get(e.srv.URL + icon)
	if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Cache-Control"), "immutable") {
		t.Errorf("icône %s : %d %s", icon, resp.StatusCode, resp.Header.Get("Cache-Control"))
	}
	resp.Body.Close()
}
