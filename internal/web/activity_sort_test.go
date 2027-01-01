package web

import (
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func TestSortQueue(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	mk := func() []dlRow {
		return []dlRow{
			{ID: 1, Title: "b", Target: "Zeta", State: "downloading", HasPct: true, Pct: 40, Bytes: 300, At: t0},
			{ID: 2, Title: "a", Target: "Alpha", State: "failed", Bytes: 100, At: t0.Add(time.Hour)},
			{ID: 3, Title: "c", Target: "Mu", State: "downloading", HasPct: true, Pct: 90, Bytes: 200, At: t0.Add(2 * time.Hour)},
			{ID: 4, Title: "d", Target: "Beta", State: "grabbed", Bytes: 50, At: t0.Add(-time.Hour)},
		}
	}
	ids := func(r []dlRow) string {
		s := ""
		for _, x := range r {
			s += string(rune('0' + x.ID))
		}
		return s
	}
	for _, c := range []struct{ q, want string }{
		{"", "3142"},                        // défaut : par état, ce qui bouge d'abord
		{"tri=date&sens=asc", "4123"},       // les plus anciens d'abord
		{"tri=avancement", "3142"},          // 90 %, 40 %, puis sans avancement (récent d'abord)
		{"tri=avancement&sens=asc", "1342"}, // 40 %, 90 %, puis sans avancement
		{"tri=nom", "2134"},                 // a b c d : 2,1,3,4
		{"tri=etat", "3142"},                // en cours (3 puis 1), lancé (4), échec (2)
		{"tri=inconnu&sens=asc", "3142"},    // tri inconnu : défaut
	} {
		r := mk()
		qs, _ := url.ParseQuery(c.q)
		heads, _ := sortQueue(r, qs)
		if got := ids(r); got != c.want {
			t.Errorf("%q : ordre %s, attendu %s", c.q, got, c.want)
		}
		if len(heads) != len(queueSorts) {
			t.Fatalf("en-têtes : %d", len(heads))
		}
	}
	// le lien d'une colonne déjà triée inverse le sens
	r := mk()
	heads, label := sortQueue(r, url.Values{"tri": {"avancement"}, "sens": {"desc"}})
	var h colHead
	for _, c := range heads {
		if c.Label == "Avancement" {
			h = c
		}
	}
	if label != "Avancement" || h.Dir != "desc" || h.URL != "/activite?tri=avancement&sens=asc" {
		t.Errorf("lien de tri : %+v (%s)", h, label)
	}
}

// Manquants : par défaut par état décroissant (flèche vers le bas), les manquants d'abord, les plus récents en tête.
func TestSortMissing(t *testing.T) {
	for _, c := range []struct{ q, want, dir string }{
		{"", "bdac", "desc"},
		{"&tri=inconnu", "bdac", "desc"},
		{"&tri=etat&sens=desc", "bdac", "desc"},
		{"&tri=etat&sens=asc", "acbd", "asc"},
		{"&tri=titre&sens=asc", "abcd", ""},
		{"&etat=manquant", "bd", "desc"},
	} {
		d := activityData{Missing: []wantRow{{Title: "a", Queued: true}, {Title: "b"}, {Title: "c", Queued: true}, {Title: "d"}}}
		sortMissing(&d, httptest.NewRequest("GET", "/activite?onglet=manquants"+c.q, nil))
		got := ""
		for _, x := range d.Missing {
			got += x.Title
		}
		if got != c.want || d.Sorts[1].Dir != c.dir {
			t.Errorf("%q : ordre %s, flèche %q ; attendu %s, %q", c.q, got, d.Sorts[1].Dir, c.want, c.dir)
		}
	}
	// filtrer garde le tri par défaut, et un clic sur « État » inverse
	d := activityData{}
	sortMissing(&d, httptest.NewRequest("GET", "/activite?onglet=manquants", nil))
	if d.Chips[1].URL != "/activite?etat=file&onglet=manquants&sens=desc&tri=etat" || d.Sorts[1].URL != "/activite?onglet=manquants&sens=asc&tri=etat" {
		t.Errorf("liens : %s, %s", d.Chips[1].URL, d.Sorts[1].URL)
	}
}
