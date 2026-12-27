package web

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"mediahub/internal/addmedia"
	"mediahub/internal/fr"
	"mediahub/internal/importer"
)

// extraChecks : contrôles de santé équivalents à ceux de Sonarr/Radarr (client, indexeurs, dossiers, disque, quarantaine).
func (s *Server) extraChecks(ctx context.Context, add func(name, status, class, detail string)) {
	// client de téléchargement
	if s.Auto != nil && s.Auto() != nil && s.Auto().Q != nil {
		cctx, cancel := context.WithTimeout(ctx, 6*time.Second)
		_, err := s.Auto().Q.List(cctx, s.Cfg.Automation.CategoryMovie)
		cancel()
		if err != nil {
			add("qBittorrent", "Injoignable", "err", err.Error())
		} else {
			add("qBittorrent", "OK", "ok", "connexion et identification réussies")
		}
	} else {
		add("qBittorrent", "Non configuré", "warn", "l'automatisation n'est pas active")
	}
	// indexeurs : erreurs des dernières 24 h
	rows, err := s.Store.DB.Query(`SELECT indexer, SUM(requests), SUM(errors), MAX(last_error) FROM indexer_stat WHERE day >= date('now','-1 day') GROUP BY indexer ORDER BY indexer`)
	if err == nil {
		any1 := false
		for rows.Next() {
			var name, last string
			var req, errs int
			if rows.Scan(&name, &req, &errs, &last) != nil {
				continue
			}
			any1 = true
			switch {
			case req > 0 && errs >= req:
				add("Indexeur "+name, "En échec", "err", fmt.Sprintf("%d erreur(s) sur %d requête(s) en 24 h : %s", errs, req, fr.Explain(name, last)))
			case errs > 0:
				add("Indexeur "+name, "Instable", "warn", fmt.Sprintf("%d erreur(s) sur %d requête(s) en 24 h : %s", errs, req, fr.Explain(name, last)))
			default:
				add("Indexeur "+name, "OK", "ok", fmt.Sprintf("%d requête(s) en 24 h", req))
			}
		}
		rows.Close()
		if !any1 {
			add("Indexeurs", "Aucune activité", "warn", "aucune requête dans les dernières 24 h")
		}
	}
	// dossiers racines
	for _, p := range addmedia.Roots(s.Store.DB) {
		if _, err := os.Stat(p); err != nil {
			add("Dossier racine "+p, "Introuvable", "err", "absent ou non monté")
			continue
		}
		if pb := importer.VolumeProblem(p); pb != "" {
			add("Dossier racine "+p, "Inutilisable", "err", pb+" : les chiffres d'espace ne sont pas fiables")
			continue
		}
		if free, total, ok := importer.Space(p); ok && total > 0 {
			pct := 100 * (total - free) / total
			switch {
			case free < 20<<30:
				add("Espace disque "+p, "Critique", "err", fmt.Sprintf("%s libres seulement", humanSize(int64(free))))
			case pct > 90:
				add("Espace disque "+p, "Faible", "warn", fmt.Sprintf("%d %% utilisés, %s libres", pct, humanSize(int64(free))))
			}
		}
	}
	// quarantaine
	var q int
	_ = s.Store.DB.QueryRow(`SELECT COUNT(*) FROM download WHERE state='quarantine'`).Scan(&q)
	if q > 0 {
		add("Imports en quarantaine", fmt.Sprintf("%d", q), "warn", "des téléchargements attendent une décision (onglet Activité)")
	}
	// épisodes divergents (numérotation TMDB ≠ bibliothèque)
	if v, ok, _ := s.Store.Setting("numbering.pending"); ok && v != "" {
		add("Passage à la numérotation TMDB", "En attente", "info", abrege(v))
	}
	if v, ok, _ := s.Store.Setting("episodes.divergent"); ok && v != "" {
		add("Numérotation des séries", "Divergente", "warn", abrege(v))
	}
}

// duree dit une durée en une seule unité, la plus grande qui convient.
func duree(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "moins d'une minute"
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h", int(d.Hours()))
	}
	return fmt.Sprintf("%d jours", int(d.Hours()/24))
}

// abrege ramène une liste « Série (motif), Série (motif)… » à ses trois premières entrées et au nombre des autres.
func abrege(v string) string {
	p := strings.Split(v, "), ")
	if len(p) <= 3 {
		return v
	}
	return fmt.Sprintf("%s) et %d autres", strings.Join(p[:3], "), "), len(p)-3)
}
