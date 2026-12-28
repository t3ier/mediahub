package web

import (
	"context"
	"strconv"
	"sync"
	"time"

	"mediahub/internal/tmdb"
)

// Recommandations du carrousel : des films récents absents de la bibliothèque. La liste de TMDB est gardée douze heures
// (dix minutes après un échec) pour que l'accueil ne dépende pas de lui à chaque ouverture.
type recoCache struct {
	mu   sync.Mutex
	byID map[string]recoEntry
}

type recoEntry struct {
	until   time.Time
	hits    []tmdb.Hit
	loading bool
}

// cached : la liste de clé key telle qu'elle est en mémoire, sans jamais attendre TMDB. Absente ou de plus de douze
// heures (dix minutes après un échec), elle est relue en arrière-plan pour les ouvertures suivantes.
func (s *Server) cachedHits(key string, load func(context.Context, *tmdb.Client) ([]tmdb.Hit, error)) []tmdb.Hit {
	s.reco.mu.Lock()
	defer s.reco.mu.Unlock()
	e := s.reco.byID[key]
	if e.loading || time.Now().Before(e.until) {
		return e.hits
	}
	c := s.tmdbClient()
	if c == nil {
		return nil
	}
	if s.reco.byID == nil {
		s.reco.byID = map[string]recoEntry{}
	}
	e.loading = true
	s.reco.byID[key] = e
	go func(old []tmdb.Hit) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		hits, err := load(ctx, c)
		next := recoEntry{until: time.Now().Add(12 * time.Hour), hits: hits}
		if err != nil {
			s.Log.Warn("recommandations TMDB", "err", err)
			next = recoEntry{until: time.Now().Add(10 * time.Minute), hits: old}
		}
		s.reco.mu.Lock()
		s.reco.byID[key] = next
		s.reco.mu.Unlock()
	}(e.hits)
	return e.hits
}

func (s *Server) recentHits() []tmdb.Hit {
	now := time.Now()
	return s.cachedHits("recent", func(ctx context.Context, c *tmdb.Client) ([]tmdb.Hit, error) {
		return c.Recent(ctx, now.AddDate(0, -8, 0).Format("2006-01-02"), now.Format("2006-01-02"))
	})
}

func (s *Server) popularHits(kind string, genre int) []tmdb.Hit {
	return s.cachedHits(kind+strconv.Itoa(genre), func(ctx context.Context, c *tmdb.Client) ([]tmdb.Hit, error) {
		return c.Popular(ctx, kind, genre)
	})
}

// prefetchReco prépare les listes au démarrage, pour que la première ouverture de l'accueil les ait déjà.
func (s *Server) prefetchReco() {
	s.recentHits()
	for _, ids := range genreIDs {
		for i, kind := range []string{"movie", "series"} {
			if ids[i] != 0 {
				s.popularHits(kind, ids[i])
			}
		}
	}
}

func (s *Server) owned(ctx context.Context, h tmdb.Hit) bool {
	var have int
	return s.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM media WHERE kind=? AND tmdb_id=?`, h.Kind, h.ID).Scan(&have) != nil || have > 0
}

func addURL(h tmdb.Hit) string {
	return "/ajouter?type=" + h.Kind + "&tmdb=" + strconv.Itoa(h.ID)
}

// genreIDs : identifiants TMDB (film, série) de chaque thème ; 0 : TMDB n'a pas ce genre pour ce type.
var genreIDs = map[string][2]int{"Action": {28, 10759}, "Comedy": {35, 35}, "Thriller": {53, 0}, "Science Fiction": {878, 10765},
	"Adventure": {12, 10759}, "Crime": {80, 80}, "Animation": {16, 16}, "Fantasy": {14, 10765}, "Drama": {18, 18},
	"War": {10752, 10768}, "History": {36, 0}, "Horror": {27, 0}, "Romance": {10749, 0}, "Mystery": {9648, 9648}, "Western": {37, 37}}

// discover : n films et séries populaires d'un genre, en alternance, absents de la bibliothèque.
func (s *Server) discover(ctx context.Context, genre string, n, day int) (out []posterRow) {
	var lists [2][]posterRow
	for i, kind := range []string{"movie", "series"} {
		id := genreIDs[genre][i]
		if id == 0 {
			continue
		}
		hits := s.popularHits(kind, id)
		for k := range hits {
			h := hits[(day*n+k)%len(hits)]
			if len(lists[i]) < n && !s.owned(ctx, h) {
				lists[i] = append(lists[i], posterRow{Title: h.Title, Poster: h.Poster, Add: addURL(h)})
			}
		}
	}
	for k := 0; len(out) < n && (k < len(lists[0]) || k < len(lists[1])); k++ {
		for i := range lists {
			if k < len(lists[i]) && len(out) < n {
				out = append(out, lists[i][k])
			}
		}
	}
	return out
}

// recommended : n films à proposer, différents chaque jour, qui ne sont pas dans la bibliothèque.
func (s *Server) recommended(ctx context.Context, n, day int) (out []heroRow) {
	hits := s.recentHits()
	for i := 0; i < len(hits) && len(out) < n; i++ {
		h := hits[(day*n+i)%len(hits)]
		if s.owned(ctx, h) {
			continue
		}
		var sub string
		if h.Year > 0 {
			sub = strconv.Itoa(h.Year)
		}
		out = append(out, heroRow{Title: h.Title, Sub: sub, Image: h.Backdrop, Href: addURL(h)})
	}
	return out
}

// mixHeroes alterne les sorties de la bibliothèque et les recommandations (moitié chacune, complétée par la
// bibliothèque quand les recommandations manquent).
func mixHeroes(own, reco []heroRow) (out []heroRow) {
	for i := 0; len(out) < heroMax && (i < len(own) || i < len(reco)); i++ {
		if i < len(own) {
			out = append(out, own[i])
		}
		if i < len(reco) && len(out) < heroMax {
			out = append(out, reco[i])
		}
	}
	return out
}
