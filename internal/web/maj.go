package web

import (
	"context"
	"net/http"
	"time"

	"mediahub/internal/jobs"
	"mediahub/internal/store"
	"mediahub/internal/update"
)

const majMax = 20 * time.Minute

// majData : ce que la ligne « Mise à jour » des Réglages affiche.
type majData struct {
	Configured, CanInstall, Running bool
	Latest                          string // version plus récente que celle qui tourne ; vide sinon
	Failed                          string // échec de la dernière installation
}

func (s *Server) majState() (m majData) {
	m.Configured = s.Cfg.Update.Repo != ""
	if !m.Configured {
		return m
	}
	st := update.ReadStatus()
	m.CanInstall = update.Installed()
	// Une installation interrompue (coupure, délai dépassé) ne bloque pas le bouton indéfiniment.
	m.Running = st.State == "running" && time.Since(st.At) < majMax || update.Pending(s.Cfg.DataDir, majMax)
	if latest, _, _ := s.Store.Setting(jobs.UpdateLatestKey); update.Newer(latest, s.Version) {
		m.Latest = latest
		if st.State == "failed" && (st.Tag == latest || st.Tag == "") { // sans version : réglage ou jeton en cause
			m.Failed = st.Message
		}
	}
	return m
}

// majCheck cherche tout de suite une nouvelle version.
func (s *Server) majCheck(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	if s.Search == nil {
		redirectMsg(w, r, "/reglages", "Vérification impossible pour le moment.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if err := s.Search.CheckUpdate(ctx); err != nil {
		redirectMsg(w, r, "/reglages", "Vérification impossible : "+err.Error())
		return
	}
	if m := s.majState(); m.Latest != "" {
		redirectMsg(w, r, "/reglages", "Version "+m.Latest+" disponible.")
		return
	}
	redirectMsg(w, r, "/reglages", "mediahub est à jour.")
}

// majInstall demande l'installation de la dernière version.
func (s *Server) majInstall(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	m := s.majState()
	switch {
	case m.Latest == "" || !m.CanInstall:
		redirectMsg(w, r, "/reglages", "Aucune mise à jour à installer.")
	case m.Running:
		redirectMsg(w, r, "/reglages", "La mise à jour est déjà en cours.")
	default:
		if err := update.Request(s.Cfg.DataDir); err != nil {
			redirectMsg(w, r, "/reglages", "Demande impossible : "+err.Error())
			return
		}
		s.logHistory("system", 0, "update_requested", m.Latest, "")
		redirectMsg(w, r, "/reglages", "Mise à jour demandée.")
	}
}
