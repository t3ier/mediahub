package web

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"mediahub/internal/auth"
	"mediahub/internal/config"
	"mediahub/internal/jobs"
	"mediahub/internal/notify"
	"mediahub/internal/store"
)

type env struct {
	srv *httptest.Server
	cli *http.Client
	st  *store.Store
	cfg *config.Config
}

func setup(t *testing.T, mods ...func(*Deps)) *env {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	hash, _ := auth.HashPassword("motdepasse-test")
	st.UpsertUser("admin", hash)
	cfg, _ := config.Load("")
	cfg.Backup.Dir = filepath.Join(t.TempDir(), "bk")
	deps := Deps{Cfg: cfg, Store: st, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Notify: notify.NewDiscord(""), Version: "test"}
	for _, m := range mods {
		m(&deps)
	}
	s, err := New(deps)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	jar, _ := cookiejar.New(nil)
	cli := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &env{srv: ts, cli: cli, st: st, cfg: cfg}
}

var csrfRe = regexp.MustCompile(`name="(?:csrf|login_csrf)" value="([0-9a-f]+)"`)

func (e *env) body(t *testing.T, resp *http.Response) string {
	t.Helper()
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return string(b)
}

func (e *env) login(t *testing.T, user, pw string) *http.Response {
	t.Helper()
	resp, err := e.cli.Get(e.srv.URL + "/login")
	if err != nil {
		t.Fatal(err)
	}
	m := csrfRe.FindStringSubmatch(e.body(t, resp))
	if m == nil {
		t.Fatal("jeton login_csrf absent de la page de connexion")
	}
	resp, err = e.cli.PostForm(e.srv.URL+"/login", url.Values{"user": {user}, "password": {pw}, "login_csrf": {m[1]}})
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func TestHealthzIsPublic(t *testing.T) {
	e := setup(t)
	resp, _ := e.cli.Get(e.srv.URL + "/healthz")
	b := e.body(t, resp)
	if resp.StatusCode != 200 || !strings.Contains(b, `"status":"ok"`) {
		t.Fatalf("%d %s", resp.StatusCode, b)
	}
}

func TestProtectedPagesRedirectToLogin(t *testing.T) {
	e := setup(t)
	for _, p := range []string{"/", "/reglages"} {
		resp, _ := e.cli.Get(e.srv.URL + p)
		if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/login" {
			t.Fatalf("%s: %d %s", p, resp.StatusCode, resp.Header.Get("Location"))
		}
	}
}

func TestSecurityHeaders(t *testing.T) {
	e := setup(t)
	resp, _ := e.cli.Get(e.srv.URL + "/login")
	e.body(t, resp)
	for _, h := range []string{"Content-Security-Policy", "X-Content-Type-Options", "X-Frame-Options", "Referrer-Policy"} {
		if resp.Header.Get(h) == "" {
			t.Errorf("en-tête %s manquant", h)
		}
	}
	if c := resp.Header.Values("Set-Cookie"); len(c) == 0 || !strings.Contains(c[0], "HttpOnly") || !strings.Contains(c[0], "SameSite=Lax") {
		t.Errorf("cookie de login mal protégé: %v", c)
	}
}

func TestLoginRequiresCSRFToken(t *testing.T) {
	e := setup(t)
	resp, _ := e.cli.PostForm(e.srv.URL+"/login", url.Values{"user": {"admin"}, "password": {"motdepasse-test"}, "login_csrf": {"forgé"}})
	e.body(t, resp)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("connexion sans jeton valide: %d", resp.StatusCode)
	}
}

func TestLoginFlow(t *testing.T) {
	e := setup(t)
	resp := e.login(t, "admin", "mauvais")
	e.body(t, resp)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("mauvais mot de passe: %d", resp.StatusCode)
	}
	resp = e.login(t, "inconnu", "motdepasse-test")
	e.body(t, resp)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("utilisateur inconnu: %d", resp.StatusCode)
	}
	resp = e.login(t, "admin", "motdepasse-test")
	e.body(t, resp)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("bonne connexion: %d", resp.StatusCode)
	}
	for _, p := range []string{"/", "/reglages"} {
		resp, _ = e.cli.Get(e.srv.URL + p)
		b := e.body(t, resp)
		if resp.StatusCode != 200 || !strings.Contains(b, "mediahub") {
			t.Fatalf("%s: %d", p, resp.StatusCode)
		}
	}
}

func TestLoginRememberMe(t *testing.T) {
	cookie := func(remember bool) *http.Cookie {
		e := setup(t)
		resp, _ := e.cli.Get(e.srv.URL + "/login")
		m := csrfRe.FindStringSubmatch(e.body(t, resp))
		f := url.Values{"user": {"admin"}, "password": {"motdepasse-test"}, "login_csrf": {m[1]}}
		if remember {
			f.Set("remember", "1")
		}
		resp, _ = e.cli.PostForm(e.srv.URL+"/login", f)
		e.body(t, resp)
		for _, c := range resp.Cookies() {
			if c.Name == sessionCookie {
				return c
			}
		}
		t.Fatal("cookie de session absent")
		return nil
	}
	if c := cookie(true); c.MaxAge != int((30 * 24 * time.Hour).Seconds()) {
		t.Errorf("« se souvenir de moi » : cookie de 30 jours attendu, MaxAge = %d", c.MaxAge)
	}
	if c := cookie(false); c.MaxAge != 0 || !c.Expires.IsZero() {
		t.Errorf("sans la case : cookie de session attendu, MaxAge = %d", c.MaxAge)
	}
}

func TestLoginRateLimit(t *testing.T) {
	e := setup(t)
	for i := 0; i < 5; i++ {
		e.body(t, e.login(t, "admin", "mauvais"))
	}
	resp := e.login(t, "admin", "motdepasse-test") // même avec le bon mot de passe : bloqué
	e.body(t, resp)
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("pas de limitation après 5 échecs: %d", resp.StatusCode)
	}
}

func TestLogoutNeedsCSRFAndEndsSession(t *testing.T) {
	e := setup(t)
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	resp, _ := e.cli.Get(e.srv.URL + "/reglages") // la déconnexion est dans Réglages, « Apparence et session »
	m := csrfRe.FindStringSubmatch(e.body(t, resp))
	if m == nil {
		t.Fatal("jeton csrf absent des réglages")
	}
	resp, _ = e.cli.PostForm(e.srv.URL+"/logout", url.Values{})
	e.body(t, resp)
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("déconnexion sans CSRF: %d", resp.StatusCode)
	}
	resp, _ = e.cli.PostForm(e.srv.URL+"/logout", url.Values{"csrf": {m[1]}})
	e.body(t, resp)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("déconnexion: %d", resp.StatusCode)
	}
	resp, _ = e.cli.Get(e.srv.URL + "/")
	e.body(t, resp)
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("session encore valide après déconnexion: %d", resp.StatusCode)
	}
}

// La CSP (default-src 'self') interdit les styles et scripts en ligne : aucune page ne doit en contenir.
func TestNoInlineStylesOrScripts(t *testing.T) {
	e := setup(t)
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	for _, p := range []string{"/", "/reglages", "/login"} {
		resp, _ := e.cli.Get(e.srv.URL + p)
		b := e.body(t, resp)
		inline := false
		for _, tag := range regexp.MustCompile(`<script\b[^>]*>`).FindAllString(b, -1) {
			if !strings.Contains(tag, "src=") {
				inline = true
			}
		}
		if strings.Contains(b, " style=") || strings.Contains(b, "<style") || inline {
			t.Fatalf("%s contient du style ou du script en ligne (bloqué par la CSP)", p)
		}
	}
}

func TestStaticCSSServed(t *testing.T) {
	e := setup(t)
	resp, _ := e.cli.Get(e.srv.URL + "/login")
	page := e.body(t, resp)
	m := regexp.MustCompile(`href="(/static/css/app\.[0-9a-f]+\.css)"`).FindStringSubmatch(page)
	if m == nil {
		t.Fatal("feuille de style absente de la page")
	}
	resp, _ = e.cli.Get(e.srv.URL + m[1])
	if cc := resp.Header.Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Fatalf("cache statique : %q", cc)
	}
	b := e.body(t, resp)
	if resp.StatusCode != 200 || !strings.Contains(b, "light-dark(") {
		t.Fatalf("css: %d", resp.StatusCode)
	}
}

func TestLibraryPages(t *testing.T) {
	e := setup(t)
	_, err := e.st.DB.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,year,path,raw) VALUES
		(1,'series',1,'Une Série <b>','une serie',2020,'/data/s','{}'),(2,'movie',1,'Un Film','un film',2019,'/data/f','{}')`)
	if err != nil {
		t.Fatal(err)
	}
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	get := func(p string) (int, string) {
		resp, _ := e.cli.Get(e.srv.URL + p)
		return resp.StatusCode, e.body(t, resp)
	}
	if c, b := get("/bibliotheque?type=series"); c != 200 || !strings.Contains(b, "Une Série &lt;b&gt;") || strings.Contains(b, "Un Film") {
		t.Fatalf("séries: %d (échappement HTML ou filtre de type)", c)
	}
	if c, b := get("/bibliotheque?type=movie&q=film"); c != 200 || !strings.Contains(b, "Un Film") {
		t.Fatalf("films: %d", c)
	}
	if _, b := get("/bibliotheque?q=zzz"); strings.Contains(b, "0 résultat") || !strings.Contains(b, `<span class="compte zero">0</span>`) || !strings.Contains(b, "Aucun résultat pour ces filtres") || strings.Contains(b, "import-arr") {
		t.Fatal("recherche sans résultat : le message doit parler des filtres, pas de l'import")
	}
	if _, b := get("/bibliotheque"); strings.Contains(b, "popovertarget") || strings.Contains(b, `href="#plus"`) || strings.Contains(b, `href="/systeme"`) {
		t.Fatal("plus de menu « Plus » ni de page Système : tout tient dans la barre de navigation")
	}
	if _, b := get("/bibliotheque?tri=taille&sens=asc"); !strings.Contains(b, `aria-sort="ascending"`) || !strings.Contains(b, "tri=taille&amp;sens=desc") {
		t.Fatal("tri par clic sur l'en-tête : sens et lien inverse attendus")
	}
	if c, _ := get("/media/1"); c != 200 {
		t.Fatalf("fiche: %d", c)
	}
	if c, _ := get("/media/999"); c != 404 {
		t.Fatalf("fiche inconnue: %d", c)
	}
	if c, _ := get("/media/abc"); c != 404 {
		t.Fatalf("fiche invalide: %d", c)
	}
}

func TestObservationPage(t *testing.T) {
	e := setup(t)
	_, err := e.st.DB.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,year,path,raw) VALUES (1,'series',1,'Une Série','une serie',2020,'/data/s','{}');
		INSERT INTO release(id,indexer,guid_hash,title,first_seen,last_seen) VALUES (1,'Idx','h1','Une.Serie.S01E01 <i>x</i>','2026-12-04T10:00:00Z','2026-12-04T10:00:00Z'),(2,'Idx','h2','Inconnue.S01E01','2026-12-04T10:00:00Z','2026-12-04T10:00:00Z');
		INSERT INTO decision(release_id,source,decided_at,media_id,approved,rejections,quality,score) VALUES
		 (1,'mediahub','2026-12-04T10:01:00Z',1,0,'[{"code":"QualityNotWanted","message":"Remux-1080p is not wanted in profile"}]','Remux-1080p',10),
		 (2,'mediahub','2026-12-04T10:01:00Z',NULL,0,'[{"code":"UnknownMedia","message":"Unknown"}]','',0);
		INSERT INTO indexer_stat(indexer,day,requests,errors,items) VALUES ('Idx','2026-12-04',3,1,200);`)
	if err != nil {
		t.Fatal(err)
	}
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	get := func(p string) (int, string) {
		resp, _ := e.cli.Get(e.srv.URL + p)
		return resp.StatusCode, e.body(t, resp)
	}
	// case « Rechercher automatiquement… » : décochée d'origine, enregistrée par le formulaire des Réglages
	if _, b := get("/reglages"); !strings.Contains(b, "Télécharger automatiquement les éléments suivis manquants") || strings.Contains(b, `data-auto-envoi autocomplete="off" checked`) {
		t.Fatal("réglages : case de recherche automatique absente ou cochée d'origine")
	}
	if jobs.AutoSearchOn(e.st) {
		t.Fatal("recherche automatique active sans avoir été cochée")
	}
	e.body(t, mustPost(e, "/reglages/recherche-auto", url.Values{"csrf": {e.csrf(t, "/reglages")}, "active": {"1"}}))
	if _, b := get("/reglages"); !jobs.AutoSearchOn(e.st) || !strings.Contains(b, `data-auto-envoi autocomplete="off" checked`) {
		t.Fatal("recherche automatique non enregistrée")
	}
	e.body(t, mustPost(e, "/reglages/recherche-auto", url.Values{"csrf": {e.csrf(t, "/reglages")}}))
	if jobs.AutoSearchOn(e.st) {
		t.Fatal("recherche automatique non désactivée")
	}
}

func TestNotificationsPage(t *testing.T) {
	e := setup(t)
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	get := func() (string, string) {
		resp, _ := e.cli.Get(e.srv.URL + "/notifications")
		if resp.StatusCode != 200 {
			t.Fatalf("notifications: %d", resp.StatusCode)
		}
		b := e.body(t, resp)
		m := csrfRe.FindStringSubmatch(b)
		if m == nil {
			t.Fatal("csrf absent")
		}
		return b, m[1]
	}
	b, csrf := get()
	for _, e := range notify.Catalog {
		if !strings.Contains(b, `name="ev.`+e.ID+`.on"`) {
			t.Errorf("événement %s absent de l'écran", e.ID)
		}
	}
	// sans jeton CSRF : refusé
	resp, _ := e.cli.PostForm(e.srv.URL+"/notifications/general", url.Values{"quiet": {"1"}})
	if resp.StatusCode != 403 {
		t.Fatalf("POST sans CSRF : %d", resp.StatusCode)
	}
	resp.Body.Close()
	// heures calmes, puis interrupteur d'un événement
	for path, form := range map[string][]url.Values{
		"/notifications/general": {
			{"quiet": {"1"}, "quiet_from": {"22"}, "quiet_to": {"6"}},
		},
		"/notifications/evenement": {{"event": {"import"}}},
	} {
		for _, f := range form {
			f.Set("csrf", csrf)
			resp, _ = e.cli.PostForm(e.srv.URL+path, f)
			if resp.StatusCode != 303 {
				t.Fatalf("%s : %d", path, resp.StatusCode)
			}
			resp.Body.Close()
		}
	}
	p := LoadPrefs(e.st)
	if !p.Quiet.Enabled || p.Quiet.From != 22 {
		t.Fatalf("heures calmes = %+v", p)
	}
	if p.Events["import"].Enabled {
		t.Fatalf("événements = %+v", p.Events)
	}
	b, _ = get()
	if !strings.Contains(b, `De 22 h à 6 h`) {
		t.Error("les réglages enregistrés doivent être réaffichés")
	}
}
