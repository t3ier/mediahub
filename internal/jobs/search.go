package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"mediahub/internal/decide"
	"mediahub/internal/decision"
	"mediahub/internal/feed"
	"mediahub/internal/grab"
	"mediahub/internal/observe"
	"mediahub/internal/search"
	"mediahub/internal/tmdb"
)

// profileOf rend le profil de qualité d'une décision (Sonarr pour les séries, Radarr pour les films), ou nil.
func profileOf(env *decide.Env, r *decide.Result) *decision.Profile {
	app := env.Radarr
	if r.Kind == "series" {
		app = env.Sonarr
	}
	if app != nil {
		return app.Profiles[r.ProfileID]
	}
	return nil
}

// qualityRank classe la qualité d'une décision avant le score ; qualitySource départage les scores égaux.
func qualityRank(env *decide.Env, r *decide.Result) int {
	if p := profileOf(env, r); p != nil {
		return p.Rank(r.QualityID)
	}
	return 0
}

func qualitySource(env *decide.Env, r *decide.Result) int {
	if p := profileOf(env, r); p != nil {
		return p.Index(r.QualityID)
	}
	return 0
}

// frenchEvery : délai avant de relire le titre français d'un média récent ou à venir.
const frenchEvery = 7 * 24 * time.Hour

// withFrench complète la cible avec le titre français du média, lu sur TMDB puis gardé dans sa fiche. Un média récent ou
// à venir (année inconnue, en cours ou précédente) est relu une fois par semaine : il a pu être ajouté avant que TMDB
// publie son titre français. Une panne de TMDB n'empêche pas la recherche : le titre sera redemandé à la suivante.
func (r *Runner) withFrench(ctx context.Context, t search.Target) search.Target {
	var id int64
	var tmdbID, year int
	var known bool
	var old, at string
	if r.Store.DB.QueryRow(`SELECT id, tmdb_id, COALESCE(year,0), json_extract(raw,'$.titleFR') IS NOT NULL,
		COALESCE(json_extract(raw,'$.titleFR'),''), COALESCE(json_extract(raw,'$.titleFRAt'),'')
		FROM media WHERE kind=? AND src_id=? AND COALESCE(tmdb_id,0)>0`, t.Kind, t.SrcID).Scan(&id, &tmdbID, &year, &known, &old, &at) != nil {
		return t // média sans fiche TMDB
	}
	now := r.now()
	if known {
		read, err := time.Parse(time.RFC3339, at)
		if year != 0 && year < now.Year()-1 || err == nil && now.Sub(read) < frenchEvery {
			return t // déjà connu : TargetFor l'a mis dans la cible
		}
	}
	c := r.TMDB
	if c == nil {
		key, err := r.Cfg.TMDBKey()
		if err != nil || key == "" {
			return t
		}
		c = tmdb.New(key)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	title, err := c.TitleFR(ctx, t.Kind, tmdbID)
	if err != nil {
		r.Log.Debug("titre français indisponible", "titre", t.Title, "err", err)
		return t
	}
	_, _ = r.Store.DB.Exec(`UPDATE media SET raw=json_set(raw,'$.titleFR',?,'$.titleFRAt',?) WHERE id=?`, title, now.UTC().Format(time.RFC3339), id)
	if title != old {
		t.Alt = slices.DeleteFunc(slices.Clone(t.Alt), func(a string) bool { return a == old && old != "" })
		if title != "" {
			t.Alt = append(t.Alt, title)
		}
	}
	return t
}

// Search interroge les indexeurs de la recherche automatique pour une cible.
func (r *Runner) Search(ctx context.Context, t search.Target) ([]search.Result, []error) {
	key, err := r.Cfg.ProwlarrKey()
	if err != nil {
		return nil, []error{err}
	}
	t = r.withFrench(ctx, t) // avant la lecture des règles, qui reconnaissent aussi ce titre
	env, err := observe.LoadEnv(r.Store.DB)
	if err != nil {
		return nil, []error{err}
	}
	return r.searchWith(ctx, env, key, t)
}

// searchWith : Search avec des règles déjà chargées (une série entière fait des dizaines de recherches).
func (r *Runner) searchWith(ctx context.Context, env *decide.Env, key string, t search.Target) ([]search.Result, []error) {
	sources, _, err := observe.AutoSources(r.Store.DB, key)
	if err != nil {
		return nil, []error{err}
	}
	client := &http.Client{Timeout: 45 * time.Second}
	results, errs := search.Run(ctx, r.Store.DB, env, sources, client, t, r.now(), func(res *decide.Result) (int, int) { return qualityRank(env, res), qualitySource(env, res) })
	if ctx.Err() == nil {
		r.noteResult(t, results, errs)
	}
	return results, errs
}

// SearchStream comme Search, mais les résultats sont rendus au fur et à mesure que les indexeurs répondent (emit n'est
// jamais appelé deux fois en même temps). Rend les erreurs de mise en route (clé, règles, indexeurs) à emit.
func (r *Runner) SearchStream(ctx context.Context, t search.Target, emit func([]search.Result, error)) {
	key, err := r.Cfg.ProwlarrKey()
	if err != nil {
		emit(nil, err)
		return
	}
	t = r.withFrench(ctx, t)
	env, err := observe.LoadEnv(r.Store.DB)
	if err != nil {
		emit(nil, err)
		return
	}
	sources, _, err := observe.SearchSources(r.Store.DB, key)
	if err != nil {
		emit(nil, err)
		return
	}
	client := &http.Client{Timeout: 45 * time.Second}
	search.RunStream(ctx, r.Store.DB, env, sources, client, t, r.now(), emit)
}

// Grab envoie une release choisie à la main. Contrairement à la recherche automatique, la liste de blocage et
// les rejets de la décision n'empêchent pas l'envoi (l'utilisateur a tranché) ; seuls le mode live et la
// propriété du média par mediahub sont exigés.
func (r *Runner) Grab(ctx context.Context, res search.Result) error {
	svc := r.service()
	if svc == nil || svc.Mode != "live" || svc.Q == nil {
		return errors.New("le téléchargement automatique n'est pas actif (automation.mode: live requis)")
	}
	if pb := LibraryProblem(r.Cfg); pb != "" {
		return errors.New("téléchargement impossible : " + pb)
	}
	svc.SeedMinutes = observe.SeedMinutes(r.Store.DB)
	svc.Priority = observe.Priorities(r.Store.DB)
	return svc.ManualGrab(ctx, observe.Candidate{Item: res.Item, Result: res.Res, ReleaseID: res.ReleaseID}, r.now())
}

// AutoSearch cherche puis télécharge la meilleure release approuvée. Renvoie le nombre de téléchargements lancés.
// Pour une série entière ou une saison, voir autoSeries (packs, puis épisode par épisode, puis comparaison).
func (r *Runner) AutoSearch(ctx context.Context, t search.Target) (found, grabbed int, errs []error) {
	if t.Kind == "series" && len(t.Episodes) == 0 {
		return r.autoSeries(ctx, t)
	}
	results, errs := r.Search(ctx, t)
	cands := search.Candidates(results)
	found = len(cands)
	svc := r.service()
	if svc == nil || found == 0 {
		return found, 0, errs
	}
	env, err := observe.LoadEnv(r.Store.DB)
	if err != nil {
		return found, 0, append(errs, err)
	}
	ctx, skips := grab.WithSkips(ctx)
	grabbed = r.automation(ctx, env, cands, r.now())
	r.noteNone(t, found, grabbed, skips)
	return found, grabbed, errs
}

// SearchMissing cherche les éléments surveillés sans fichier (films sortis, épisodes diffusés) des médias gérés par
// mediahub. Au plus `limit` cibles par appel, avec une pause entre deux recherches pour ménager les indexeurs
// (certains sont privés). Un seul passage à la fois. Renvoie le nombre de cibles examinées et de téléchargements lancés.
func (r *Runner) SearchMissing(ctx context.Context, limit int, pause time.Duration) (searched, grabbed int, err error) {
	searched, grabbed, err = r.searchMissing(ctx, limit, pause, 0)
	if errors.Is(err, errIncomplete) {
		err = nil
	}
	return searched, grabbed, err
}

// missingEvery : la recherche automatique ne redemande pas la même cible avant ce délai. Les nouveautés arrivent par
// les flux RSS ; sans ce délai, une liste courte était redemandée aux indexeurs des dizaines de fois par jour.
const missingEvery = 24 * time.Hour

// missingDoneKey : réglage qui retient la date de la dernière recherche de chaque cible (« id:saison »).
const missingDoneKey = "missing.done"

// MissingProgressKey : avancement de la recherche des manquants en cours, « faites/total/heure » ; vide ensuite.
const MissingProgressKey = "missing.progress"

// restPoll : délai entre deux vérifications du repos des indexeurs.
var restPoll = time.Minute

// waitIndexers attend la fin du repos quand tous les indexeurs ont répondu « trop de requêtes » (dix minutes au plus).
// every : attendre que chacun réponde de nouveau, sans renoncer à la cible s'il en reste un en pause.
func (r *Runner) waitIndexers(ctx context.Context, every bool) bool {
	for essai := 0; ; essai++ {
		key, err := r.Cfg.ProwlarrKey()
		if err != nil {
			return true
		}
		sources, _, err := observe.AutoSources(r.Store.DB, key)
		if err != nil || !feed.AllResting(sources) && !(every && feed.AnyResting(sources)) {
			return true
		}
		if essai == 10 {
			return !feed.AllResting(sources)
		}
		select {
		case <-time.After(restPoll):
		case <-ctx.Done():
			return false
		}
	}
}

// paused : un indexeur au moins a refusé (« trop de requêtes ») ou se repose après un refus.
func paused(errs []error) bool {
	return slices.ContainsFunc(errs, func(e error) bool { return strings.Contains(e.Error(), "HTTP 429") })
}

// searchMissing : SearchMissing en laissant de côté les cibles cherchées depuis moins de minAge. À 0 (recherche demandée à la
// main), tout ce que montre la liste des manquants est cherché, films pas encore disponibles compris.
func (r *Runner) searchMissing(ctx context.Context, limit int, pause, minAge time.Duration) (searched, grabbed int, err error) {
	if !r.missingMu.TryLock() {
		return 0, 0, errors.New("une recherche des manquants est déjà en cours")
	}
	defer r.missingMu.Unlock()
	today := r.now().Format("2006-01-02")
	type tgt struct {
		id     int64
		season int
		raw    string
	}
	var targets []tgt
	// Un téléchargement en cours n'écarte pas la cible : une release meilleure peut paraître entre-temps.
	rows, err := r.Store.DB.Query(`SELECT m.id, 0, m.raw FROM media m WHERE m.kind='movie' AND m.monitored=1
			AND NOT EXISTS (SELECT 1 FROM media_file f WHERE f.media_id=m.id)
		UNION ALL
		SELECT DISTINCT m.id, 0, '' FROM episode e JOIN media m ON m.id=e.media_id
			WHERE m.kind='series' AND m.monitored=1 AND e.monitored=1 AND e.season>0 AND e.file_src_id=0
			AND e.air_date<>'' AND e.air_date<=?
		ORDER BY 1, 2`, today)
	if err != nil {
		return 0, 0, err
	}
	for rows.Next() {
		var t tgt
		if rows.Scan(&t.id, &t.season, &t.raw) == nil {
			if minAge > 0 && t.raw != "" && !search.MovieAvailable(t.raw, r.now()) {
				continue // passage automatique : film pas encore disponible selon sa disponibilité minimale
			}
			targets = append(targets, t)
		}
	}
	rows.Close()
	// Reprise après la dernière cible cherchée : sans cela, chaque passage reverrait les mêmes premières cibles
	// introuvables et n'atteindrait jamais la fin de la liste.
	if cur, ok, _ := r.Store.Setting("missing.cursor"); ok {
		var cid int64
		var cs int
		if n, _ := fmt.Sscanf(cur, "%d:%d", &cid, &cs); n == 2 {
			for i, t := range targets {
				if t.id > cid || (t.id == cid && t.season > cs) {
					targets = append(targets[i:len(targets):len(targets)], targets[:i]...)
					break
				}
			}
		}
	}
	done := map[string]int64{}
	if v, ok, _ := r.Store.Setting(missingDoneKey); ok {
		_ = json.Unmarshal([]byte(v), &done)
	}
	now := r.now()
	for k, at := range done {
		if now.Sub(time.Unix(at, 0)) >= missingEvery {
			delete(done, k)
		}
	}
	defer r.Store.SetSetting(MissingProgressKey, "")
	again := map[string]bool{} // cherchées pendant la pause d'un indexeur : reprises une fois, à la fin
	for i := 0; i < len(targets); i++ {
		t := targets[i]
		key := fmt.Sprintf("%d:%d", t.id, t.season)
		_ = r.Store.SetSetting(MissingProgressKey, fmt.Sprintf("%d/%d/%d", i, len(targets), time.Now().Unix()))
		if why := r.DiskShort(0); why != "" {
			return searched, grabbed, errors.New(why)
		}
		if !r.waitIndexers(ctx, again[key]) {
			return searched, grabbed, errIncomplete // tous les indexeurs refusent encore : la suite reste à chercher
		}
		if ctx.Err() != nil {
			return searched, grabbed, errIncomplete
		}
		if searched >= limit {
			break
		}
		if at, ok := done[key]; ok && !again[key] && now.Sub(time.Unix(at, 0)) < minAge {
			continue
		}
		if searched > 0 {
			select {
			case <-time.After(pause):
			case <-ctx.Done():
				return searched, grabbed, errIncomplete
			}
		}
		target, ok := search.TargetFor(r.Store.DB, t.id, t.season, nil)
		if !ok {
			continue
		}
		target.MissingOnly = true
		searched++
		_, g, errs := r.AutoSearch(ctx, target)
		grabbed += g
		if !again[key] && paused(errs) {
			again[key] = true
			targets = append(targets, t)
		}
		if ctx.Err() == nil { // interrompue (redémarrage) : la cible reste à chercher
			_ = r.Store.SetSetting("missing.cursor", key)
			done[key] = now.Unix()
			b, _ := json.Marshal(done)
			_ = r.Store.SetSetting(missingDoneKey, string(b))
		}
		for _, e := range errs {
			if errors.Is(e, feed.ErrPause) {
				continue
			}
			r.Log.Warn("recherche des manquants", "titre", target.Title, "err", e)
		}
	}
	if ctx.Err() != nil { // coupée pendant la dernière cible
		return searched, grabbed, errIncomplete
	}
	return searched, grabbed, nil
}

// episodePause : pause entre deux recherches d'épisode, pour ménager les indexeurs.
const episodePause = time.Second

// autoSeries : recherche automatique d'une saison (t.Season > 0) ou de toute une série (t.Season == 0).
//  1. série entière de plusieurs saisons : recherche des packs de plusieurs saisons (« S01-S04 », « Intégrale »…) ;
//  2. pour chaque saison : recherche des packs de saison ;
//  3. recherche épisode par épisode (épisodes surveillés et diffusés ; seulement ceux sans fichier si t.MissingOnly) ;
//  4. comparaison des trois niveaux et téléchargement de la meilleure combinaison (grab.ProcessSeries) : par exemple un
//     pack de plusieurs saisons, puis le pack d'une saison mieux noté qui la remplace, puis un épisode encore mieux noté.
func (r *Runner) autoSeries(ctx context.Context, t search.Target) (found, grabbed int, errs []error) {
	db := r.Store.DB
	var mediaID int64
	if err := db.QueryRow(`SELECT id FROM media WHERE kind='series' AND src_id=?`, t.SrcID).Scan(&mediaID); err != nil {
		return 0, 0, []error{errors.New("série inconnue")}
	}
	today := r.now().Format("2006-01-02")
	cond := `media_id=? AND season>0 AND monitored=1 AND air_date<>'' AND air_date<=?`
	if t.MissingOnly {
		cond += ` AND file_src_id=0`
	}
	wanted := map[int][]int{}
	var seasons []int
	rows, err := db.Query(`SELECT season, number FROM episode WHERE `+cond+` ORDER BY season, number`, mediaID, today)
	if err != nil {
		return 0, 0, []error{err}
	}
	for rows.Next() {
		var s, n int
		if rows.Scan(&s, &n) == nil && (t.Season == 0 || s == t.Season) {
			if len(wanted[s]) == 0 {
				seasons = append(seasons, s)
			}
			wanted[s] = append(wanted[s], n)
		}
	}
	rows.Close()
	svc := r.service()
	first := true
	pause := func() bool {
		if first {
			first = false
			return true
		}
		select {
		case <-time.After(episodePause):
			return true
		case <-ctx.Done():
			return false
		}
	}
	key, err := r.Cfg.ProwlarrKey()
	if err != nil {
		return 0, 0, append(errs, err)
	}
	t = r.withFrench(ctx, t)
	shared, err := observe.LoadEnv(db)
	if err != nil {
		return 0, 0, append(errs, err)
	}
	seen := map[string]bool{}
	var all []search.Result
	ctx = search.WithMemo(ctx) // le titre seul, redemandé pour chaque saison, ne part qu'une fois par indexeur
	collect := func(tt search.Target) bool {
		if !pause() {
			return false
		}
		res, es := r.searchWith(ctx, shared, key, tt)
		errs = append(errs, es...)
		for _, x := range res {
			if k := x.Item.Indexer + "|" + x.Item.GUIDHash; !seen[k] {
				seen[k] = true
				all = append(all, x)
			}
		}
		return ctx.Err() == nil
	}
	run := func() {
		if t.Season == 0 && len(seasons) > 0 { // une intégrale ne nomme aucune saison : elle se cherche sous le titre seul
			multi := t
			multi.Season, multi.Episodes, multi.Absolute, multi.Packs = 0, nil, 0, true
			if !collect(multi) {
				return
			}
		}
		for _, season := range seasons {
			pack := t
			pack.Season, pack.Episodes, pack.Absolute, pack.Packs = season, nil, 0, false
			if !collect(pack) {
				return
			}
			for i, n := range wanted[season] {
				// un premier épisode sert de sonde : si le pack n'est surclassé par aucun, les autres sont inutiles
				if i == 1 && svc != nil && svc.PackEnough(search.Candidates(all), season) {
					break
				}
				tt, ok := search.TargetFor(db, mediaID, season, []int{n})
				if !ok || !collect(tt) {
					return
				}
			}
		}
	}
	run()
	if ctx.Err() != nil { // recherche interrompue : rien n'est téléchargé sur une comparaison incomplète
		return found, 0, append(errs, ctx.Err())
	}
	cands := search.Candidates(all)
	found = len(cands)
	if svc == nil || len(cands) == 0 {
		return found, 0, errs
	}
	if pb := LibraryProblem(r.Cfg); pb != "" {
		return found, 0, append(errs, errors.New("téléchargement impossible : "+pb))
	}
	svc.SeedMinutes = observe.SeedMinutes(db)
	svc.Priority = observe.Priorities(db)
	ctx, skips := grab.WithSkips(ctx)
	grabbed, es := svc.ProcessSeries(ctx, cands, wanted, r.now())
	for _, e := range es {
		r.Log.Warn("téléchargement automatique", "err", e)
	}
	r.noteNone(t, found, grabbed, skips)
	return found, grabbed, errs
}
