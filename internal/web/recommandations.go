package web

import (
	"context"
	"net/url"
	"strconv"
	"sync"
	"time"

	"mediahub/internal/tmdb"
)

// Recommandations du carrousel : des films récents absents de la bibliothèque. La liste de TMDB est gardée douze heures
// (dix minutes après un échec) pour que l'accueil ne dépende pas de lui à chaque ouverture.
type recoCache struct {
	mu    sync.Mutex
	until time.Time
	hits  []tmdb.Hit
}

func (s *Server) recoHits(ctx context.Context, now time.Time) []tmdb.Hit {
	s.reco.mu.Lock()
	defer s.reco.mu.Unlock()
	if now.Before(s.reco.until) {
		return s.reco.hits
	}
	c := s.tmdbClient()
	if c == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	hits, err := c.Recent(ctx, now.AddDate(0, -8, 0).Format("2006-01-02"), now.Format("2006-01-02"))
	if err != nil {
		s.Log.Warn("recommandations TMDB", "err", err)
		s.reco.until = now.Add(10 * time.Minute)
		return s.reco.hits
	}
	s.reco.hits, s.reco.until = hits, now.Add(12*time.Hour)
	return hits
}

// recommended : n films à proposer, différents chaque jour, qui ne sont pas dans la bibliothèque.
func (s *Server) recommended(ctx context.Context, n, day int) (out []heroRow) {
	hits := s.recoHits(ctx, time.Now())
	for i := 0; i < len(hits) && len(out) < n; i++ {
		h := hits[(day*n+i)%len(hits)]
		var have int
		if s.Store.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM media WHERE kind='movie' AND tmdb_id=?`, h.ID).Scan(&have) != nil || have > 0 {
			continue
		}
		sub := "À ajouter"
		if h.Year > 0 {
			sub += " · " + strconv.Itoa(h.Year)
		}
		out = append(out, heroRow{Title: h.Title, Sub: sub, Image: h.Backdrop, Href: "/ajouter?type=movie&q=" + url.QueryEscape(h.Title)})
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
