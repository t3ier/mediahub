package web

// File d'attente d'Activité : états en direct, filtres, recherche, résumé et pagination. Tout se calcule sur la file
// entière (l'avancement vient de qBittorrent), seule la page demandée est affichée.

import (
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"mediahub/internal/store"
)

type chip struct {
	Label, URL string
	N          int
	Active     bool
}

var queueGroups = []struct{ Key, Label string }{
	{"", "Tout"}, {"actifs", "Actifs"}, {"attente", "En attente"}, {"termines", "Terminés"}, {"problemes", "Problèmes"},
}

// queueGroup classe une ligne pour les filtres.
func queueGroup(x dlRow) string {
	switch {
	case x.State == "failed" || x.State == "quarantine":
		return "problemes"
	case x.State == "completed" || (x.HasPct && x.Pct >= 100):
		return "termines"
	case x.Speed != "" && !x.Paused:
		return "actifs"
	}
	return "attente"
}

// filterQueue applique ?etat= et ?q= et garde tout ce qui correspond. Les liens de tri conservent les filtres.
func filterQueue(d *activityData, r *http.Request) {
	qs := r.URL.Query()
	d.Filter, d.Q = qs.Get("etat"), strings.TrimSpace(qs.Get("q"))
	keep := url.Values{}
	for _, k := range []string{"tri", "sens", "q"} {
		if v := strings.TrimSpace(qs.Get(k)); v != "" {
			keep.Set(k, v)
		}
	}
	count := map[string]int{}
	var shown []dlRow
	want := store.Plie(d.Q)
	for _, x := range d.Queue {
		if want != "" && !strings.Contains(store.Plie(x.Target+" "+x.Title), want) {
			continue
		}
		g := queueGroup(x)
		count[""]++
		count[g]++
		if d.Filter == "" || d.Filter == g {
			shown = append(shown, x)
		}
	}
	for _, g := range queueGroups {
		if g.Key != "" && count[g.Key] == 0 && d.Filter != g.Key {
			continue
		}
		v := url.Values{}
		for k := range keep {
			v.Set(k, keep.Get(k))
		}
		if g.Key != "" {
			v.Set("etat", g.Key)
		}
		u := "/activite"
		if len(v) > 0 {
			u += "?" + v.Encode()
		}
		d.Chips = append(d.Chips, chip{g.Label, u, count[g.Key], d.Filter == g.Key})
	}
	if d.Filter != "" {
		keep.Set("etat", d.Filter)
		for i := range d.Sorts {
			d.Sorts[i].URL += "&etat=" + url.QueryEscape(d.Filter)
		}
	}
	if d.Q != "" {
		for i := range d.Sorts {
			d.Sorts[i].URL += "&q=" + url.QueryEscape(d.Q)
		}
	}
	d.Queue = shown
}

// scopeText : « saison 3, épisode 7 », « saison 1, épisodes 1 à 4, 6 », « saison 2 complète ».
func scopeText(season int, eps []int) string {
	s := fmt.Sprintf("S%02d", season)
	if len(eps) == 0 {
		return s
	}
	var out []string
	for i := 0; i < len(eps); {
		j := i
		for j+1 < len(eps) && eps[j+1] == eps[j]+1 {
			j++
		}
		if j > i {
			out = append(out, fmt.Sprintf("%sE%02d–E%02d", s, eps[i], eps[j]))
		} else {
			out = append(out, fmt.Sprintf("%sE%02d", s, eps[i]))
		}
		i = j + 1
	}
	return strings.Join(out, " ")
}

// sortMissing applique ?etat= (en file, manquant) et ?tri= (titre, état) à l'onglet « Manquants ». Par défaut :
// par état décroissant, les manquants avant ceux en file, les plus récents en tête de chaque groupe.
func sortMissing(d *activityData, r *http.Request) {
	qs := r.URL.Query()
	etat, tri, ordre := qs.Get("etat"), qs.Get("tri"), qs.Get("sens")
	if tri != "titre" && tri != "etat" {
		tri, ordre = "etat", "desc"
	}
	desc := ordre == "desc"
	link := func(etat, tri, sens string) string {
		v := url.Values{"onglet": {"manquants"}}
		for k, x := range map[string]string{"etat": etat, "tri": tri, "sens": sens} {
			if x != "" {
				v.Set(k, x)
			}
		}
		return "/activite?" + v.Encode()
	}
	var shown []wantRow
	n := map[string]int{"": len(d.Missing)}
	for _, x := range d.Missing {
		g := "manquant"
		if x.Queued {
			g = "file"
		}
		n[g]++
		if etat == "" || etat == g {
			shown = append(shown, x)
		}
	}
	for _, g := range []struct{ Key, Label string }{{"", "Tout"}, {"file", "En file"}, {"manquant", "Manquant"}} {
		d.Chips = append(d.Chips, chip{g.Label, link(g.Key, tri, ordre), n[g.Key], etat == g.Key})
	}
	less := map[string]func(a, b wantRow) bool{
		"titre": func(a, b wantRow) bool { return strings.ToLower(a.Title) < strings.ToLower(b.Title) },
		"etat":  func(a, b wantRow) bool { return a.Queued && !b.Queued },
	}
	for _, c := range []struct{ Key, Label string }{{"titre", "Titre"}, {"etat", "État"}} {
		h, sens := colHead{Label: c.Label}, "asc"
		if c.Key == tri {
			if h.Dir = "asc"; desc {
				h.Dir = "desc"
			} else {
				sens = "desc"
			}
			d.SortLabel = c.Label
		}
		h.URL = link(etat, c.Key, sens)
		d.Sorts = append(d.Sorts, h)
	}
	if f := less[tri]; f != nil {
		sort.SliceStable(shown, func(i, j int) bool {
			if desc {
				i, j = j, i
			}
			return f(shown[i], shown[j])
		})
	}
	d.Filter, d.Missing = etat, shown
}

// backToMissing revient aux manquants tels qu'on les regardait (tri, filtre), avec un message.
func backToMissing(w http.ResponseWriter, r *http.Request, msg string) {
	v := url.Values{}
	if u, err := url.Parse(r.Referer()); err == nil && u.Path == "/activite" {
		v = u.Query()
	}
	v.Set("onglet", "manquants")
	if v.Del("m"); msg != "" {
		v.Set("m", msg)
	}
	http.Redirect(w, r, "/activite?"+v.Encode(), http.StatusSeeOther)
}

// backToQueue revient à la file telle qu'on la regardait (tri, filtre, page), avec un message.
func backToQueue(w http.ResponseWriter, r *http.Request, msg string) {
	v := url.Values{}
	if u, err := url.Parse(r.Referer()); err == nil && u.Path == "/activite" && u.Query().Get("onglet") == "" {
		v = u.Query()
	}
	if v.Del("m"); msg != "" {
		v.Set("m", msg)
	}
	http.Redirect(w, r, "/activite?"+v.Encode(), http.StatusSeeOther)
}
