// Package observe : mode observation (M3). Lit les flux RSS, calcule les décisions de mediahub avec la
// bibliothèque et les réglages importés, et les enregistre. Rien n'est téléchargé.
package observe

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"mediahub/internal/decide"
	"mediahub/internal/decision"
	"mediahub/internal/feed"
	"mediahub/internal/match"
	"mediahub/internal/renumber"
)

// LoadApp construit la configuration d'une application à partir de la base importée.
func LoadApp(db *sql.DB, app string) (*decide.App, error) {
	a := &decide.App{Profiles: map[int]*decision.Profile{}, QualityN: map[string]int{}, QualityI: map[int]string{}, Formats: map[int]string{}}
	rows, err := db.Query(`SELECT raw FROM quality_profile WHERE app=?`, app)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			rows.Close()
			return nil, err
		}
		p, err := decision.ParseProfile([]byte(raw))
		if err != nil {
			rows.Close()
			return nil, fmt.Errorf("profil %s: %w", app, err)
		}
		p.QualityMode = decision.ModeDefinition // une seule méthode : la définition puis le score
		a.Profiles[p.ID] = p
	}
	rows.Close()

	var formats [][]byte
	rows, err = db.Query(`SELECT src_id, name, raw FROM custom_format WHERE app=?`, app)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id int
		var name, raw string
		if err := rows.Scan(&id, &name, &raw); err != nil {
			rows.Close()
			return nil, err
		}
		a.Formats[id] = name
		formats = append(formats, []byte(raw))
	}
	rows.Close()
	if a.Engine, err = decision.NewEngine(formats); err != nil {
		return nil, fmt.Errorf("formats %s: %w", app, err)
	}

	var defs string
	if err := db.QueryRow(`SELECT json FROM arr_config WHERE app=? AND name='qualitydefinition'`, app).Scan(&defs); err != nil {
		return nil, fmt.Errorf("définitions de qualité %s: %w", app, err)
	}
	var list []struct {
		Quality struct {
			ID   int    `json:"id"`
			Name string `json:"name"`
		} `json:"quality"`
	}
	if err := json.Unmarshal([]byte(defs), &list); err != nil {
		return nil, err
	}
	for _, d := range list {
		a.QualityN[d.Quality.Name] = d.Quality.ID
		a.QualityI[d.Quality.ID] = d.Quality.Name
	}
	return a, nil
}

type fileRaw struct {
	Quality struct {
		Quality struct {
			ID int `json:"id"`
		} `json:"quality"`
		Revision struct {
			Version int `json:"version"`
			Real    int `json:"real"`
		} `json:"revision"`
	} `json:"quality"`
	CustomFormats []struct {
		ID int `json:"id"`
	} `json:"customFormats"`
}

func fileRef(raw string) *decide.FileRef {
	var f fileRaw
	if json.Unmarshal([]byte(raw), &f) != nil {
		return nil
	}
	r := &decide.FileRef{QualityID: f.Quality.Quality.ID, Version: f.Quality.Revision.Version, Real: f.Quality.Revision.Real}
	for _, c := range f.CustomFormats {
		r.Formats = append(r.Formats, c.ID)
	}
	return r
}

// LoadEnv charge la bibliothèque et les réglages. À rappeler après chaque import.
func LoadEnv(db *sql.DB) (*decide.Env, error) {
	var lib match.Library
	rows, err := db.Query(`SELECT kind, raw FROM media`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var kind, raw string
		if err := rows.Scan(&kind, &raw); err != nil {
			rows.Close()
			return nil, err
		}
		if kind == "series" {
			err = lib.AddSeries([]byte(raw))
		} else {
			err = lib.AddMovie([]byte(raw))
		}
		if err != nil {
			rows.Close()
			return nil, err
		}
	}
	rows.Close()

	// écart voulu avec Sonarr/Radarr : pas de baisse de score de formats lors d'une mise à niveau (plan §13 E3.1)
	env := &decide.Env{Lib: &lib, ProveFrench: true, Settings: decision.Settings{NoScoreDrop: true}, MinSeeders: map[string]int{}, MultiLang: map[string][]int{}, Bonus: Bonuses(db)}
	if env.Sonarr, err = LoadApp(db, "sonarr"); err != nil {
		return nil, err
	}
	if env.Radarr, err = LoadApp(db, "radarr"); err != nil {
		return nil, err
	}
	var idx string
	if err := db.QueryRow(`SELECT json FROM arr_config WHERE app='sonarr' AND name='indexer'`).Scan(&idx); err == nil {
		for _, i := range indexerList(idx) {
			env.MinSeeders[i.Name] = i.MinSeeders
			env.MultiLang[i.Name] = i.MultiLang
		}
	}

	// Une requête par release (et non une par épisode : un pack de saison en compte des dizaines).
	env.Episodes = func(seriesID, season int, numbers []int) []decide.EpisodeRef {
		rows, err := db.Query(`SELECT e.number, e.title, e.runtime, COALESCE(f.raw,''), `+FileIndexer+` FROM episode e JOIN media m ON m.id=e.media_id
			LEFT JOIN media_file f ON f.media_id=m.id AND f.src_id=e.file_src_id AND e.file_src_id<>0
			WHERE m.kind='series' AND m.src_id=? AND e.season=?`, seriesID, season)
		if err != nil {
			return nil
		}
		defer rows.Close()
		byNum := map[int]decide.EpisodeRef{}
		for rows.Next() {
			var n, runtime int
			var title, raw, indexer string
			if rows.Scan(&n, &title, &runtime, &raw, &indexer) != nil {
				continue
			}
			ref := decide.EpisodeRef{Title: title, Runtime: runtime}
			if raw != "" {
				if ref.File = fileRef(raw); ref.File != nil {
					ref.File.Bonus = env.Bonus[indexer]
				}
			}
			byNum[n] = ref
		}
		var out []decide.EpisodeRef
		for _, n := range numbers {
			if ref, ok := byNum[n]; ok {
				out = append(out, ref)
			}
		}
		return out
	}
	env.Seasons = func(seriesID int) map[int][]decide.EpisodeRef {
		rows, err := db.Query(`SELECT e.season, e.title, e.runtime, e.air_date FROM episode e JOIN media m ON m.id=e.media_id
			WHERE m.kind='series' AND m.src_id=? AND e.season>0 ORDER BY e.season, e.number`, seriesID)
		if err != nil {
			return nil
		}
		defer rows.Close()
		today := time.Now().Format("2006-01-02")
		out := map[int][]decide.EpisodeRef{}
		aired := map[int]bool{}
		for rows.Next() {
			var season, runtime int
			var title, air string
			if rows.Scan(&season, &title, &runtime, &air) != nil {
				continue
			}
			out[season] = append(out[season], decide.EpisodeRef{Title: title, Runtime: runtime, AirDate: air})
			aired[season] = aired[season] || (air != "" && air <= today)
		}
		for n := range out {
			if !aired[n] {
				delete(out, n)
			}
		}
		return out
	}
	env.Alias = func(seriesID, season int, eps []int) (int, []int, bool) {
		var id int64
		if db.QueryRow(`SELECT id FROM media WHERE kind='series' AND src_id=?`, seriesID).Scan(&id) != nil {
			return 0, nil, false
		}
		return renumber.Translate(db, id, season, eps)
	}
	env.Ambiguous = func(seriesID, season int, eps []int) bool {
		var id int64
		return db.QueryRow(`SELECT id FROM media WHERE kind='series' AND src_id=?`, seriesID).Scan(&id) == nil && renumber.Ambiguous(db, id, season, eps)
	}
	env.Absolute = func(seriesID int, abs []int) (int, []int, bool) {
		if len(abs) == 0 {
			return 0, nil, false
		}
		ph := make([]string, len(abs))
		args := []any{seriesID}
		for i, a := range abs {
			if a <= 0 {
				return 0, nil, false
			}
			ph[i] = "?"
			args = append(args, a)
		}
		rows, err := db.Query(`SELECT e.absolute, e.season, e.number FROM episode e JOIN media m ON m.id=e.media_id
			WHERE m.kind='series' AND m.src_id=? AND e.season>0 AND e.absolute IN (`+strings.Join(ph, ",")+`)`, args...)
		if err != nil {
			return 0, nil, false
		}
		defer rows.Close()
		type sn struct{ s, n int }
		found := map[int]sn{}
		for rows.Next() {
			var a, s, n int
			if rows.Scan(&a, &s, &n) == nil {
				found[a] = sn{s, n}
			}
		}
		season := -1
		var nums []int
		for _, a := range abs {
			x, ok := found[a]
			if !ok || (season >= 0 && x.s != season) {
				return 0, nil, false
			}
			season = x.s
			nums = append(nums, x.n)
		}
		return season, nums, season >= 0
	}
	env.MovieFile = func(movieID int) *decide.FileRef {
		var raw, indexer string
		if db.QueryRow(`SELECT f.raw, `+FileIndexer+` FROM media_file f JOIN media m ON m.id=f.media_id WHERE m.kind='movie' AND m.src_id=? LIMIT 1`, movieID).Scan(&raw, &indexer) != nil {
			return nil
		}
		f := fileRef(raw)
		if f != nil {
			f.Bonus = env.Bonus[indexer]
		}
		return f
	}
	return env, nil
}

type indexerInfo struct {
	Name       string
	MinSeeders int
	MultiLang  []int
	Bonus      int
	SeedTime   int // minutes (seedCriteria.seedTime), 0 si non défini
}

func indexerList(raw string) []indexerInfo {
	var in []struct {
		Name   string `json:"name"`
		Fields []struct {
			Name  string          `json:"name"`
			Value json.RawMessage `json:"value"`
		} `json:"fields"`
	}
	if json.Unmarshal([]byte(raw), &in) != nil {
		return nil
	}
	var out []indexerInfo
	for _, i := range in {
		info := indexerInfo{Name: i.Name}
		for _, f := range i.Fields {
			switch f.Name {
			case "minimumSeeders":
				_ = json.Unmarshal(f.Value, &info.MinSeeders)
			case "mhBonus":
				_ = json.Unmarshal(f.Value, &info.Bonus)
			case "multiLanguages":
				_ = json.Unmarshal(f.Value, &info.MultiLang)
			case "seedCriteria.seedTime":
				_ = json.Unmarshal(f.Value, &info.SeedTime)
			}
		}
		out = append(out, info)
	}
	return out
}

// Sources déduit les indexeurs à interroger de la configuration importée. La clé Prowlarr vient d'un fichier
// secret (jamais de la base). Les indexeurs sans clé disponible sont ignorés et signalés.
func Sources(db *sql.DB, prowlarrKey string) ([]feed.Source, []string, error) {
	return sources(db, prowlarrKey, pourRSS)
}

// SearchSources : la recherche interactive interroge tous les indexeurs.
func SearchSources(db *sql.DB, prowlarrKey string) ([]feed.Source, []string, error) {
	return sources(db, prowlarrKey, pourManuel)
}

// AutoSources : la recherche automatique n'interroge que les indexeurs cochés pour elle.
func AutoSources(db *sql.DB, prowlarrKey string) ([]feed.Source, []string, error) {
	return sources(db, prowlarrKey, pourAuto)
}

const (
	pourRSS = iota
	pourAuto
	pourManuel
)

func sources(db *sql.DB, prowlarrKey string, usage int) ([]feed.Source, []string, error) {
	var raw string
	if err := db.QueryRow(`SELECT json FROM arr_config WHERE app='sonarr' AND name='indexer'`).Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			err = errors.New("aucun indexeur configuré (Réglages, puis Indexeurs)")
		}
		return nil, nil, err
	}
	var in []struct {
		Name           string `json:"name"`
		Implementation string `json:"implementation"`
		Enable         bool   `json:"enableRss"`
		Auto           bool   `json:"enableAutomaticSearch"`
		Fields         []struct {
			Name  string          `json:"name"`
			Value json.RawMessage `json:"value"`
		} `json:"fields"`
	}
	if err := json.Unmarshal([]byte(raw), &in); err != nil {
		return nil, nil, err
	}
	var out []feed.Source
	var skipped []string
	for _, i := range in {
		if usage == pourAuto && !i.Auto || usage == pourRSS && !i.Enable {
			continue
		}
		s := feed.Source{Name: i.Name}
		for _, f := range i.Fields {
			switch f.Name {
			case "baseUrl":
				_ = json.Unmarshal(f.Value, &s.BaseURL)
			case "apiPath":
				_ = json.Unmarshal(f.Value, &s.APIPath)
			case "categories":
				_ = json.Unmarshal(f.Value, &s.Categories)
			case "additionalParameters":
				_ = json.Unmarshal(f.Value, &s.Extra)
			case "apiKey":
				_ = json.Unmarshal(f.Value, &s.APIKey)
			}
		}
		switch i.Implementation {
		case "Nyaa":
			s.Kind = "nyaa"
		case "Torznab":
			s.Kind = "torznab"
			// Clé propre à l'indexeur (site Torznab en direct, ou Prowlarr) ; à défaut, la clé Prowlarr du serveur.
			if s.APIKey = feed.OwnKey(s.APIKey); s.APIKey == "" {
				s.APIKey = prowlarrKey
			}
			if s.APIKey == "" {
				skipped = append(skipped, i.Name+" (clé d'API absente)")
				continue
			}
		default:
			skipped = append(skipped, i.Name+" (type "+i.Implementation+" non pris en charge)")
			continue
		}
		out = append(out, s)
	}
	return out, skipped, nil
}

// Candidate est une release nouvellement décidée par mediahub et approuvée : elle peut être téléchargée.
type Candidate struct {
	Item      feed.Item
	Result    *decide.Result
	ReleaseID int64
}

// RunOnceCandidates lit chaque indexeur, enregistre les releases, décide pour les nouvelles et renvoie celles
// approuvées pour la première fois. L'erreur d'un indexeur n'empêche pas les autres.
func RunOnceCandidates(ctx context.Context, db *sql.DB, env *decide.Env, sources []feed.Source, client *http.Client, now time.Time) (newReleases int, cands []Candidate, errs []error) {
	for _, src := range sources {
		items, err := feed.Fetch(ctx, client, src)
		if errors.Is(err, feed.ErrPause) {
			continue
		}
		if rerr := feed.Record(db, src.Name, now, len(items), err); rerr != nil {
			errs = append(errs, rerr)
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		added, err := feed.Save(db, items, now)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		newReleases += added
		for _, it := range items {
			c, err := decideOne(db, env, it, now)
			if err != nil {
				errs = append(errs, err)
			}
			if c != nil {
				cands = append(cands, *c)
			}
		}
	}
	return newReleases, cands, errs
}

// decideOne ne recalcule pas une release déjà décidée par mediahub : une décision par release suffit
// tant que la bibliothèque ne change pas (l'import purge les décisions de mediahub).
func decideOne(db *sql.DB, env *decide.Env, it feed.Item, now time.Time) (*Candidate, error) {
	var rid int64
	if err := db.QueryRow(`SELECT id FROM release WHERE indexer=? AND guid_hash=?`, it.Indexer, it.GUIDHash).Scan(&rid); err != nil {
		return nil, err
	}
	var have int
	_ = db.QueryRow(`SELECT COUNT(*) FROM decision WHERE release_id=? AND source='mediahub'`, rid).Scan(&have)
	if have > 0 {
		return nil, nil
	}
	res := env.Decide(it)
	rej, _ := json.Marshal(res.Rejections)
	formats, _ := json.Marshal(res.Formats)
	langs, _ := json.Marshal(res.Languages)
	eps := make([]string, len(res.Episodes))
	for i, e := range res.Episodes {
		eps[i] = fmt.Sprint(e)
	}
	var mediaID any
	if res.Kind != "" {
		var id int64
		kind := res.Kind
		if db.QueryRow(`SELECT id FROM media WHERE kind=? AND src_id=?`, kind, res.MediaID).Scan(&id) == nil {
			mediaID = id
		}
	}
	approved := 0
	if res.Approved() {
		approved = 1
	}
	if _, err := db.Exec(`INSERT INTO decision(release_id, source, decided_at, media_id, season, episodes, approved, rejections, quality, score, formats, languages)
		VALUES(?, 'mediahub', ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, rid, now.UTC().Format(time.RFC3339), mediaID, res.Season,
		strings.Join(eps, ","), approved, string(rej), res.Quality, res.Score, string(formats), string(langs)); err != nil {
		return nil, err
	}
	if res.Approved() && res.Kind != "" {
		return &Candidate{Item: it, Result: res, ReleaseID: rid}, nil
	}
	return nil, nil
}

// SeedMinutes renvoie, par indexeur, la durée de seed configurée dans Sonarr/Radarr (minutes).
func SeedMinutes(db *sql.DB) map[string]int {
	out := map[string]int{}
	var idx string
	if err := db.QueryRow(`SELECT json FROM arr_config WHERE app='radarr' AND name='indexer'`).Scan(&idx); err != nil {
		return out
	}
	for _, i := range indexerList(idx) {
		out[i.Name] = i.SeedTime
	}
	return out
}

// FileIndexer (SQL) : l'indexeur d'où vient le fichier f du média m ; vide pour un fichier que mediahub n'a pas téléchargé.
const FileIndexer = `COALESCE((SELECT d.indexer FROM download d WHERE d.id=CASE WHEN m.kind='series' THEN -f.src_id/1000 ELSE -f.src_id END),'')`

// FileBonuses renvoie, par fichier du média (media_file.id), le bonus de son indexeur : à ajouter au score affiché.
func FileBonuses(db *sql.DB, mediaID int64) map[int64]int {
	bonus, out := Bonuses(db), map[int64]int{}
	rows, err := db.Query(`SELECT f.id, `+FileIndexer+` FROM media_file f JOIN media m ON m.id=f.media_id WHERE m.id=?`, mediaID)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var indexer string
		if rows.Scan(&id, &indexer) == nil && bonus[indexer] != 0 {
			out[id] = bonus[indexer]
		}
	}
	return out
}

// Bonuses renvoie, par indexeur, le score bonus réglé (absent ou 0 : aucun).
func Bonuses(db *sql.DB) map[string]int {
	out := map[string]int{}
	var raw string
	if db.QueryRow(`SELECT json FROM arr_config WHERE app='sonarr' AND name='indexer'`).Scan(&raw) == nil {
		for _, i := range indexerList(raw) {
			out[i.Name] = i.Bonus
		}
	}
	return out
}

// Priorities renvoie, par indexeur, la priorité réglée (1 passe en premier). La liste des séries, celle que montre
// l'écran Indexeurs, l'emporte sur celle des films.
func Priorities(db *sql.DB) map[string]int {
	out := map[string]int{}
	for _, app := range []string{"radarr", "sonarr"} {
		var raw string
		var list []struct {
			Name     string `json:"name"`
			Priority int    `json:"priority"`
		}
		if db.QueryRow(`SELECT json FROM arr_config WHERE app=? AND name='indexer'`, app).Scan(&raw) != nil || json.Unmarshal([]byte(raw), &list) != nil {
			continue
		}
		for _, i := range list {
			out[i.Name] = i.Priority
		}
	}
	return out
}
