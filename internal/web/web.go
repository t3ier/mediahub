// Package web fournit l'interface HTTP de mediahub (pages rendues côté serveur, sans JavaScript au jalon M0).
package web

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"mediahub/internal/logbuf"
	"mediahub/internal/tmdb"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"mediahub/internal/auth"
	"mediahub/internal/backup"
	"mediahub/internal/config"
	"mediahub/internal/grab"
	"mediahub/internal/imgcache"
	"mediahub/internal/notify"
	"mediahub/internal/search"
	"mediahub/internal/store"
)

//go:embed templates/*.html static/*
var assets embed.FS

const (
	sessionCookie = "mh_session"
	loginCookie   = "mh_login"
	sessionTTL    = 30 * 24 * time.Hour // « Se souvenir de moi »
	shortTTL      = 12 * time.Hour      // sans la case : cookie de session, validité serveur limitée
)

type Deps struct {
	Cfg          *config.Config
	Store        *store.Store
	Log          *slog.Logger
	Notify       *notify.Discord
	Disp         *notify.Dispatcher                          // notifications détaillées
	Auto         func() *grab.Service                        // service de téléchargement (peut renvoyer nil)
	Search       Searcher                                    // recherche et téléchargement manuels (peut être nil)
	Tasks        func(ctx context.Context, key string) error // lancement manuel d'une tâche planifiée
	Restart      func()                                      // redémarre le service (restauration)
	Logs         *logbuf.Buffer
	TMDBEpisodes func(ctx context.Context, tvID int) ([]tmdb.Episode, error) // épisodes TMDB (nil : pas de clé)
	Version      string
}

type Server struct {
	Deps
	start     time.Time
	tpl       map[string]*template.Template
	limiter   *auth.Limiter
	verifs    chan struct{} // vérifications de mot de passe en cours
	cache     search.Cache
	nets      []*net.IPNet
	proxies   []*net.IPNet // proxys inverses de confiance (config trusted_proxies)
	localCSRF string
	assets    *assetSet
	Imgs      *imgcache.Cache
	usage     usageCache
	reco      recoCache
	caps      capsCache
	bgSearch  sync.Mutex // recherches en arrière-plan : un lot à la fois
	metr      metricsRing
}

type view struct {
	Title, Page, User, CSRF, Flash, LoginCSRF, Version, Q string
	Lecture                                               bool // compte non administrateur
	Fragment                                              bool // contenu seul, sans l'habillage : chargé dans une fenêtre (popup)
	Crumbs                                                []crumb
	Checks                                                []check
	CanNotify                                             bool
	Voile                                                 bool // arrivée depuis l'écran de lancement : le logo reste par-dessus
	Data                                                  any
}

// Parent : la page au-dessus de celle affichée (bouton de retour du téléphone), nil pour la racine d'un onglet.
func (v view) Parent() *crumb {
	if n := len(v.Crumbs); n > 1 {
		return &v.Crumbs[n-2]
	}
	return nil
}

// Courant : le nom de la page affichée, dernier maillon du fil d'Ariane.
func (v view) Courant() string {
	if n := len(v.Crumbs); n > 0 {
		return v.Crumbs[n-1].Label
	}
	return ""
}

type check struct{ Name, Status, Class, Detail string }

func New(d Deps) (*Server, error) {
	s := &Server{Deps: d, start: time.Now(), tpl: map[string]*template.Template{}, limiter: auth.NewLimiter(5, 15*time.Minute), verifs: make(chan struct{}, 2)}
	s.Imgs = imgcache.New(filepath.Join(d.Cfg.DataDir, "imgcache"))
	var err error
	if s.assets, err = newAssets(); err != nil {
		return nil, err
	}
	for _, p := range []string{"login", "dashboard", "health", "library", "media", "saison", "notifications", "activite", "ajouter", "recherche", "importer", "dossiers", "calendrier", "taches", "sauvegardes", "fichiers", "resoudre", "indexeurs", "reglages", "profils", "profil", "formats", "format", "tailles", "nommage", "introuvable", "comptes"} {
		t, err := template.New("base.html").Funcs(s.funcs()).ParseFS(assets, "templates/base.html", "templates/"+p+".html")
		if err != nil {
			return nil, fmt.Errorf("template %s: %w", p, err)
		}
		s.tpl[p] = t
	}
	if s.nets, err = cidrs("local_bypass", d.Cfg.LocalBypass); err != nil {
		return nil, err
	}
	if s.proxies, err = cidrs("trusted_proxies", d.Cfg.TrustedProxies); err != nil {
		return nil, err
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	s.localCSRF = hex.EncodeToString(b)
	s.metr.once.Do(func() { go s.metr.run() }) // l'historique de charge se remplit dès le démarrage, pas à la première visite
	s.prefetchReco()
	return s, nil
}

// bypass : la requête vient d'un réseau dispensé de connexion (config local_bypass).
func (s *Server) bypass(r *http.Request) bool {
	if len(s.nets) == 0 {
		return false
	}
	return within(s.nets, s.clientIP(r))
}

func cidrs(key string, list []string) (out []*net.IPNet, err error) {
	for _, c := range list {
		_, n, err := net.ParseCIDR(strings.TrimSpace(c))
		if err != nil {
			return nil, fmt.Errorf("%s: %q n'est pas un réseau CIDR valide", key, c)
		}
		out = append(out, n)
	}
	return out, nil
}

func within(nets []*net.IPNet, addr string) bool {
	ip := net.ParseIP(addr)
	for _, n := range nets {
		if ip != nil && n.Contains(ip) {
			return true
		}
	}
	return false
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /static/", s.assets.handler())
	mux.HandleFunc("GET /manifest.webmanifest", s.manifest)
	mux.HandleFunc("GET /img", s.authed(s.image))
	mux.HandleFunc("GET /recherche/suggestions", s.authed(s.suggestions))
	mux.HandleFunc("GET /healthz", s.healthz)
	mux.HandleFunc("GET /login", s.loginPage)
	mux.HandleFunc("POST /login", s.loginSubmit)
	mux.HandleFunc("POST /logout", s.authed(s.logout))
	mux.HandleFunc("GET /{$}", s.launch(s.authed(s.dashboard)))
	mux.HandleFunc("GET /lancement/{image}", s.launchImage)
	mux.HandleFunc("GET /", s.authed(s.notFound))
	mux.HandleFunc("GET /bibliotheque", s.authed(s.library))
	mux.HandleFunc("POST /bibliotheque/lot", s.authed(s.libraryBulk))
	mux.HandleFunc("GET /media/{id}", s.authed(s.mediaPage))
	mux.HandleFunc("GET /activite", s.authed(s.activity))
	mux.HandleFunc("GET /activite/metriques", s.authed(s.metrics))
	mux.HandleFunc("POST /activite/retirer", s.authed(s.activityRemove))
	mux.HandleFunc("POST /activite/retirer-lot", s.authed(s.activityRemoveMany))
	mux.HandleFunc("GET /activite/resoudre", s.authed(s.resolvePage))
	mux.HandleFunc("POST /activite/resoudre", s.authed(s.resolveRun))
	mux.HandleFunc("POST /activite/blocklister", s.authed(s.activityBlock))
	mux.HandleFunc("POST /activite/pause", s.authed(s.activityPause))
	mux.HandleFunc("POST /activite/relancer", s.authed(s.activityRetry))
	mux.HandleFunc("POST /activite/relancer-tout", s.authed(s.activityRetryAll))
	mux.HandleFunc("POST /activite/supprimer-echecs", s.authed(s.clearFailures))
	mux.HandleFunc("POST /blocklist/supprimer", s.authed(s.blocklistDelete))
	mux.HandleFunc("POST /activite/rechercher-manquants", s.authed(s.searchMissing))
	mux.HandleFunc("POST /media/{id}/renommer", s.authed(s.renameApply))
	mux.HandleFunc("GET /media/{id}/importer", s.authed(s.importPage))
	mux.HandleFunc("POST /media/{id}/importer", s.authed(s.importRun))
	mux.HandleFunc("GET /dossiers", s.authed(s.roots))
	mux.HandleFunc("GET /dossiers/parcourir", s.authed(s.parcourir))
	mux.HandleFunc("GET /dossiers/aide-ecriture", s.authed(s.aideEcritureFragment))
	mux.HandleFunc("POST /dossiers/ajouter", s.authed(s.rootAdd))
	mux.HandleFunc("POST /dossiers/modifier", s.authed(s.rootUpdate))
	mux.HandleFunc("POST /dossiers/supprimer", s.authed(s.rootDelete))
	mux.HandleFunc("GET /calendrier", s.authed(s.calendar))
	mux.HandleFunc("GET /reglages", s.authed(s.settingsIndex))
	mux.HandleFunc("GET /reglages/profils", s.authed(s.profilesList))
	mux.HandleFunc("GET /reglages/profils/{app}/{id}", s.authed(s.profileForm))
	mux.HandleFunc("POST /reglages/profils/{app}/{id}", s.authed(s.profileSave))
	mux.HandleFunc("POST /reglages/profils/{app}/{id}/dupliquer", s.authed(s.profileClone))
	mux.HandleFunc("POST /reglages/profils/{app}/{id}/supprimer", s.authed(s.profileDelete))
	mux.HandleFunc("GET /reglages/formats", s.authed(s.formatsList))
	mux.HandleFunc("GET /reglages/formats/{app}/{id}", s.authed(s.formatForm))
	mux.HandleFunc("POST /reglages/formats/{app}/{id}", s.authed(s.formatSave))
	mux.HandleFunc("POST /reglages/formats/{app}/{id}/dupliquer", s.authed(s.formatClone))
	mux.HandleFunc("POST /reglages/formats/{app}/{id}/supprimer", s.authed(s.formatDelete))
	mux.HandleFunc("GET /reglages/tailles/{app}", s.authed(s.sizesForm))
	mux.HandleFunc("POST /reglages/tailles/{app}", s.authed(s.sizesSave))
	mux.HandleFunc("GET /reglages/nommage", s.authed(s.namingForm))
	mux.HandleFunc("POST /reglages/nommage", s.authed(s.namingSave))
	mux.HandleFunc("POST /reglages/nommage/films", s.authed(s.movieNamingSave))
	mux.HandleFunc("GET /systeme", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/reglages", http.StatusMovedPermanently)
	})
	mux.HandleFunc("POST /reglages/mise-a-jour", s.authed(s.majInstall))
	mux.HandleFunc("POST /reglages/verifier-maj", s.authed(s.majCheck))
	mux.HandleFunc("GET /reglages/comptes", s.authed(s.accounts))
	mux.HandleFunc("POST /reglages/comptes", s.authed(s.accountSave))
	mux.HandleFunc("GET /reglages/taches", s.authed(s.system("taches", "Tâches planifiées")))
	mux.HandleFunc("GET /reglages/sauvegardes", s.authed(s.system("sauvegardes", "Sauvegardes")))
	mux.HandleFunc("GET /reglages/journal", func(w http.ResponseWriter, r *http.Request) { // l'ancienne page du journal n'existe plus
		http.Redirect(w, r, "/activite", http.StatusMovedPermanently)
	})
	mux.HandleFunc("POST /reglages/taches", s.authed(s.taskSave))
	mux.HandleFunc("POST /systeme/tache", s.authed(s.runTask))
	mux.HandleFunc("POST /systeme/sauvegarde", s.authed(s.backupNow))
	mux.HandleFunc("POST /systeme/restaurer", s.authed(s.restoreBackup))
	mux.HandleFunc("GET /media/{id}/fichiers", s.authed(s.filesPage))
	mux.HandleFunc("GET /media/{id}/saison/{n}", s.authed(s.mediaSeason))
	mux.HandleFunc("POST /media/{id}/fichier/supprimer", s.authed(s.fileDelete))
	mux.HandleFunc("POST /media/{id}/deplacer", s.authed(s.mediaMove))
	mux.HandleFunc("GET /reglages/indexeurs", s.authed(s.indexersPage))
	mux.HandleFunc("POST /reglages/indexeurs", s.authed(s.indexerSave))
	mux.HandleFunc("POST /reglages/indexeurs/ajouter", s.authed(s.indexerAdd))
	mux.HandleFunc("POST /reglages/indexeurs/test", s.authed(s.indexerTest))
	mux.HandleFunc("POST /reglages/indexeurs/supprimer", s.authed(s.indexerDelete))
	mux.HandleFunc("POST /reglages/recherche-auto", s.authed(s.autoSearchSave))
	mux.HandleFunc("POST /reglages/disque", s.authed(s.diskReserveSave))
	mux.HandleFunc("GET /ajouter", s.authed(s.addPage))
	mux.HandleFunc("POST /ajouter", s.authed(s.addSubmit))
	mux.HandleFunc("GET /media/{id}/recherche", s.authed(s.interactive))
	mux.HandleFunc("POST /media/{id}/recherche/telecharger", s.authed(s.grabResult))
	mux.HandleFunc("POST /media/{id}/recherche/auto", s.authed(s.autoSearch))
	mux.HandleFunc("POST /media/{id}/suivi", s.authed(s.mediaMonitor))
	mux.HandleFunc("POST /media/{id}/profil", s.authed(s.mediaProfile))
	mux.HandleFunc("POST /media/{id}/supprimer", s.authed(s.mediaDelete))
	mux.HandleFunc("GET /sante", s.authed(s.health))
	mux.HandleFunc("POST /sante/notification-test", s.authed(s.notifyTest))
	mux.HandleFunc("GET /notifications", s.authed(s.notifications))
	mux.HandleFunc("POST /notifications/evenement", s.authed(s.notificationsEvent))
	mux.HandleFunc("POST /notifications/general", s.authed(s.notificationsGeneral))
	return s.middleware(mux)
}

type statusWriter struct {
	http.ResponseWriter
	code int
}

func (w *statusWriter) WriteHeader(c int) { w.code = c; w.ResponseWriter.WriteHeader(c) }

// Flush laisse passer l'envoi immédiat demandé par un gestionnaire (réponses diffusées).
func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *Server) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		h.Set("Cache-Control", "no-store")
		t := time.Now()
		var gw *gzipWriter
		out := w
		if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") && !strings.HasPrefix(r.URL.Path, "/static/") {
			gw = &gzipWriter{ResponseWriter: w, start: t}
			out = gw
		}
		sw := &statusWriter{ResponseWriter: out, code: 200}
		defer func() {
			if gw != nil {
				gw.close()
			}
			if d := time.Since(t); d > 500*time.Millisecond {
				// Information de diagnostic, pas un avertissement : une recherche chez les indexeurs dure plusieurs secondes.
				s.Log.Info("requête lente", "method", r.Method, "path", r.URL.Path, "ms", d.Milliseconds())
			}
			if rec := recover(); rec != nil {
				s.Log.Error("panique HTTP", "path", r.URL.Path, "err", rec)
				http.Error(sw, "erreur interne", http.StatusInternalServerError)
			}
			s.Log.Debug("requête", "method", r.Method, "path", r.URL.Path, "status", sw.code, "ms", time.Since(t).Milliseconds())
		}()
		// délai maximal d'une requête : 120 s (les actions longues passent par la file de tâches)
		ctx, cancel := context.WithTimeout(r.Context(), 120*time.Second)
		defer cancel()
		next.ServeHTTP(sw, r.WithContext(ctx))
	})
}

// authed protège un handler : session valide requise, et jeton CSRF vérifié pour toute méthode non sûre.
func (s *Server) authed(next func(http.ResponseWriter, *http.Request, *store.Session)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// la session d'abord : un compte limité le reste, même depuis un réseau dispensé de connexion
		var sess *store.Session
		if c, err := r.Cookie(sessionCookie); err == nil {
			sess, _ = s.Store.SessionByID(c.Value)
		}
		if sess == nil {
			if !s.bypass(r) {
				http.Redirect(w, r, "/login", http.StatusSeeOther)
				return
			}
			sess = &store.Session{UserName: "réseau local", CSRF: s.localCSRF}
		}
		if sess.Role != "" && sess.Role != store.RoleAdmin {
			pattern := r.Pattern
			if !memberRoutes[pattern] {
				http.Error(w, "Réservé aux administrateurs", http.StatusForbidden)
				return
			}
			w = readOnly{w}
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
			if err := r.ParseForm(); err != nil || !auth.Equal(r.PostFormValue("csrf"), sess.CSRF) {
				http.Error(w, "jeton CSRF invalide", http.StatusForbidden)
				return
			}
		}
		next(w, r, sess)
	}
}

func (s *Server) render(w http.ResponseWriter, page string, code int, v view) {
	v.Page = page
	_, v.Lecture = w.(readOnly)
	v.Version = s.Version
	if v.Crumbs == nil {
		v.Crumbs = defaultCrumbs(page, v.Title)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(code)
	name := "base"
	if v.Fragment {
		name = "fragment"
	}
	if err := s.tpl[page].ExecuteTemplate(w, name, v); err != nil {
		s.renderError(page, err)
	}
}

// build identifie l'interface servie (version et empreinte des feuilles de style et du script). Une page déjà ouverte,
// par exemple l'application installée sur l'écran d'accueil d'un iPhone, le compare à /healthz et se recharge s'il a changé.
func (s *Server) build() string {
	return fingerprint([]byte(s.Version + s.assets.url["css/app.css"] + s.assets.url["js/app.js"]))
}

func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	w.Header().Set("Content-Type", "application/json")
	if err := s.Store.DB.PingContext(ctx); err != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		json.NewEncoder(w).Encode(map[string]string{"status": "erreur", "version": s.Version})
		return
	}
	json.NewEncoder(w).Encode(map[string]string{"status": "ok", "version": s.Version, "build": s.build()})
}

// clientIP : l'adresse du visiteur. Derrière un proxy de confiance (trusted_proxies), celle qu'il annonce dans X-Real-IP.
func (s *Server) clientIP(r *http.Request) string {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		h = r.RemoteAddr
	}
	if within(s.proxies, h) {
		if ip := net.ParseIP(strings.TrimSpace(r.Header.Get("X-Real-IP"))); ip != nil {
			return ip.String()
		}
	}
	return h
}

func (s *Server) setCookie(w http.ResponseWriter, name, value, path string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: name, Value: value, Path: path, MaxAge: maxAge,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.Cfg.SecureCookies,
	})
}

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		if _, err := s.Store.SessionByID(c.Value); err == nil {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
	}
	s.showLogin(w, "", http.StatusOK)
}

func (s *Server) showLogin(w http.ResponseWriter, flash string, code int) {
	tok := auth.Token(16)
	s.setCookie(w, loginCookie, tok, "/login", 600)
	s.render(w, "login", code, view{Title: "Connexion", LoginCSRF: tok, Flash: flash})
}

func (s *Server) loginSubmit(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "requête invalide", http.StatusBadRequest)
		return
	}
	c, err := r.Cookie(loginCookie)
	if err != nil || !auth.Equal(c.Value, r.PostFormValue("login_csrf")) {
		http.Error(w, "jeton de connexion invalide", http.StatusForbidden)
		return
	}
	if !s.limiter.Take(ip) {
		http.Error(w, "trop de tentatives, réessaie plus tard", http.StatusTooManyRequests)
		return
	}
	// deux vérifications à la fois : chacune prend 19 Mo, un afflux de demandes épuiserait la mémoire du service
	select {
	case s.verifs <- struct{}{}:
		defer func() { <-s.verifs }()
	case <-r.Context().Done():
		return
	}
	name, pw := strings.TrimSpace(r.PostFormValue("user")), r.PostFormValue("password")
	u, err := s.Store.UserByName(name)
	ok := false
	if err == nil {
		ok = auth.VerifyPassword(pw, u.PasswordHash)
	} else {
		auth.DummyVerify() // même durée qu'un utilisateur existant
	}
	if !ok {
		s.Log.Warn("connexion refusée", "ip", ip)
		s.showLogin(w, "Identifiants invalides.", http.StatusUnauthorized)
		return
	}
	s.limiter.Reset(ip)
	id, csrf := auth.Token(32), auth.Token(16)
	ttl, maxAge := shortTTL, 0 // maxAge 0 : le cookie disparaît à la fermeture du navigateur
	if r.PostFormValue("remember") == "1" {
		ttl, maxAge = sessionTTL, int(sessionTTL.Seconds())
	}
	if err := s.Store.CreateSession(id, csrf, u.ID, ttl); err != nil {
		s.Log.Error("création de session", "err", err)
		http.Error(w, "erreur interne", http.StatusInternalServerError)
		return
	}
	s.setCookie(w, sessionCookie, id, "/", maxAge)
	s.setCookie(w, loginCookie, "", "/login", -1)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	s.Store.DeleteSession(sess.ID)
	s.setCookie(w, sessionCookie, "", "/", -1)
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func rssMB() float64 {
	if b, err := os.ReadFile("/proc/self/status"); err == nil {
		for _, l := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(l, "VmRSS:") {
				f := strings.Fields(l)
				if len(f) >= 2 {
					if kb, err := strconv.ParseFloat(f[1], 64); err == nil {
						return kb / 1024
					}
				}
			}
		}
	}
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return float64(m.Sys) / (1 << 20)
}

func (s *Server) health(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	v := view{Title: "Santé", User: sess.UserName, CSRF: sess.CSRF}
	add := func(name, status, class, detail string) {
		v.Checks = append(v.Checks, check{name, status, class, detail})
	}

	if err := s.Store.DB.Ping(); err != nil {
		add("Base de données", "Erreur", "err", err.Error())
	} else {
		ver, _ := s.Store.SchemaVersion()
		size := ""
		if fi, err := os.Stat(s.Store.Path); err == nil {
			size = fmt.Sprintf(", %.1f Mo", float64(fi.Size())/(1<<20))
		}
		add("Base de données", "OK", "ok", fmt.Sprintf("schéma v%d%s", ver, size))
	}
	add("Mémoire", "OK", "ok", fmt.Sprintf("%.0f Mo (objectif < 100 Mo)", rssMB()))
	add("Version / démarrage", "OK", "ok", fmt.Sprintf("%s, actif depuis %s", s.Version, duree(time.Since(s.start))))

	if path, at := backup.Latest(s.Cfg.Backup.Dir); path == "" {
		add("Sauvegarde", "Aucune", "warn", "aucune sauvegarde dans "+s.Cfg.Backup.Dir)
	} else if age := time.Since(at); age > 36*time.Hour {
		add("Sauvegarde", "Ancienne", "warn", fmt.Sprintf("dernière il y a %s", duree(age)))
	} else {
		add("Sauvegarde", "OK", "ok", fmt.Sprintf("dernière il y a %s", duree(age)))
	}

	if s.Notify.Enabled() {
		add("Notifications Discord", "Configurées", "ok", "webhook défini")
		v.CanNotify = true
	} else {
		add("Notifications Discord", "Non configurées", "warn", "ajouter l'adresse du webhook dans la configuration du serveur")
	}

	s.extraChecks(r.Context(), add)

	switch r.URL.Query().Get("n") {
	case "ok":
		v.Flash = "Notification de test envoyée."
	case "ko":
		v.Flash = "Échec de l'envoi de la notification de test (voir les journaux)."
	}
	s.render(w, "health", http.StatusOK, v)
}

func (s *Server) notifyTest(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	res := "ok"
	if err := s.Notify.Send(ctx, "mediahub : notification de test ("+s.Version+")"); err != nil {
		s.Log.Warn("notification de test", "err", err)
		res = "ko"
	}
	http.Redirect(w, r, "/sante?n="+res, http.StatusSeeOther)
}

// notFound : adresse inconnue, avec l'habillage et un retour.
func (s *Server) notFound(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	s.render(w, "introuvable", http.StatusNotFound, view{Title: "Page introuvable", User: sess.UserName, CSRF: sess.CSRF})
}

// renderError : un navigateur parti avant la fin de la réponse n'est pas une erreur.
func (s *Server) renderError(page string, err error) {
	if errors.Is(err, syscall.EPIPE) || errors.Is(err, syscall.ECONNRESET) {
		s.Log.Debug("rendu interrompu", "page", page)
		return
	}
	s.Log.Error("rendu", "page", page, "err", err)
}
