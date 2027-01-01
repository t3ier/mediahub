package web

import (
	"strings"
	"testing"
	"time"
)

func TestParseSystemCounters(t *testing.T) {
	idle, total, ok := parseCPU("cpu  100 10 50 800 40 0 0 0 0 0\ncpu0 1 2 3 4\n")
	if !ok || idle != 840 || total != 1000 {
		t.Fatalf("cpu : idle=%d total=%d ok=%v", idle, total, ok)
	}
	if _, _, ok := parseCPU("rien"); ok {
		t.Fatal("ligne invalide acceptée")
	}
	tot, av, ok := parseMem("MemTotal:        8000000 kB\nMemFree: 1 kB\nMemAvailable:    2000000 kB\n")
	if !ok || tot != 8000000*1024 || av != 2000000*1024 {
		t.Fatalf("mémoire : %d %d", tot, av)
	}
	rx, tx := parseNet(`Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo: 999 1 0 0 0 0 0 0 999 1 0 0 0 0 0 0
  eth0: 1000 10 0 0 0 0 0 0 400 5 0 0 0 0 0 0
 veth1: 777 1 0 0 0 0 0 0 777 1 0 0 0 0 0 0
docker0: 555 1 0 0 0 0 0 0 555 1 0 0 0 0 0 0
`)
	if rx != 1000 || tx != 400 {
		t.Fatalf("réseau (lo et interfaces virtuelles exclus) : %d %d", rx, tx)
	}
}

func TestMetricsRingSample(t *testing.T) {
	var m metricsRing
	t0 := time.Now()
	m.sample(sysCounters{idle: 0, total: 0, rx: 0, tx: 0, at: t0}, sysCounters{idle: 750, total: 1000, rx: 10000, tx: 5000, at: t0.Add(5 * time.Second)})
	if len(m.pts) != 1 || m.pts[0].CPU != 25 || m.pts[0].Rx != 2000 || m.pts[0].Tx != 1000 {
		t.Fatalf("point : %+v", m.pts)
	}
	for i := 0; i < metricsKeep+10; i++ {
		m.sample(sysCounters{at: t0}, sysCounters{total: 1, idle: 1, at: t0.Add(time.Second)})
	}
	if len(m.pts) != metricsKeep {
		t.Fatalf("historique non borné : %d", len(m.pts))
	}
}

func TestActivityShowsLoadCharts(t *testing.T) {
	e := setup(t)
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	// les graphiques sont visibles au-dessus des onglets, donc sur chaque tableau, et un seul jeu d'infobulles est géré
	for _, tab := range []string{"", "?onglet=historique", "?onglet=blocklist", "?onglet=manquants"} {
		resp, _ := e.cli.Get(e.srv.URL + "/activite" + tab)
		b := e.body(t, resp)
		for _, k := range []string{"cpu", "mem", "rx", "tx"} {
			if !strings.Contains(b, `data-ligne="`+k+`"`) || !strings.Contains(b, `data-val="`+k+`"`) {
				t.Fatalf("onglet %q : courbe ou valeur %s absente du graphique", tab, k)
			}
		}
		if i, j := strings.Index(b, "data-metriques"), strings.Index(b, `<nav class="tabs`); i < 0 || j < 0 || i > j {
			t.Fatalf("onglet %q : les graphiques doivent précéder les onglets", tab)
		}
		if !strings.Contains(b, "−15 min") || metricsKeep*metricsEvery < 15*time.Minute {
			t.Error("le graphique couvre 15 minutes, gardées par le serveur")
		}
		if !strings.Contains(b, `class="card metrique"`) {
			t.Fatalf("onglet %q : ligne défilante (téléphone) attendue", tab)
		}
	}
	resp, _ := e.cli.Get(e.srv.URL + "/activite/metriques")
	if b := e.body(t, resp); resp.StatusCode != 200 || !strings.Contains(b, `"points"`) {
		t.Fatalf("métriques : %d %s", resp.StatusCode, b)
	}
}

// Les pages à onglets, filtres ou navigation échangent un bloc au lieu de recharger la page.
func TestPartialBlocks(t *testing.T) {
	e := setup(t)
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	for path, want := range map[string]string{
		"/activite":            `id="activite" class="pile" data-partiel>`,
		"/bibliotheque":        `id="bibliotheque" class="pile" data-partiel>`,
		"/ajouter?type=series": `id="ajouter" class="pile" data-partiel="liens">`,
	} {
		resp, _ := e.cli.Get(e.srv.URL + path)
		if b := e.body(t, resp); !strings.Contains(b, want) {
			t.Errorf("%s : bloc partiel %q absent", path, want)
		}
	}
}

func TestSpeedText(t *testing.T) {
	for b, want := range map[int64]string{4194304: "4,0 Mo/s", 300000: "0,3 Mo/s", 12582912: "12,0 Mo/s", 900: "0,0 Mo/s"} {
		if got := speedText(b); got != want {
			t.Errorf("speedText(%d) = %q, attendu %q", b, got, want)
		}
	}
}
