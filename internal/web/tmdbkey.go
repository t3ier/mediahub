package web

import (
	"context"
	"net/http"
	"regexp"
	"strings"
	"time"

	"mediahub/internal/store"
	"mediahub/internal/tmdb"
)

// TMDBKeySetting : clé API TMDB enregistrée depuis l'interface. Elle reste dans la base du serveur : jamais réaffichée, jamais
// écrite dans le journal ni dans l'historique.
const TMDBKeySetting = "tmdb.key"

var tmdbKeyForm = regexp.MustCompile(`^[0-9a-fA-F]{32}$`)

func (s *Server) tmdbForm(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	saved, _, _ := s.Store.Setting(TMDBKeySetting)
	s.render(w, "tmdb", http.StatusOK, view{Title: "Clé TMDB", User: sess.UserName, CSRF: sess.CSRF, Flash: r.URL.Query().Get("m"),
		Data: map[string]any{"Saved": saved != "", "File": saved == "" && s.tmdbClient() != nil}})
}

func (s *Server) tmdbSave(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	const back = "/reglages/tmdb"
	if r.PostFormValue("retirer") == "1" {
		if err := s.Store.SetSetting(TMDBKeySetting, ""); err != nil {
			redirectMsg(w, r, back, "Non retirée : "+err.Error())
			return
		}
		s.logHistory("system", 0, "config_edit", "", "clé TMDB retirée")
		redirectMsg(w, r, back, "")
		return
	}
	key := strings.TrimSpace(r.PostFormValue("cle"))
	if !tmdbKeyForm.MatchString(key) {
		redirectMsg(w, r, back, "Non enregistrée : une clé API TMDB (v3) compte 32 caractères, chiffres et lettres de a à f.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if err := tmdb.New(key).Check(ctx); err != nil {
		redirectMsg(w, r, back, "Non enregistrée, erreur : "+err.Error()+".")
		return
	}
	if err := s.Store.SetSetting(TMDBKeySetting, key); err != nil {
		redirectMsg(w, r, back, "Non enregistrée : "+err.Error())
		return
	}
	s.logHistory("system", 0, "config_edit", "", "clé TMDB changée")
	redirectMsg(w, r, back, "Clé vérifiée et enregistrée.")
}
