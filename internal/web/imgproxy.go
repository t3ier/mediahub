package web

import (
	"net/http"
	"net/url"
	"strings"

	"mediahub/internal/store"
)

// Les affiches viennent de sites tiers (TMDB, TheTVDB). La politique de sécurité n'autorise que les images du site
// lui-même : mediahub les télécharge une fois (internal/imgcache), les garde sur disque en WebP et les sert avec
// un cache navigateur long.

// posterURL transforme l'adresse d'origine en adresse locale (largeur : 92, 185 ou 342).
func posterURL(raw string, w int) string {
	if raw == "" {
		return ""
	}
	return "/img?w=" + itoa(w) + "&u=" + url.QueryEscape(raw)
}

func (s *Server) image(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	width := map[string]int{"92": 92, "185": 185, "342": 342, "780": 780, "1280": 1280, "1920": 1920}[r.URL.Query().Get("w")]
	if width == 0 {
		width = 342
	}
	p, err := s.Imgs.Get(r.Context(), r.URL.Query().Get("u"), width)
	if err != nil {
		s.Log.Debug("affiche indisponible", "err", err)
		http.NotFound(w, r)
		return
	}
	if strings.HasSuffix(p, ".webp") {
		w.Header().Set("Content-Type", "image/webp")
	}
	w.Header().Set("Cache-Control", "public, max-age=2592000, immutable")
	http.ServeFile(w, r, p)
}
