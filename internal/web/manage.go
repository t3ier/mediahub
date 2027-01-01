package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"mediahub/internal/addmedia"
	"mediahub/internal/backup"
	"mediahub/internal/cfgedit"
	"mediahub/internal/decision"
	"mediahub/internal/fr"
	"mediahub/internal/grab"
	"mediahub/internal/jobs"
	"mediahub/internal/rename"
	"mediahub/internal/renumber"
	"mediahub/internal/search"
	"mediahub/internal/store"
	"mediahub/internal/tmdb"
)

// Searcher : recherche et téléchargement manuels (implémenté par jobs.Runner).
type Searcher interface {
	Search(ctx context.Context, t search.Target) ([]search.Result, []error)
	SearchStream(ctx context.Context, t search.Target, emit func([]search.Result, error))
	Order(results []search.Result) []string // les acceptées, dans l'ordre où le moteur les choisirait
	Grab(ctx context.Context, r search.Result) error
	AutoSearch(ctx context.Context, t search.Target) (found, grabbed int, errs []error)
	SearchMissing(ctx context.Context, limit int, pause time.Duration) (searched, grabbed int, err error)
	CheckUpdate(ctx context.Context) error
}

// frag : la page est demandée pour être affichée dans une fenêtre (contenu seul).
func frag(r *http.Request) bool { return r.URL.Query().Get("fragment") == "1" }

// toolBack : retour à la fiche du média après une action lancée depuis une fenêtre. reopen rouvre la fenêtre de l'outil
// (par exemple après une erreur de saisie) ; vide, la fiche s'affiche seule avec le message.
func toolBack(w http.ResponseWriter, r *http.Request, id int64, reopen, msg string) {
	to := fmt.Sprintf("/media/%d", id)
	if reopen != "" {
		to += "?ouvre=" + url.QueryEscape(fmt.Sprintf("/media/%d/%s", id, reopen))
	}
	redirectMsg(w, r, to, msg)
}

// searchStarted : une recherche en arrière-plan ne se voit pas sur la page d'où elle part.
const searchStarted = "Recherche lancée. Les résultats arriveront dans Activité."

// redirectMsg renvoie vers une page avec un message : une erreur, ou un résultat qui ne se voit pas à l'écran (sinon vide).
func redirectMsg(w http.ResponseWriter, r *http.Request, to, msg string) {
	if msg == "" { // le résultat se voit à l'écran : rien à dire de plus
		http.Redirect(w, r, to, http.StatusSeeOther)
		return
	}
	sep := "?"
	if strings.Contains(to, "?") {
		sep = "&"
	}
	http.Redirect(w, r, to+sep+"m="+url.QueryEscape(msg), http.StatusSeeOther)
}

// ---------- ajout ----------

type addData struct {
	Kind, Q  string
	Hits     []tmdb.Hit
	Exists   map[int]int64
	Profiles []addmedia.Profile
	Roots    []string
	NoKey    bool
	Err      string
	Fiche    *ficheAjout // fiche d'un titre absent de la bibliothèque

	// réglages d'un média suivi : mêmes champs, avec ses valeurs
	Edit              bool
	Numerotation      string // série : choix propre, avant celui du dossier (renumber.Choice)
	ProfileID         int
	Root, Type, Dispo string
}

type ficheAjout struct {
	tmdb.Details
	Extrait string
}

func (s *Server) tmdbClient() *tmdb.Client {
	key, err := s.Cfg.TMDBKey()
	if err != nil || key == "" {
		return nil
	}
	return tmdb.New(key)
}

func (s *Server) addPage(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	kind := r.URL.Query().Get("type")
	if kind != "movie" {
		kind = "series"
	}
	d := addData{Kind: kind, Q: strings.TrimSpace(r.URL.Query().Get("q")), Exists: map[int]int64{},
		Profiles: addmedia.Profiles(s.Store.DB, kind), Roots: addmedia.RootsFor(s.Store.DB, kind)}
	title := "Ajouter"
	var crumbs []crumb
	c := s.tmdbClient()
	if c == nil {
		d.NoKey = true
	} else if id, _ := strconv.Atoi(r.URL.Query().Get("tmdb")); id > 0 {
		var have int64
		if s.Store.DB.QueryRow(`SELECT id FROM media WHERE kind=? AND tmdb_id=?`, kind, id).Scan(&have) == nil {
			http.Redirect(w, r, fmt.Sprintf("/media/%d", have), http.StatusSeeOther)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		det, err := c.Details(ctx, kind, id)
		if err != nil {
			s.Log.Warn("fiche TMDB", "err", err)
			d.Err = "La fiche n'a pas pu être lue sur TMDB. Réessaie dans un instant."
		} else {
			d.Fiche, title = &ficheAjout{*det, extrait(det.Overview, 250)}, det.Title
			if crumbs = []crumb{crumbLibrary, {title, ""}}; d.Q != "" { // ouverte depuis une recherche : le retour y ramène
				crumbs[0] = crumb{"Ajouter", "/ajouter?type=" + kind + "&q=" + url.QueryEscape(d.Q)}
			}
		}
	} else if d.Q != "" {
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		hits, err := c.Search(ctx, kind, d.Q)
		if err != nil {
			s.Log.Warn("recherche TMDB", "err", err)
			d.Err = "La recherche TMDB a échoué. Réessaie dans un instant."
		}
		d.Hits = hits
		for _, h := range hits {
			var id int64
			if s.Store.DB.QueryRow(`SELECT id FROM media WHERE kind=? AND tmdb_id=?`, kind, h.ID).Scan(&id) == nil {
				d.Exists[h.ID] = id
			}
		}
	}
	s.render(w, "ajouter", http.StatusOK, view{Title: title, Crumbs: crumbs, Q: d.Q, User: sess.UserName, CSRF: sess.CSRF, Flash: r.URL.Query().Get("m"), Data: d})
}

func (s *Server) addSubmit(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	kind := r.PostFormValue("type")
	tm, _ := strconv.Atoi(r.PostFormValue("tmdb"))
	prof, _ := strconv.Atoi(r.PostFormValue("profil"))
	c := s.tmdbClient()
	back := "/ajouter?type=" + url.QueryEscape(kind)
	if c == nil || tm <= 0 {
		redirectMsg(w, r, back, "Clé TMDB absente ou identifiant invalide.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	id, err := addmedia.Add(ctx, s.Store.DB, c, kind, tm, addmedia.Options{
		ProfileID: prof, RootFolder: r.PostFormValue("racine"), Monitored: true, Monitor: r.PostFormValue("episodes"),
		SeriesType: r.PostFormValue("serie_type"), MinAvailability: r.PostFormValue("disponibilite"), Now: time.Now()})
	switch {
	case err == addmedia.ErrExists:
		redirectMsg(w, r, back, "Déjà dans la bibliothèque.")
		return
	case err != nil:
		s.Log.Warn("ajout de média", "err", err)
		redirectMsg(w, r, back, "Ajout impossible : "+err.Error())
		return
	}
	s.logHistory(kind, -tm, "added", "", "ajouté depuis TMDB")
	msg := ""
	if r.PostFormValue("recherche") != "" && s.Search != nil {
		if t, ok := s.target(id, 0, nil); ok {
			s.searchLater([]search.Target{t})
			msg = searchStarted
		}
	}
	redirectMsg(w, r, fmt.Sprintf("/media/%d", id), msg)
}

// ---------- cible de recherche ----------

func (s *Server) target(mediaID int64, season int, episodes []int) (search.Target, bool) {
	return search.TargetFor(s.Store.DB, mediaID, season, episodes)
}

func scope(r *http.Request) (int, []int) {
	season, _ := strconv.Atoi(r.FormValue("saison"))
	var eps []int
	if n, err := strconv.Atoi(r.FormValue("episode")); err == nil && n > 0 {
		eps = []int{n}
	}
	return season, eps
}

// ---------- recherche interactive ----------

type resRow struct {
	Detail                                          string
	ID, Title, Indexer, Quality, Size, Seeders, Age string
	Score, SeedN                                    int
	SizeB, AgeS                                     int64
	InfoURL                                         string // page de la release chez l'indexeur
	Approved                                        bool
	Choice                                          bool // celle que le téléchargement automatique prendrait
	Unwanted                                        bool // qualité non cochée dans le profil
	Reasons                                         []string
	Warning                                         string // motifs de rejet réunis (info-bulle)
}
type searchData struct {
	MediaID  int64
	Title    string
	Scope    string
	Season   int
	Episode  int
	Rows     []resRow
	Order    string // identifiants des acceptées dans l'ordre du moteur
	Errors   []string
	Disabled bool
	Back     string
}

func (s *Server) interactive(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	season, eps := scope(r)
	t, ok := s.target(id, season, eps)
	if !ok {
		s.notFound(w, r, sess)
		return
	}
	d := searchData{MediaID: id, Title: t.Title, Season: season, Back: fmt.Sprintf("/media/%d", id)}
	switch {
	case season > 0 && len(eps) == 1:
		d.Scope, d.Episode = fmt.Sprintf("saison %d, épisode %d", season, eps[0]), eps[0]
	case season > 0:
		d.Scope = fmt.Sprintf("saison %d", season)
	case t.Kind == "series" && r.FormValue("saison") == "": // toute la série : intégrales, packs et épisodes de chaque saison
		d.Scope = "série entière"
	}
	t.Packs = t.Kind == "series"                     // les intégrales contiennent aussi la saison
	fragment := r.URL.Query().Get("fragment") == "1" // popup de la fiche : seulement le tableau
	show := func(v view) {
		if fragment {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			if err := s.tpl["recherche"].ExecuteTemplate(w, "resultats", v); err != nil {
				s.renderError("recherche", err)
			}
			return
		}
		s.render(w, "recherche", http.StatusOK, v)
	}
	if s.Search == nil {
		d.Disabled = true
		show(view{Title: "Recherche", User: sess.UserName, CSRF: sess.CSRF, Crumbs: mediaCrumbs(id, t.Title, "Recherche interactive"), Data: d})
		return
	}
	if fragment { // fenêtre de la fiche : les résultats arrivent au fur et à mesure que les indexeurs répondent
		s.interactiveStream(w, r, view{Title: "Recherche interactive", User: sess.UserName, CSRF: sess.CSRF, Data: d}, t)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	var results []search.Result
	var errs []error
	s.Search.SearchStream(ctx, t, func(r []search.Result, err error) { // l'interactive interroge tous les indexeurs
		results = append(results, r...)
		if err != nil {
			errs = append(errs, err)
		}
	})
	for _, e := range errs {
		d.Errors = append(d.Errors, e.Error())
	}
	now := time.Now()
	s.cache.Put(results, now)
	for _, x := range results {
		d.Rows = append(d.Rows, resultRow(x, now))
	}
	// par défaut : les acceptées d'abord, dans l'ordre où le moteur les choisirait ; puis le meilleur score, puis le plus de seeders
	rang := map[string]int{}
	ordre := s.Search.Order(results)
	d.Order = strings.Join(ordre, " ")
	for i, id := range ordre {
		rang[id] = i + 1
	}
	for i := range d.Rows {
		d.Rows[i].Choice = rang[d.Rows[i].ID] == 1
	}
	sort.SliceStable(d.Rows, func(i, j int) bool {
		a, b := d.Rows[i], d.Rows[j]
		if a.Approved != b.Approved {
			return a.Approved
		}
		if ra, rb := rang[a.ID], rang[b.ID]; ra != rb {
			return ra < rb
		}
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		return a.SeedN > b.SeedN
	})
	show(view{Title: "Recherche interactive", User: sess.UserName, CSRF: sess.CSRF, Crumbs: mediaCrumbs(id, t.Title, "Recherche interactive"), Flash: r.URL.Query().Get("m"), Data: d})
}

// resultRow : une release trouvée, prête pour l'affichage.
func resultRow(x search.Result, now time.Time) resRow {
	row := resRow{ID: x.ID, Title: x.Item.Title, InfoURL: x.Item.InfoURL, Indexer: x.Item.Indexer, Quality: x.Res.Quality, Size: humanSize(x.Item.Size), SizeB: x.Item.Size, Score: x.Res.Score + x.Res.Bonus, Approved: x.Res.Approved(), Seeders: "?", SeedN: -1}
	if x.Item.Seeders != nil {
		row.Seeders, row.SeedN = strconv.Itoa(*x.Item.Seeders), *x.Item.Seeders
	}
	if !x.Item.PublishDate.IsZero() {
		row.Age, row.AgeS = fr.Duration(now.Sub(x.Item.PublishDate)), int64(now.Sub(x.Item.PublishDate).Seconds())
	}
	for _, rj := range x.Res.Rejections {
		row.Reasons = append(row.Reasons, fr.Rejection(rj.Message))
		row.Unwanted = row.Unwanted || rj.Code == decision.RejQualityNotWanted
	}
	row.Warning = strings.Join(row.Reasons, "\n")
	detail := x.Res.Detail
	if x.Res.Bonus != 0 {
		detail = append(slices.Clone(detail), fmt.Sprintf("Bonus %s +%d", x.Item.Indexer, x.Res.Bonus))
	}
	row.Detail = strings.Join(detail, "\n")
	return row
}

// lotFin sépare les envois d'une réponse diffusée : la coque du tableau, puis chaque lot de lignes ou d'erreur.
const lotFin = "<!--lot-->"

// interactiveStream répond à la fenêtre de recherche. La coque du tableau part tout de suite, puis chaque indexeur
// ajoute ses lignes dès qu'il a répondu ; le navigateur les trie à l'arrivée.
func (s *Server) interactiveStream(w http.ResponseWriter, r *http.Request, v view, t search.Target) {
	d := v.Data.(searchData)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Accel-Buffering", "no") // un proxy ne doit pas garder la réponse
	tpl := s.tpl["recherche"]
	send := func(name string, data any) {
		if err := tpl.ExecuteTemplate(w, name, data); err != nil {
			s.renderError("recherche", err)
			return
		}
		_, _ = io.WriteString(w, lotFin)
		if f, ok := w.(http.Flusher); ok {
			f.Flush()
		}
	}
	send("coque", v)
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	var tout []search.Result
	s.Search.SearchStream(ctx, t, func(results []search.Result, err error) {
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			send("erreur", err.Error())
		}
		if len(results) == 0 {
			return
		}
		now := time.Now()
		s.cache.Put(results, now)
		lot := searchData{MediaID: d.MediaID}
		for _, x := range results {
			lot.Rows = append(lot.Rows, resultRow(x, now))
		}
		send("lignes", view{CSRF: v.CSRF, Data: lot})
		// l'ordre du moteur porte sur tout ce qui est arrivé : il est renvoyé après chaque lot
		tout = append(tout, results...)
		send("ordre", strings.Join(s.Search.Order(tout), " "))
	})
}

func (s *Server) grabResult(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	id := r.PathValue("id")
	res, ok := s.cache.Get(r.PostFormValue("resultat"), time.Now())
	back := fmt.Sprintf("/media/%s", id)
	if !ok || s.Search == nil {
		redirectMsg(w, r, back, "Résultat expiré : relance la recherche.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	if err := s.Search.Grab(ctx, res); err != nil {
		redirectMsg(w, r, back, "Téléchargement impossible : "+err.Error())
		return
	}
	redirectMsg(w, r, "/activite", "")
}

func (s *Server) autoSearch(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	season, eps := scope(r)
	back := fmt.Sprintf("/media/%d", id)
	t, ok := s.target(id, season, eps)
	dit := func(msg string) {
		if r.Header.Get("X-Requested-With") == "fetch" { // bouton data-fond : la page reste en place et affiche ce texte
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			fmt.Fprint(w, msg)
			return
		}
		redirectMsg(w, r, back, msg)
	}
	if !ok || s.Search == nil {
		dit("Recherche indisponible.")
		return
	}
	if t.Kind == "series" && len(eps) == 0 {
		// saison ou série entière : packs de saison, puis épisode par épisode, puis comparaison. Trop long pour une requête.
		s.searchLater([]search.Target{t}, true)
		dit(searchStarted)
		return
	}
	// La recherche va au bout même si la page est quittée : interrompue, elle perdrait la release trouvée. Deux recherches
	// demandées d'affilée passent l'une après l'autre.
	fini := make(chan string, 1)
	ctx := grab.WithManual(context.WithoutCancel(r.Context()))
	go func() {
		s.oneSearch.Lock()
		defer s.oneSearch.Unlock()
		ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
		defer cancel()
		fini <- s.searchOne(ctx, id, t)
	}()
	select {
	case msg := <-fini:
		dit(msg)
	case <-time.After(searchReply):
		dit("Recherche en cours : le résultat sera dans Activité, onglet Historique.")
	}
}

// searchReply : attente maximale du résultat avant de répondre, sous la limite d'un proxy (souvent 60 secondes).
var searchReply = 40 * time.Second

// searchOne cherche un film ou un épisode et rend le résultat en une phrase.
func (s *Server) searchOne(ctx context.Context, id int64, t search.Target) string {
	start := time.Now().UTC().Format(time.RFC3339)
	found, grabbed, errs := s.Search.AutoSearch(ctx, t)
	msg := fmt.Sprintf("%d release(s) approuvée(s), %d téléchargement(s) lancé(s).", found, grabbed)
	if found == 0 {
		msg = "Aucune release approuvée trouvée."
	}
	if grabbed == 0 {
		// la raison enregistrée par la recherche : la même que « Dernier résultat » dans les manquants
		var why string
		n := 0
		if len(t.Episodes) == 1 {
			n = t.Episodes[0]
		}
		if s.Store.DB.QueryRow(`SELECT message FROM search_result WHERE media_id=? AND season=? AND episode=? AND at>=?`, id, t.Season, n, start).Scan(&why) == nil && why != "" {
			msg = why + "."
		}
	}
	if len(errs) > 0 {
		msg += fmt.Sprintf(" %d indexeur(s) en erreur.", len(errs))
	}
	s.traceSearch(t, start, found, grabbed, errs)
	if len(t.Episodes) == 1 { // plusieurs recherches peuvent se suivre : de quel épisode s'agit-il ?
		msg = fmt.Sprintf("S%02dE%02d : %s", t.Season, t.Episodes[0], msg)
	}
	return msg
}

// traceSearch écrit dans l'historique ce qu'a donné une recherche lancée à la main : une recherche de série tourne en
// arrière-plan, et sans cette ligne son résultat ne se verrait nulle part.
func (s *Server) traceSearch(t search.Target, start string, found, grabbed int, errs []error) {
	title := t.Title
	switch {
	case t.Kind != "series":
	case t.Season > 0 && len(t.Episodes) == 1:
		title += fmt.Sprintf(", S%02dE%02d", t.Season, t.Episodes[0])
	case t.Season > 0:
		title += fmt.Sprintf(", saison %d", t.Season)
	default:
		title += ", série entière"
	}
	detail := fmt.Sprintf("%d release(s) acceptable(s), %d téléchargement(s) lancé(s)", found, grabbed)
	if grabbed == 1 {
		detail = fmt.Sprintf("%d release(s) acceptable(s), 1 téléchargement lancé", found)
	}
	if found == 0 {
		detail = "Aucune release acceptable"
	}
	if grabbed == 0 { // le motif retenu par la recherche elle-même (le plus large d'abord : série, saison, épisode)
		var why string
		if s.Store.DB.QueryRow(`SELECT r.message FROM search_result r JOIN media m ON m.id=r.media_id WHERE m.kind=? AND m.src_id=? AND r.at>=?
			AND (?=0 OR r.message LIKE 'Releases acceptables%aucune%') ORDER BY r.season, r.episode LIMIT 1`, t.Kind, t.SrcID, start, found).Scan(&why) == nil && why != "" {
			detail = why
		}
	}
	if len(errs) > 0 {
		detail += fmt.Sprintf(" ; %d erreur(s) d'indexeur", len(errs))
	}
	s.logHistory(t.Kind, t.SrcID, "search", title, detail)
}

// searchLater lance des recherches automatiques en arrière-plan, l'une après l'autre (jamais deux lots en même temps,
// pour ménager les indexeurs).
func (s *Server) searchLater(targets []search.Target, manual ...bool) {
	go func() {
		s.bgSearch.Lock()
		defer s.bgSearch.Unlock()
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Hour)
		defer cancel()
		if len(manual) > 0 && manual[0] { // demandée sur la fiche du média : reprend aussi une release retirée à la main
			ctx = grab.WithManual(ctx)
		}
		for i, t := range targets {
			if i > 0 {
				select {
				case <-time.After(5 * time.Second):
				case <-ctx.Done():
					return
				}
			}
			start := time.Now().UTC().Format(time.RFC3339)
			found, grabbed, errs := s.Search.AutoSearch(ctx, t)
			s.traceSearch(t, start, found, grabbed, errs)
			s.Log.Info("recherche en arrière-plan", "titre", t.Title, "saison", t.Season, "trouvées", found, "lancées", grabbed, "erreurs", len(errs))
		}
	}()
}

// ---------- modification ----------

func (s *Server) mediaMonitor(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	v := 0
	if r.PostFormValue("suivi") == "1" {
		v = 1
	}
	db := s.Store.DB
	switch {
	case r.PostFormValue("episode") != "":
		season, _ := strconv.Atoi(r.PostFormValue("saison"))
		n, _ := strconv.Atoi(r.PostFormValue("episode"))
		_, _ = db.Exec(`UPDATE episode SET monitored=? WHERE media_id=? AND season=? AND number=?`, v, id, season, n)
	case r.PostFormValue("saison") != "":
		season, _ := strconv.Atoi(r.PostFormValue("saison"))
		_, _ = db.Exec(`UPDATE episode SET monitored=? WHERE media_id=? AND season=?`, v, id, season)
	default: // un film ou une série est toujours surveillé : seuls une saison ou un épisode se règlent
		http.Error(w, "saison ou épisode attendu", http.StatusBadRequest)
		return
	}
	if r.Header.Get("X-Requested-With") == "fetch" { // l'écran se met à jour seul : pas de rechargement
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, fmt.Sprintf("/media/%d", id), http.StatusSeeOther)
}

// mediaSettings enregistre les réglages d'un média : profil, type ou disponibilité, épisodes surveillés, puis dossier racine.
func (s *Server) mediaSettings(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	db, back := s.Store.DB, fmt.Sprintf("/media/%d", id)
	var kind, raw, dir string
	if db.QueryRow(`SELECT kind, raw, path FROM media WHERE id=?`, id).Scan(&kind, &raw, &dir) != nil {
		s.notFound(w, r, sess)
		return
	}
	prof, _ := strconv.Atoi(r.PostFormValue("profil"))
	var n int
	_ = db.QueryRow(`SELECT COUNT(*) FROM quality_profile WHERE app=? AND src_id=?`, appOf(kind), prof).Scan(&n)
	if n == 0 {
		redirectMsg(w, r, back, "Profil inconnu.")
		return
	}
	// le moteur de décision lit ces réglages dans le JSON du média
	set := map[string]any{"qualityProfileId": prof}
	stype, dispo := r.PostFormValue("serie_type"), r.PostFormValue("disponibilite")
	if kind == "series" && slices.Contains([]string{"standard", "anime", "daily"}, stype) {
		set["seriesType"] = stype
		_, _ = db.Exec(`UPDATE media SET series_type=? WHERE id=?`, stype, id)
	}
	if kind == "movie" && slices.Contains([]string{"released", "inCinemas", "announced"}, dispo) {
		set["minimumAvailability"] = dispo
	}
	m := map[string]any{}
	if raw != "" && json.Unmarshal([]byte(raw), &m) != nil {
		redirectMsg(w, r, back, "Réglages non enregistrés : fiche illisible.")
		return
	}
	for k, v := range set {
		m[k] = v
	}
	b, _ := json.Marshal(m)
	if _, err := db.Exec(`UPDATE media SET quality_profile_id=?, raw=? WHERE id=?`, prof, string(b), id); err != nil {
		redirectMsg(w, r, back, "Réglages non enregistrés : "+err.Error())
		return
	}
	if kind == "series" { // vide : la sélection en place est gardée ; les épisodes spéciaux ne sont jamais ajoutés d'office
		on := map[string]string{"all": `season>0`, "future": `season>0 AND (air_date='' OR air_date>?1)`, "none": `0`}[r.PostFormValue("episodes")]
		if on != "" {
			_, _ = db.Exec(`UPDATE episode SET monitored=(`+on+`) WHERE media_id=?2 AND ?1<>''`, time.Now().Format("2006-01-02"), id)
		}
	}
	msg := ""
	if mode, sent := r.PostForm["numerotation"]; kind == "series" && sent && mode[0] != renumber.Choice(db, id) {
		if err := renumber.SetChoice(db, id, mode[0]); err != nil {
			redirectMsg(w, r, back, "Numérotation non enregistrée : "+err.Error())
			return
		}
		msg = "Numérotation enregistrée, appliquée à la prochaine actualisation des épisodes."
		if s.Tasks != nil && s.Tasks(r.Context(), "episodes") == nil {
			msg = "Numérotation enregistrée. Les fichiers sont renommés dans les minutes qui viennent."
		}
	}
	if root := filepath.Clean(r.PostFormValue("racine")); r.PostFormValue("racine") != "" && root != filepath.Dir(filepath.Clean(dir)) {
		if m := s.moveMedia(id, root); m != "" {
			msg = m
		}
	}
	redirectMsg(w, r, back, msg)
}

func appOf(kind string) string {
	if kind == "series" {
		return "sonarr"
	}
	return "radarr"
}

func (s *Server) mediaDelete(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var kind string
	if s.Store.DB.QueryRow(`SELECT kind FROM media WHERE id=?`, id).Scan(&kind) != nil {
		s.notFound(w, r, sess)
		return
	}
	back, done := fmt.Sprintf("/media/%d", id), "/bibliotheque?type="+kind
	if v := r.PostFormValue("retour"); strings.HasPrefix(v, "/stockage?") { // supprimé depuis l'assistant de stockage : on y reste
		back, done = v, v
		// disque débranché depuis l'affichage de la page : ne pas oublier un média dont les fichiers sont toujours là
		if u, err := url.Parse(v); err != nil || !dirExists(u.Query().Get("dossier")) {
			redirectMsg(w, r, back, "Dossier introuvable, rien n'a été supprimé : le disque n'est peut-être pas branché.")
			return
		}
	}
	msg, ok := s.deleteMedia(id, r.PostFormValue("fichiers") == "1")
	if !ok {
		redirectMsg(w, r, back, msg)
		return
	}
	redirectMsg(w, r, done, "")
}

// deleteMedia retire un média de mediahub (et, si demandé, supprime définitivement son dossier). ok=false : le média reste,
// msg dit pourquoi.
func (s *Server) deleteMedia(id int64, files bool) (msg string, ok bool) {
	var kind, title, dir string
	var src int
	if s.Store.DB.QueryRow(`SELECT kind, title, path, src_id FROM media WHERE id=?`, id).Scan(&kind, &title, &dir, &src) != nil {
		return "Média introuvable.", false
	}
	var active int
	_ = s.Store.DB.QueryRow(`SELECT COUNT(*) FROM download WHERE kind=? AND media_src_id=? AND state IN ('grabbed','downloading','completed','quarantine')`, kind, src).Scan(&active)
	if active > 0 {
		return "Un téléchargement est en cours : retire-le d'abord (page Activité).", false
	}
	msg = "Retiré de mediahub (fichiers conservés)."
	if files {
		if !s.canDelete() {
			return "Suppression des fichiers indisponible : automatisation non configurée.", false
		}
		if _, err := os.Stat(dir); err == nil {
			if !s.ownFolder(id, dir) {
				return "Ce dossier contient un dossier racine ou un autre média : rien n'a été supprimé.", false
			}
			if err := os.RemoveAll(dir); err != nil {
				return "Suppression du dossier incomplète, le média reste dans mediahub : " + err.Error(), false
			}
			s.usage.forget()
			msg = "Retiré de mediahub ; le dossier est supprimé définitivement."
		} else {
			msg = "Retiré de mediahub (le dossier n'existait pas sur le disque)."
		}
	}
	_, _ = s.Store.DB.Exec(`DELETE FROM media WHERE id=?`, id)
	renumber.Forget(s.Store.DB, id)
	// l'affiche du média supprimé quitte le cache tout de suite
	go func() { _, _ = s.Imgs.Purge(s.Store.DB, 0) }()
	s.logHistory(kind, src, "media_deleted", title, msg)
	return msg, true
}

// ownFolder : dir peut être effacé sans rien emporter d'autre, c'est-à-dire qu'il n'est ni ne contient un dossier
// racine ou le dossier d'un autre média.
func (s *Server) ownFolder(id int64, dir string) bool {
	d := filepath.Clean(dir)
	if !filepath.IsAbs(d) || filepath.Dir(d) == d {
		return false
	}
	others := addmedia.Roots(s.Store.DB)
	rows, err := s.Store.DB.Query(`SELECT root_folder FROM media UNION SELECT path FROM media WHERE id<>?`, id)
	if err != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var p string
		if rows.Scan(&p) != nil {
			return false
		}
		others = append(others, p)
	}
	for _, p := range others {
		if p == "" {
			continue
		}
		if rel, err := filepath.Rel(d, filepath.Clean(p)); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return false
		}
	}
	return rows.Err() == nil
}

// libraryBulk applique une action à la sélection de la bibliothèque : rechercher
// (recherche automatique en arrière-plan : meilleur score pour chaque film ou épisode), supprimer.
func (s *Server) libraryBulk(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	back := r.PostFormValue("retour")
	if !strings.HasPrefix(back, "/bibliotheque") {
		back = "/bibliotheque"
	}
	var ids []int64
	for _, v := range r.PostForm["id"] {
		if id, err := strconv.ParseInt(v, 10, 64); err == nil {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		redirectMsg(w, r, back, "Aucun élément sélectionné.")
		return
	}
	switch r.PostFormValue("action") {
	case "rechercher":
		if s.Search == nil {
			redirectMsg(w, r, back, "Recherche indisponible.")
			return
		}
		var targets []search.Target
		for _, id := range ids {
			if t, ok := s.target(id, 0, nil); ok {
				targets = append(targets, t)
			}
		}
		if len(targets) == 0 {
			redirectMsg(w, r, back, "Aucun élément de la sélection n'est géré par mediahub : rien à rechercher.")
			return
		}
		s.searchLater(targets)
		msg := searchStarted
		if n := len(ids) - len(targets); n > 0 {
			msg += fmt.Sprintf(" %d élément(s) ignoré(s), non gérés par mediahub.", n)
		}
		redirectMsg(w, r, back, msg)
	case "supprimer":
		done, last := 0, ""
		for _, id := range ids {
			msg, ok := s.deleteMedia(id, r.PostFormValue("fichiers") == "1")
			if ok {
				done++
			} else {
				last = msg
			}
		}
		msg := ""
		if n := len(ids) - done; n > 0 {
			msg = fmt.Sprintf("Non supprimé : %d. %s", n, last)
		}
		redirectMsg(w, r, back, msg)
	default:
		redirectMsg(w, r, back, "Action inconnue.")
	}
}

// searchMissing lance en arrière-plan la recherche de tous les manquants, un film ou une saison toutes les 5 secondes.
func (s *Server) searchMissing(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	if s.Search == nil {
		backToMissing(w, r, "Recherche indisponible.")
		return
	}
	if s.missingProgress() != "" {
		backToMissing(w, r, "Une recherche des manquants est déjà en cours.")
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Hour)
		defer cancel()
		n, g, err := s.Search.SearchMissing(ctx, math.MaxInt32, 5*time.Second)
		s.Log.Info("recherche des manquants", "cibles", n, "téléchargements", g, "err", err)
	}()
	backToMissing(w, r, searchStarted)
}

// missingProgress : « 12 / 160 » pendant une recherche des manquants, sinon vide. Un avancement qui n'a pas bougé depuis
// un quart d'heure vient d'un service redémarré : il est ignoré.
func (s *Server) missingProgress() string {
	v, _, _ := s.Store.Setting(jobs.MissingProgressKey)
	var fait, total int
	var at int64
	if n, _ := fmt.Sscanf(v, "%d/%d/%d", &fait, &total, &at); n != 3 || time.Since(time.Unix(at, 0)) > 15*time.Minute {
		return ""
	}
	return fmt.Sprintf("%d / %d (films et saisons)", fait, total) // une saison se cherche d'un bloc, épisodes compris
}

// ---------- renommage ----------

// renameGroup : les fichiers d'un même dossier (une saison). Le dossier est dit une fois, les lignes ne montrent que
// le nom du fichier.
type renameGroup struct {
	Old, New string // dossier actuel et dossier d'arrivée, relatifs au dossier du média ("" : le dossier du média)
	Files    []rename.Move
}

func renameGroups(moves []rename.Move) []renameGroup {
	dir := func(p string) string {
		if d := path.Dir(p); d != "." {
			return d
		}
		return ""
	}
	var out []renameGroup
	idx := map[[2]string]int{}
	for _, m := range moves {
		k := [2]string{dir(m.Old), dir(m.New)}
		if m.New == "" {
			k[1] = k[0]
		}
		i, ok := idx[k]
		if !ok {
			i = len(out)
			idx[k] = i
			out = append(out, renameGroup{Old: k[0], New: k[1]})
		}
		m.Old = path.Base(m.Old)
		if m.New != "" {
			m.New = path.Base(m.New)
		}
		out[i].Files = append(out[i].Files, m)
	}
	return out
}

func (s *Server) renameApply(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	n, errs := rename.Apply(s.Store.DB, id)
	var kind, title string
	_ = s.Store.DB.QueryRow(`SELECT kind, title FROM media WHERE id=?`, id).Scan(&kind, &title)
	s.logHistory(kind, 0, "renamed", title, fmt.Sprintf("%d fichier(s) renommé(s), %d erreur(s)", n, len(errs)))
	for _, e := range errs {
		s.Log.Warn("renommage", "err", e)
	}
	msg := fmt.Sprintf("%d fichier(s) renommé(s).", n)
	if len(errs) > 0 {
		msg += fmt.Sprintf(" %d erreur(s), voir les journaux.", len(errs))
	}
	toolBack(w, r, id, "fichiers", msg)
}

// ---------- import manuel ----------

type importEntry struct {
	Path, Name, Size, When string
	Dir                    bool
}
type importData struct {
	MediaID int64
	Title   string
	Entries []importEntry
	Roots   []string
	Enabled bool
}

func (s *Server) importRoots() []string {
	var out []string
	for _, r := range s.Cfg.Automation.ImportRoots {
		if p, err := filepath.EvalSymlinks(r); err == nil {
			out = append(out, filepath.Clean(p))
		}
	}
	return out
}

// insideRoots : le chemin (symlinks résolus) est strictement sous un des dossiers d'import.
func (s *Server) insideRoots(p string) (string, bool) {
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", false
	}
	real = filepath.Clean(real)
	for _, r := range s.importRoots() {
		if real != r && strings.HasPrefix(real, r+string(filepath.Separator)) {
			return real, true
		}
	}
	return "", false
}

func (s *Server) importPage(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	var title string
	if s.Store.DB.QueryRow(`SELECT title FROM media WHERE id=?`, id).Scan(&title) != nil {
		s.notFound(w, r, sess)
		return
	}
	d := importData{MediaID: id, Title: title, Roots: s.Cfg.Automation.ImportRoots}
	d.Enabled = s.Auto != nil && s.Auto() != nil && s.Auto().ImportMode == "live"
	type ent struct {
		e importEntry
		t time.Time
	}
	var list []ent
	for _, root := range s.importRoots() {
		des, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, de := range des {
			info, err := de.Info()
			if err != nil || strings.HasPrefix(de.Name(), ".") {
				continue
			}
			e := importEntry{Path: filepath.Join(root, de.Name()), Name: de.Name(), Dir: de.IsDir(), When: fr.Short(info.ModTime())}
			if !de.IsDir() {
				e.Size = humanSize(info.Size())
			}
			list = append(list, ent{e, info.ModTime()})
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].t.After(list[j].t) })
	for i, x := range list {
		if i >= 100 {
			break
		}
		d.Entries = append(d.Entries, x.e)
	}
	s.render(w, "importer", http.StatusOK, view{Title: "Import manuel", Fragment: frag(r), User: sess.UserName, CSRF: sess.CSRF, Crumbs: mediaCrumbs(d.MediaID, d.Title, "Import manuel"), Flash: r.URL.Query().Get("m"), Data: d})
}

func (s *Server) importRun(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	back := fmt.Sprintf("/media/%d?ouvre=%s", id, url.QueryEscape(fmt.Sprintf("/media/%d/importer", id)))
	var kind string
	var src int
	if s.Store.DB.QueryRow(`SELECT kind, src_id FROM media WHERE id=?`, id).Scan(&kind, &src) != nil {
		s.notFound(w, r, sess)
		return
	}
	real, ok := s.insideRoots(r.PostFormValue("chemin"))
	if !ok {
		redirectMsg(w, r, back, "Chemin refusé : il doit être dans un dossier de téléchargement configuré.")
		return
	}
	var svc *grab.Service
	if s.Auto != nil {
		svc = s.Auto()
	}
	if svc == nil {
		redirectMsg(w, r, back, "Automatisation non configurée.")
		return
	}
	state, detail, err := svc.ManualImport(r.Context(), kind, src, real, time.Now())
	switch {
	case err != nil:
		redirectMsg(w, r, back, "Import impossible : "+err.Error())
	case state == "imported":
		redirectMsg(w, r, fmt.Sprintf("/media/%d", id), "Importé : "+detail)
	default:
		redirectMsg(w, r, back, "Import non fait ("+label(stateLabels, state)+") : "+detail)
	}
}

// ---------- dossiers racines ----------

type rootRow struct {
	Path    string
	Used    int
	Missing bool
	Slug    string
	TVDB    bool // saisons comme à la diffusion ; sinon numérotation de TMDB
}
type rootsData struct {
	Storage []storageGroup
	Roots   []rootRow
}

func (s *Server) roots(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	d := rootsData{Storage: s.storageGroups(r.Context())}
	for i, p := range addmedia.Roots(s.Store.DB) {
		row := rootRow{Path: p, Used: cfgedit.RootUsage(s.Store.DB, p), Slug: strconv.Itoa(i), TVDB: renumber.Mode(s.Store.DB, p) == renumber.TVDB}
		if _, err := os.Stat(p); err != nil {
			row.Missing = true
		}
		d.Roots = append(d.Roots, row)
	}
	s.render(w, "dossiers", http.StatusOK, view{Title: "Dossiers racines", User: sess.UserName, CSRF: sess.CSRF, Flash: r.URL.Query().Get("m"), Data: d})
}

// rootCheck : le dossier doit exister sur le serveur (mediahub ne crée jamais un dossier racine tout seul).
func rootCheck(p string) error {
	fi, err := os.Stat(p)
	if err != nil {
		return fmt.Errorf("le dossier %s n'existe pas sur le serveur (ou n'est pas monté) : crée-le d'abord", p)
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s n'est pas un dossier", p)
	}
	return nil
}

func (s *Server) rootAdd(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	p := strings.TrimSpace(r.PostFormValue("chemin"))
	if err := rootCheck(p); err != nil {
		redirectMsg(w, r, "/dossiers", "Non ajouté : "+err.Error())
		return
	}
	err := s.mutate("dossier racine ajouté : "+p, func() error {
		clean, e := cfgedit.AddRoot(s.Store.DB, p)
		if format := r.PostFormValue("numerotation"); e == nil && format != "" {
			e = renumber.SetMode(s.Store.DB, clean, format)
		}
		return e
	})
	if err != nil {
		redirectMsg(w, r, "/dossiers", "Non ajouté : "+err.Error())
		return
	}
	redirectMsg(w, r, "/dossiers", "")
}

func (s *Server) rootUpdate(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	old, p := r.PostFormValue("ancien"), strings.TrimSpace(r.PostFormValue("chemin"))
	if err := rootCheck(p); err != nil {
		redirectMsg(w, r, "/dossiers", "Non modifié : "+err.Error())
		return
	}
	if format := r.PostFormValue("numerotation"); format != "" && slices.Contains(addmedia.Roots(s.Store.DB), old) {
		change := format != renumber.Mode(s.Store.DB, old)
		if err := s.mutate("numérotation du dossier "+old+" : "+format, func() error { return renumber.SetMode(s.Store.DB, old, format) }); err != nil {
			redirectMsg(w, r, "/dossiers", "Non modifié : "+err.Error())
			return
		}
		if p == old && !change && format == renumber.TMDB {
			redirectMsg(w, r, "/dossiers", "")
			return
		}
		if p == old {
			msg := "Format enregistré. Les séries du dossier sont vérifiées et leurs fichiers renommés dans les minutes qui viennent."
			if s.Tasks == nil {
				msg = "Format enregistré. Les séries seront converties à la prochaine actualisation des épisodes."
			} else if err := s.Tasks(r.Context(), "episodes"); err != nil {
				msg = "Format enregistré, mais la conversion n'a pas démarré : " + err.Error()
			}
			redirectMsg(w, r, "/dossiers", msg)
			return
		}
	}
	var n int
	err := s.mutate("dossier racine modifié : "+old+" → "+p, func() (e error) {
		var clean string
		if clean, n, e = cfgedit.UpdateRoot(s.Store.DB, old, p); e == nil {
			e = renumber.MoveMode(s.Store.DB, old, clean)
		}
		return
	})
	if err != nil {
		redirectMsg(w, r, "/dossiers", "Non modifié : "+err.Error())
		return
	}
	redirectMsg(w, r, "/dossiers", fmt.Sprintf("Dossier racine modifié. %d média(s) suivent le nouveau chemin ; aucun fichier n'a été déplacé.", n))
}

func (s *Server) rootDelete(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	p := r.PostFormValue("chemin")
	if err := s.mutate("dossier racine retiré : "+p, func() error { return cfgedit.DeleteRoot(s.Store.DB, p) }); err != nil {
		redirectMsg(w, r, "/dossiers", "Non supprimé : "+err.Error())
		return
	}
	redirectMsg(w, r, "/dossiers", "")
}

// ---------- système : tâches, sauvegardes, journaux ----------

type taskRow struct {
	Key, Label, Every, Last, Detail string
	Next                            string // prochain passage
	Minutes                         int    // 0 : à heures précises
	Rates                           []taskRate
	Days                            []taskDay
	Times                           []string // champs d'heure, vides compris
	From, To                        string
	OK, Ran, Enabled, Locked        bool
	Running, Waiting                bool // en cours ; lancée à la main, en attente de son tour
	Done, Total                     int
}
type taskRate struct {
	Minutes int
	Label   string
}
type taskDay struct {
	N       int
	Label   string
	Checked bool
}
type backupRow struct{ Name, At, Size string }
type systemData struct {
	Tasks   []taskRow
	Backups []backupRow
}

// system : une des trois pages d'entretien (tâches, sauvegardes, journal), toutes rangées dans les réglages.
func (s *Server) system(page, title string) func(http.ResponseWriter, *http.Request, *store.Session) {
	return func(w http.ResponseWriter, r *http.Request, sess *store.Session) {
		s.systemRender(w, r, sess, page, title)
	}
}

func (s *Server) systemRender(w http.ResponseWriter, r *http.Request, sess *store.Session, page, title string) {
	d := systemData{}
	jobsList, _ := s.Store.Jobs()
	byName := map[string]store.JobRun{}
	for _, j := range jobsList {
		byName[j.Name] = j
	}
	for _, t := range jobs.Tasks {
		st := jobs.LoadTask(s.Store, s.Cfg, t.Key)
		row := taskRow{Key: t.Key, Label: t.Label, Every: jobs.Every(st), Enabled: st.Enabled, Minutes: st.Every}
		row.schedule(st)
		if n := st.Next(jobs.LastRun(s.Store, t.Key), time.Now()); !n.IsZero() && (t.Key != "downloads" || st.Every == 0) { // le suivi garde son passage en mémoire
			row.Next = fr.Short(n)
		}
		// avancement « faites/total/heure » (total 0 : inconnu), vide quand la tâche ne tourne pas
		if v, ok, _ := s.Store.Setting(t.Key + ".progress"); ok {
			var done, total int
			var at int64
			if n, _ := fmt.Sscanf(v, "%d/%d/%d", &done, &total, &at); n == 3 {
				row.Running, row.Done, row.Total = true, done, total
			}
		}
		w, _, _ := s.Store.Setting(jobs.WaitingKey(t.Key))
		row.Waiting = w != "" && !row.Running
		if t.Key == "feeds" && !s.Cfg.Feeds.Enabled {
			row.Every, row.Locked = "désactivée dans la configuration du serveur", true
		}
		if t.Key == "update" && s.Cfg.Update.Repo == "" {
			row.Every, row.Locked = "désactivée : aucun dépôt GitHub configuré", true
		}
		if (t.Key == "missing" || strings.HasPrefix(t.Key, "upgrades-")) && !jobs.AutoSearchOn(s.Store) {
			row.Every, row.Locked = "désactivée dans les Réglages (recherche automatique)", true
		}
		if j, ok := byName[t.Job]; ok {
			row.Ran, row.OK, row.Detail = true, j.OK, abrege(j.Detail)
			row.Last = fr.DateTime(j.At)
		}
		if row.Locked {
			row.Next = ""
		}
		d.Tasks = append(d.Tasks, row)
	}
	sort.SliceStable(d.Tasks, func(i, j int) bool { return d.Tasks[i].Label < d.Tasks[j].Label })
	_ = backup.Prune(s.Cfg.Backup.Dir) // jamais plus de 7 sauvegardes
	for _, b := range backup.List(s.Cfg.Backup.Dir) {
		d.Backups = append(d.Backups, backupRow{b.Name, fr.DateTime(b.At), humanSize(b.Size)})
	}
	s.render(w, page, http.StatusOK, view{Title: title, User: sess.UserName, CSRF: sess.CSRF, Flash: r.URL.Query().Get("m"), Data: d})
}

// schedule prépare les champs de planification de la fenêtre « Modifier ».
func (row *taskRow) schedule(st jobs.TaskState) {
	rates := []int{1, 2, 5, 10, 15, 20, 30, 45, 60, 120, 180, 240, 360, 720}
	if st.Every > 0 && !slices.Contains(rates, st.Every) { // réglée autrement (fichier de configuration)
		rates = append(rates, st.Every)
		slices.Sort(rates)
	}
	for _, m := range rates {
		if m >= jobs.MinEvery(row.Key) {
			row.Rates = append(row.Rates, taskRate{m, jobs.EveryLabel(m)})
		}
	}
	for i, d := range jobs.Days {
		row.Days = append(row.Days, taskDay{i + 1, d, st.HasDay(i + 1)})
	}
	for _, m := range st.Times {
		row.Times = append(row.Times, jobs.Clock(m))
	}
	for len(row.Times) < jobs.MaxTimes { // les cases libres se montrent une à une (« Ajouter une heure »)
		row.Times = append(row.Times, "")
	}
	if st.From != st.To {
		row.From, row.To = jobs.Clock(st.From), jobs.Clock(st.To)
	}
}

func (s *Server) runTask(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	key := r.PostFormValue("tache")
	if s.Tasks == nil {
		redirectMsg(w, r, "/reglages/taches", "Tâches indisponibles.")
		return
	}
	if err := s.Tasks(r.Context(), key); err != nil {
		redirectMsg(w, r, "/reglages/taches", "Échec : "+err.Error())
		return
	}
	s.logHistory("system", 0, "task_run", key, "lancée à la main")
	redirectMsg(w, r, "/reglages/taches", "")
}

// taskSave enregistre la planification d'une tâche : fréquence, jours, puis heures précises ou plage horaire.
func (s *Server) taskSave(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	key := r.PostFormValue("tache")
	st, err := taskForm(r)
	if err == nil {
		err = jobs.SaveTask(s.Store, key, st, time.Now())
	}
	if err != nil {
		redirectMsg(w, r, "/reglages/taches", "Non enregistré : "+err.Error())
		return
	}
	s.logHistory("system", 0, "task_edit", key, jobs.Every(jobs.LoadTask(s.Store, s.Cfg, key)))
	redirectMsg(w, r, "/reglages/taches", "")
}

func taskForm(r *http.Request) (st jobs.TaskState, err error) {
	st.Enabled = r.PostFormValue("active") == "1" // lit aussi le formulaire
	if st.Every, err = strconv.Atoi(r.PostFormValue("minutes")); err != nil || st.Every < 0 {
		return st, errors.New("choisis une fréquence")
	}
	for _, v := range r.PostForm["jour"] {
		st.Days = append(st.Days, atoi(v))
	}
	if len(st.Days) == 0 {
		return st, errors.New("choisis au moins un jour")
	}
	if st.Every == 0 {
		for _, v := range r.PostForm["heure"] {
			if v == "" {
				continue
			}
			m, ok := jobs.ParseClock(v)
			if !ok {
				return st, errors.New("heure illisible")
			}
			st.Times = append(st.Times, m)
		}
		return st, nil
	}
	from, to := r.PostFormValue("de"), r.PostFormValue("a")
	if from == "" && to == "" {
		return st, nil
	}
	var ok1, ok2 bool
	st.From, ok1 = jobs.ParseClock(from)
	st.To, ok2 = jobs.ParseClock(to)
	if !ok1 || !ok2 {
		return st, errors.New("indique le début et la fin de la plage, ou laisse les deux vides")
	}
	return st, nil
}

func (s *Server) backupNow(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	if _, err := backup.Run(s.Store.DB, s.Cfg.Backup.Dir, s.Cfg.Backup.Keep*10, time.Now()); err != nil {
		redirectMsg(w, r, "/reglages/sauvegardes", "Sauvegarde en échec : "+err.Error())
		return
	}
	redirectMsg(w, r, "/reglages/sauvegardes", "")
}

func (s *Server) restoreBackup(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	if s.Restart == nil {
		redirectMsg(w, r, "/reglages/sauvegardes", "Restauration indisponible dans ce mode.")
		return
	}
	// sauvegarde de sécurité de l'état actuel, puis restauration au prochain démarrage
	if _, err := backup.Run(s.Store.DB, s.Cfg.Backup.Dir, s.Cfg.Backup.Keep*10, time.Now()); err != nil {
		redirectMsg(w, r, "/reglages/sauvegardes", "Restauration annulée, sauvegarde de sécurité impossible : "+err.Error())
		return
	}
	if err := backup.Stage(s.Cfg.Backup.Dir, s.Cfg.DataDir, r.PostFormValue("nom")); err != nil {
		redirectMsg(w, r, "/reglages/sauvegardes", "Restauration annulée : "+err.Error())
		return
	}
	s.logHistory("system", 0, "restore", r.PostFormValue("nom"), "restauration demandée")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	fmt.Fprint(w, `<!doctype html><meta charset="utf-8"><meta http-equiv="refresh" content="12;url=/"><p>Restauration en cours : mediahub redémarre, retour automatique dans quelques secondes…</p>`)
	go func() { time.Sleep(500 * time.Millisecond); s.Restart() }()
}

// abrege ramène une liste « Série (motif), Série (motif)… » à ses trois premières entrées et au nombre des autres.
func abrege(v string) string {
	p := strings.Split(v, "), ")
	if len(p) <= 3 {
		return v
	}
	return fmt.Sprintf("%s) et %d autres", strings.Join(p[:3], "), "), len(p)-3)
}
