// Package search : recherche active de releases (équivalent de la recherche automatique et interactive de
// Sonarr/Radarr). Les résultats portent leur décision complète, rejets compris.
package search

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"mediahub/internal/decide"
	"mediahub/internal/feed"
	"mediahub/internal/observe"
)

// Result : une release trouvée, avec la décision de mediahub.
type Result struct {
	ID        string
	Item      feed.Item
	Res       *decide.Result
	ReleaseID int64
}

// Target décrit ce qu'on cherche.
type Target struct {
	Kind     string // "movie" ou "series"
	SrcID    int    // identifiant source du média
	Title    string
	Alt      []string // autres titres à essayer (titre original, titre anglais…)
	Year     int
	Season   int   // 0 : toute la série ; sinon saison
	Episodes []int // vide avec Season>0 : pack de saison
	// Anime : les releases d'anime sont souvent numérotées en absolu (« Titre - 05 ») et les saisons publiées en lot
	// sans « S01 » : la recherche essaie aussi ces formes.
	Anime    bool
	Absolute int // numéro absolu de l'épisode cherché (anime, un seul épisode) ; 0 : inconnu
	// MissingOnly : recherche d'une saison limitée aux épisodes sans fichier (recherche automatique des manquants).
	MissingOnly bool
	// Packs : recherche des packs de plusieurs saisons d'une série entière (Season == 0) : le titre seul, puis le titre
	// suivi de « integrale » et de « complete ». Avec une saison (recherche interactive) : ces deux formes en plus.
	Packs bool
}

// plain écrit un titre comme le font les releases : sans accents ni ponctuation. Nyaa lit « -mot » comme une exclusion, et
// une apostrophe typographique ne correspond à aucun nom de release.
func plain(title string) string {
	var b strings.Builder
	latin := false
	for _, r := range norm.NFD.String(strings.NewReplacer("œ", "oe", "Œ", "Oe", "æ", "ae", "Æ", "Ae").Replace(title)) {
		switch {
		case unicode.Is(unicode.Mn, r):
			if !latin { // les signes japonais font partie de la lettre
				b.WriteRune(r)
			}
		case unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.Is(unicode.Mc, r) || r == 'ー':
			latin = unicode.Is(unicode.Latin, r)
			b.WriteRune(r)
		default:
			latin = false
			b.WriteByte(' ')
		}
	}
	return norm.NFC.String(strings.Join(strings.Fields(b.String()), " "))
}

// exact : le titre porte un accent ou une apostrophe, et vaut d'être aussi demandé tel quel. Mesuré sur les indexeurs :
// une simple ponctuation (deux-points, tiret, virgule) rend les mêmes résultats que le titre nu, alors qu'un accent ou
// une apostrophe en rend d'autres (« Le Garçon et le Héron » : six releases, aucune sans les accents).
func exact(title string) bool {
	for _, r := range norm.NFD.String(title) {
		if unicode.Is(unicode.Mn, r) || strings.ContainsRune("'’ʼ`œŒæÆ", r) {
			return true
		}
	}
	return false
}

// Terms : requêtes envoyées aux indexeurs (une par titre connu, sans doublon).
func (t Target) Terms() []string {
	var out []string
	seen := map[string]bool{}
	var titles []string
	for _, title := range append([]string{t.Title}, t.Alt...) {
		titles = append(titles, plain(title))
		if exact(title) {
			titles = append(titles, strings.TrimSpace(title))
		}
	}
	for _, title := range titles {
		if title == "" {
			continue
		}
		var q string
		switch {
		case t.Kind == "movie" && t.Year > 0:
			q = fmt.Sprintf("%s %d", title, t.Year)
		case t.Kind == "movie":
			q = title
		case t.Season > 0 && len(t.Episodes) == 1:
			q = fmt.Sprintf("%s S%02dE%02d", title, t.Season, t.Episodes[0])
		case t.Season > 0:
			q = fmt.Sprintf("%s S%02d", title, t.Season)
		default:
			q = title
		}
		qs := []string{q}
		if t.Kind == "series" && t.Packs && len(t.Episodes) == 0 {
			qs = append(qs, title+" integrale", title+" complete")
		}
		if t.Kind == "series" && t.Anime && t.Season > 0 {
			switch {
			case len(t.Episodes) == 1 && t.Absolute > 0:
				qs = append(qs, fmt.Sprintf("%s %02d", title, t.Absolute))
			case len(t.Episodes) == 0:
				qs = append(qs, title) // lots d'anime : « Titre (Saison 1) », « Titre 01-12 »
			}
		}
		for _, q := range qs {
			if k := strings.ToLower(q); !seen[k] {
				seen[k] = true
				out = append(out, q)
			}
		}
	}
	return out
}

// Mémoire de recherche : la recherche d'une série entière redemande le titre seul pour chaque saison (packs d'anime,
// intégrales). Tant que le contexte la porte, une requête identique au même indexeur ne part qu'une fois.
type memoKey struct{}

type memo struct {
	mu sync.Mutex
	m  map[string][]feed.Item
}

// WithMemo rend un contexte qui retient les réponses des indexeurs, pour la durée d'une recherche en plusieurs étapes.
func WithMemo(ctx context.Context) context.Context {
	return context.WithValue(ctx, memoKey{}, &memo{m: map[string][]feed.Item{}})
}

// memoSearch interroge l'indexeur, ou rend la réponse déjà reçue pour la même requête (cached : aucune requête n'est
// partie). Une erreur n'est jamais retenue.
func memoSearch(ctx context.Context, client *http.Client, src feed.Source, term, kind string) (items []feed.Item, err error, cached bool) {
	m, _ := ctx.Value(memoKey{}).(*memo)
	key := src.Name + "|" + src.BaseURL + src.APIPath + "|" + kind + "|" + strings.ToLower(term)
	if m != nil {
		m.mu.Lock()
		items, cached = m.m[key]
		m.mu.Unlock()
		if cached {
			return items, nil, true
		}
	}
	items, err = feed.Search(ctx, client, src, term, kind)
	if m != nil && err == nil {
		m.mu.Lock()
		m.m[key] = items
		m.mu.Unlock()
	}
	return items, err, false
}

// processor transforme les releases d'un indexeur en résultats : enregistrement, décision, filtre sur la cible.
type processor struct {
	db   *sql.DB
	env  *decide.Env
	t    Target
	now  time.Time
	seen map[string]bool
}

// handle traite une réponse d'indexeur (items ou erreur). Une erreur est renvoyée telle quelle ; l'appelant cesse alors
// d'interroger cet indexeur.
func (p *processor) handle(src string, items []feed.Item, ferr error, cached bool) ([]Result, error) {
	if !cached && !errors.Is(ferr, feed.ErrPause) { // au repos ou réponse gardée en mémoire : aucune requête n'est partie
		_ = feed.Record(p.db, src, p.now, len(items), ferr)
	}
	if ferr != nil {
		return nil, ferr
	}
	if _, err := feed.Save(p.db, items, p.now); err != nil {
		return nil, err
	}
	var out []Result
	for _, it := range items {
		key := it.Indexer + "|" + it.GUIDHash
		if p.seen[key] {
			continue
		}
		p.seen[key] = true
		res := p.env.Decide(it)
		if res.Kind != p.t.Kind || res.MediaID != p.t.SrcID {
			continue
		}
		if p.t.Kind == "series" && !concerns(res, p.t) {
			continue
		}
		var rid int64
		_ = p.db.QueryRow(`SELECT id FROM release WHERE indexer=? AND guid_hash=?`, it.Indexer, it.GUIDHash).Scan(&rid)
		out = append(out, Result{ID: newID(), Item: it, Res: res, ReleaseID: rid})
	}
	return out, nil
}

// Run interroge tous les indexeurs, enregistre les releases et décide. Ne garde que les résultats qui concernent
// la cible. Les erreurs d'un indexeur n'empêchent pas les autres. Triés : approuvées d'abord, puis par qualité
// (rank), score, seeders.
func Run(ctx context.Context, db *sql.DB, env *decide.Env, sources []feed.Source, client *http.Client, t Target, now time.Time, rank func(*decide.Result) (quality, source int)) ([]Result, []error) {
	var out []Result
	var errs []error
	p := &processor{db: db, env: env, t: t, now: now, seen: map[string]bool{}}
	// Les indexeurs sont interrogés en même temps (le réseau est le seul coût) ; le traitement (base, décision)
	// reste séquentiel et dans l'ordre des indexeurs pour que le résultat soit reproductible.
	type fetched struct {
		items  []feed.Item
		err    error
		cached bool
	}
	terms := t.Terms()
	got := make([][]fetched, len(sources))
	var wg sync.WaitGroup
	// Un indexeur à la fois par terme (ses termes se suivent) : le faire en parallèle sur un même indexeur le ralentit
	// bien plus qu'il ne gagne (mesuré en production : 3 s en séquence, 7 à 28 s en parallèle).
	for i, src := range sources {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, term := range terms {
				items, err, cached := memoSearch(ctx, client, src, term, t.Kind)
				got[i] = append(got[i], fetched{items, err, cached})
				if err != nil {
					return
				}
			}
		}()
	}
	wg.Wait()
	for si, src := range sources {
		for _, f := range got[si] {
			res, err := p.handle(src.Name, f.items, f.err, f.cached)
			if err != nil {
				errs = append(errs, err)
				if f.err != nil {
					break
				}
				continue
			}
			out = append(out, res...)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Res.Approved() != b.Res.Approved() {
			return a.Res.Approved()
		}
		var ra, rb, sa, sb int
		if rank != nil {
			ra, sa = rank(a.Res)
			rb, sb = rank(b.Res)
		}
		if ra != rb {
			return ra > rb
		}
		if x, y := a.Res.Score+a.Res.Bonus, b.Res.Score+b.Res.Bonus; x != y {
			return x > y
		}
		if sa != sb {
			return sa > sb
		}
		return seeders(a.Item) > seeders(b.Item)
	})
	return out, errs
}

// RunStream fait comme Run mais rend les résultats au fur et à mesure : emit est appelé (jamais en même temps) dès
// qu'un indexeur a répondu à un de ses termes, avec les nouveaux résultats ou l'erreur de cet indexeur. Rien n'est trié :
// c'est à l'appelant d'ordonner ce qu'il affiche.
func RunStream(ctx context.Context, db *sql.DB, env *decide.Env, sources []feed.Source, client *http.Client, t Target, now time.Time, emit func([]Result, error)) {
	p := &processor{db: db, env: env, t: t, now: now, seen: map[string]bool{}}
	var mu sync.Mutex
	var wg sync.WaitGroup
	terms := t.Terms()
	for _, src := range sources {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, term := range terms {
				items, ferr := feed.Search(ctx, client, src, term, t.Kind)
				mu.Lock()
				res, err := p.handle(src.Name, items, ferr, false)
				emit(res, err)
				mu.Unlock()
				if ferr != nil {
					return
				}
			}
		}()
	}
	wg.Wait()
}
func seeders(it feed.Item) int {
	if it.Seeders == nil {
		return 0
	}
	return *it.Seeders
}

// concerns : la release couvre la saison demandée (et, pour un épisode, cet épisode).
func concerns(r *decide.Result, t Target) bool {
	if t.Season == 0 {
		return true
	}
	if len(r.Seasons) > 0 { // pack de plusieurs saisons : concerne la cible s'il contient sa saison
		for _, n := range r.Seasons {
			if n == t.Season {
				return true
			}
		}
		return false
	}
	if r.Season != t.Season {
		return false
	}
	if len(t.Episodes) == 0 {
		return true // saison : packs et épisodes de la saison
	}
	if len(r.Episodes) == 0 {
		return true // pack de saison : contient l'épisode
	}
	for _, e := range r.Episodes {
		for _, w := range t.Episodes {
			if e == w {
				return true
			}
		}
	}
	return false
}

// Candidates convertit les résultats approuvés en candidats de téléchargement.
func Candidates(rs []Result) []observe.Candidate {
	var out []observe.Candidate
	for _, r := range rs {
		if r.Res.Approved() {
			out = append(out, observe.Candidate{Item: r.Item, Result: r.Res, ReleaseID: r.ReleaseID})
		}
	}
	return out
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Cache conserve en mémoire les résultats d'une recherche interactive : les liens de téléchargement contiennent
// des clés d'API et ne sont jamais écrits en base.
type Cache struct {
	mu   sync.Mutex
	data map[string]cached
	TTL  time.Duration
}

type cached struct {
	r   Result
	exp time.Time
}

func (c *Cache) Put(rs []Result, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.data == nil {
		c.data = map[string]cached{}
	}
	ttl := c.TTL
	if ttl == 0 {
		ttl = 30 * time.Minute
	}
	for k, v := range c.data {
		if now.After(v.exp) {
			delete(c.data, k)
		}
	}
	for _, r := range rs {
		c.data[r.ID] = cached{r, now.Add(ttl)}
	}
}

func (c *Cache) Get(id string, now time.Time) (Result, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.data[strings.TrimSpace(id)]
	if !ok || now.After(v.exp) {
		return Result{}, false
	}
	return v.r, true
}

// TargetFor construit la cible de recherche d'un média (titre, année, titres alternatifs : titre original et titre
// anglais du dossier). mediaID est l'identifiant interne.
func TargetFor(db *sql.DB, mediaID int64, season int, episodes []int) (Target, bool) {
	var kind, title, pathS, raw, stype string
	var src int
	var year *int
	if db.QueryRow(`SELECT kind, title, year, path, raw, src_id, series_type FROM media WHERE id=?`, mediaID).Scan(&kind, &title, &year, &pathS, &raw, &src, &stype) != nil {
		return Target{}, false
	}
	t := Target{Kind: kind, SrcID: src, Title: title, Season: season, Episodes: episodes, Anime: kind == "series" && stype == "anime"}
	if t.Anime && season > 0 && len(episodes) == 1 {
		_ = db.QueryRow(`SELECT absolute FROM episode WHERE media_id=? AND season=? AND number=?`, mediaID, season, episodes[0]).Scan(&t.Absolute)
	}
	if year != nil {
		t.Year = *year
	}
	var o struct {
		OriginalTitle   string `json:"originalTitle"`
		TitleFR         string `json:"titleFR"`
		AlternateTitles []struct {
			Title       string `json:"title"`
			SceneSeason *int   `json:"sceneSeasonNumber"`
		} `json:"alternateTitles"`
	}
	_ = json.Unmarshal([]byte(raw), &o)
	if t.Anime {
		// Titre d'origine en lettres latines (« Shingeki no Kyojin ») : le premier titre de toute la série que reprennent
		// des titres propres à une saison (« Shingeki no Kyojin S2 »). Un seul, et rien s'il est déjà dans le titre.
		own := " " + strings.ToLower(plain(title)) + " "
	alias:
		for _, a := range o.AlternateTitles {
			base := " " + strings.ToLower(plain(a.Title)) + " "
			if a.SceneSeason != nil && *a.SceneSeason >= 0 || len(base) < 5 || strings.Contains(own, base) {
				continue
			}
			for _, b := range o.AlternateTitles {
				if b.SceneSeason != nil && *b.SceneSeason > 0 && strings.HasPrefix(" "+strings.ToLower(plain(b.Title))+" ", base) {
					t.Alt = append(t.Alt, a.Title)
					break alias
				}
			}
		}
	}
	if o.OriginalTitle != "" {
		t.Alt = append(t.Alt, o.OriginalTitle)
	}
	base := path.Base(strings.ReplaceAll(pathS, `\`, "/"))
	if i := strings.Index(base, " ("); i > 0 {
		t.Alt = append(t.Alt, base[:i])
	}
	if o.TitleFR != "" { // un tracker français nomme souvent ses releases ainsi (« L'Attaque des Titans »)
		t.Alt = append(t.Alt, o.TitleFR)
	}
	return t, true
}
