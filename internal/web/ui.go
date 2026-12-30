package web

import (
	"fmt"
	"html/template"
	"net/http"
	"strings"
	"unicode"

	"mediahub/internal/store"
)

// funcs : fonctions disponibles dans tous les gabarits.
func (s *Server) funcs() template.FuncMap {
	return template.FuncMap{
		"static": func(p string) string {
			if u, ok := s.assets.url[p]; ok {
				return u
			}
			return "/static/" + p
		},
		"icon":    s.icon,
		"ecrans":  launchScreens,
		"logosvg": logoSVG,
		"statut":  statut,
		// iconc : icône colorée par une classe d'état (ok, warn, err, info, neutre)
		"iconc": func(name, class string) template.HTML {
			return template.HTML(fmt.Sprintf(`<svg class="icone %s" aria-hidden="true"><use href="%s#%s"/></svg>`, template.HTMLEscapeString(class), s.assets.url["img/icones.svg"], template.HTMLEscapeString(name)))
		},
		"mediacell": mediaCell,
		"build":     s.build,
		// logo : la marque en couleur (même fichier que la favicon).
		"drapeau": func(code, nom string) template.HTML {
			return template.HTML(fmt.Sprintf(`<svg role="img" aria-label="%s" viewBox="0 0 30 20"><use href="%s#%s"/></svg>`, template.HTMLEscapeString(nom), s.assets.url["img/drapeaux.svg"], template.HTMLEscapeString(code)))
		},
		"logo": func() template.HTML {
			return template.HTML(fmt.Sprintf(`<img class="logo" src="%s" width="32" height="32" alt="" loading="eager" decoding="async">`, s.assets.url["img/icone.svg"]))
		},
		"iconl": func(name string) template.HTML {
			return template.HTML(fmt.Sprintf(`<svg class="icone icone-l" aria-hidden="true"><use href="%s#%s"/></svg>`, s.assets.url["img/icones.svg"], template.HTMLEscapeString(name)))
		},
		"poster": posterURL,
		// maj : une majuscule au début (textes de pastilles venus du code)
		"maj": func(v any) string {
			r := []rune(fmt.Sprint(v))
			if len(r) > 0 {
				r[0] = unicode.ToUpper(r[0])
			}
			return string(r)
		},
		"poster1": func(raw string) string { return posterURL(raw, 185) },
	}
}

// suggestions : résultats de la recherche en direct (barre de recherche globale) — fragment HTML.
func (s *Server) suggestions(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	pq := store.Plie(q)
	if len([]rune(pq)) < 2 {
		return
	}
	// au plus 4 résultats de la bibliothèque ; le lien « voir tous » porte le nombre total
	var total int
	_ = s.Store.DB.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM media WHERE instr(plie(title), ?) > 0`, pq).Scan(&total)
	rows, err := s.Store.DB.QueryContext(r.Context(), `SELECT id, title, year, kind, COALESCE((SELECT json_extract(j.value,'$.remoteUrl') FROM json_each(media.raw,'$.images') j WHERE json_extract(j.value,'$.coverType')='poster' LIMIT 1),'') FROM media WHERE instr(plie(title), ?) > 0 ORDER BY title LIMIT 4`, pq)
	if err != nil {
		http.Error(w, "recherche indisponible", http.StatusInternalServerError)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var title, kind, poster string
		var year *int64
		if rows.Scan(&id, &title, &year, &kind, &poster) != nil {
			continue
		}
		label, ic := "Film", "film"
		if kind == "series" {
			label, ic = "Série", "serie"
		}
		y := ""
		if year != nil && *year > 0 {
			y = fmt.Sprintf(" (%d)", *year)
		}
		thumb := `<span class="vignette vignette-vide"></span>`
		if poster != "" {
			thumb = fmt.Sprintf(`<img class="vignette" src="%s" width="92" height="138" alt="" loading="lazy" decoding="async">`, template.HTMLEscapeString(posterURL(poster, 92)))
		}
		fmt.Fprintf(w, `<a href="/media/%d"><span class="titre-ligne">%s<span class="nom">%s%s</span></span><span class="badge">%s%s</span></a>`, id, thumb, template.HTMLEscapeString(title), y, s.icon(ic), label)
	}
	q1, q2 := template.URLQueryEscaper(q), template.HTMLEscapeString(q)
	if total > 0 {
		fmt.Fprintf(w, `<a href="/bibliotheque?type=all&amp;q=%s"><span class="titre-ligne">%s<span>Voir tous les résultats de la bibliothèque</span><span class="compte">%d</span></span></a>`, q1, s.icon("bibliotheque"), total)
	}
	fmt.Fprintf(w, `<a href="/ajouter?type=series&amp;q=%s"><span class="titre-ligne">%s<span>Rechercher la série « %s »</span></span></a>`, q1, s.icon("serie"), q2)
	fmt.Fprintf(w, `<a href="/ajouter?type=movie&amp;q=%s"><span class="titre-ligne">%s<span>Rechercher le film « %s »</span></span></a>`, q1, s.icon("film"), q2)
}

// icon : une icône du sprite SVG.
func (s *Server) icon(name string) template.HTML {
	return template.HTML(fmt.Sprintf(`<svg class="icone" aria-hidden="true"><use href="%s#%s"/></svg>`, s.assets.url["img/icones.svg"], template.HTMLEscapeString(name)))
}

// mediaCell : cellule « média » des tableaux (affiche, titre lié à la fiche, précision dessous), comme dans la Bibliothèque.
func mediaCell(id int64, title, poster, detail string) template.HTML {
	thumb := `<span class="vignette vignette-carree vignette-vide"></span>`
	if poster != "" {
		thumb = fmt.Sprintf(`<img class="vignette vignette-carree" src="%s" width="92" height="138" alt="" loading="lazy" decoding="async">`, template.HTMLEscapeString(posterURL(poster, 92)))
	}
	d := ""
	if detail != "" {
		d = `<span class="detail">` + template.HTMLEscapeString(detail) + `</span>`
	}
	body := `<span class="nom-bloc"><span class="nom">` + template.HTMLEscapeString(title) + `</span>` + d + `</span>`
	if id > 0 {
		return template.HTML(fmt.Sprintf(`<a class="titre-ligne" href="/media/%d">%s%s</a>`, id, thumb, body))
	}
	return template.HTML(`<span class="titre-ligne">` + thumb + body + `</span>`)
}
