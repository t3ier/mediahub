package web

// File d'attente d'Activité : états en direct, filtres, recherche, résumé et pagination. Tout se calcule sur la file
// entière (l'avancement vient de qBittorrent), seule la page demandée est affichée.

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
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

// filterQueue applique ?etat= et ?q= puis ne garde que la page demandée. Les liens de tri et de page conservent les filtres.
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
	want := strings.ToLower(d.Q)
	for _, x := range d.Queue {
		if want != "" && !strings.Contains(strings.ToLower(x.Target+" "+x.Title), want) {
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
	base := "/activite"
	if len(keep) > 0 {
		base += "?" + keep.Encode()
	}
	off := d.paginate(r, len(shown), base)
	d.Queue = shown[min(off, len(shown)):min(off+activityPage, len(shown))]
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

// backToQueue revient à la file telle qu'on la regardait (tri, filtre, page), avec un message.
func backToQueue(w http.ResponseWriter, r *http.Request, msg string) {
	v := url.Values{}
	if u, err := url.Parse(r.Referer()); err == nil && u.Path == "/activite" && u.Query().Get("onglet") == "" {
		v = u.Query()
	}
	v.Set("m", msg)
	http.Redirect(w, r, "/activite?"+v.Encode(), http.StatusSeeOther)
}
