package web

import (
	"encoding/json"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"mediahub/internal/store"
)

// Charge du serveur (graphiques de la page Activité) : un échantillon toutes les 5 secondes (processeur, mémoire, réseau),
// gardé un peu plus que les 15 minutes affichées. La mesure démarre à la première ouverture de la page ; elle lit /proc (Linux) et reste vide ailleurs.

const (
	metricsEvery = 5 * time.Second
	metricsKeep  = 192 // 16 minutes : les 15 affichées, et une marge
)

type metricPoint struct {
	T   int64   `json:"t"`   // millisecondes Unix
	CPU float64 `json:"cpu"` // % du processeur utilisé
	Mem float64 `json:"mem"` // % de la mémoire utilisée
	Rx  float64 `json:"rx"`  // octets/s reçus
	Tx  float64 `json:"tx"`  // octets/s envoyés
}

type metricsRing struct {
	once     sync.Once
	mu       sync.Mutex
	pts      []metricPoint
	memTotal int64
}

type sysCounters struct {
	idle, total uint64
	rx, tx      uint64
	at          time.Time
}

// parseCPU : temps inactif et total de la première ligne de /proc/stat.
func parseCPU(stat string) (idle, total uint64, ok bool) {
	line, _, _ := strings.Cut(stat, "\n")
	f := strings.Fields(line)
	if len(f) < 6 || f[0] != "cpu" {
		return 0, 0, false
	}
	for i, v := range f[1:] {
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			return 0, 0, false
		}
		if i < 8 { // user nice system idle iowait irq softirq steal (guest est déjà compté dans user)
			total += n
		}
		if i == 3 || i == 4 {
			idle += n
		}
	}
	return idle, total, true
}

// parseMem : mémoire totale et disponible (octets) de /proc/meminfo.
func parseMem(info string) (total, avail int64, ok bool) {
	for _, l := range strings.Split(info, "\n") {
		k, v, found := strings.Cut(l, ":")
		if !found {
			continue
		}
		f := strings.Fields(v)
		if len(f) == 0 {
			continue
		}
		n, err := strconv.ParseInt(f[0], 10, 64)
		if err != nil {
			continue
		}
		switch k {
		case "MemTotal":
			total = n * 1024
		case "MemAvailable":
			avail = n * 1024
		}
	}
	return total, avail, total > 0 && avail > 0
}

// parseNet : octets reçus et envoyés de /proc/net/dev, hors boucle locale et interfaces virtuelles des conteneurs
// (leur trafic passe déjà par la carte réseau : on le compterait deux fois).
func parseNet(dev string) (rx, tx uint64) {
	for _, l := range strings.Split(dev, "\n") {
		name, rest, found := strings.Cut(l, ":")
		if !found {
			continue
		}
		name = strings.TrimSpace(name)
		if name == "lo" || strings.HasPrefix(name, "veth") || strings.HasPrefix(name, "docker") || strings.HasPrefix(name, "br-") {
			continue
		}
		f := strings.Fields(rest)
		if len(f) < 9 {
			continue
		}
		a, e1 := strconv.ParseUint(f[0], 10, 64)
		b, e2 := strconv.ParseUint(f[8], 10, 64)
		if e1 == nil && e2 == nil {
			rx += a
			tx += b
		}
	}
	return
}

func readCounters() (c sysCounters, ok bool) {
	stat, err := os.ReadFile("/proc/stat")
	if err != nil {
		return c, false
	}
	var okCPU bool
	if c.idle, c.total, okCPU = parseCPU(string(stat)); !okCPU {
		return c, false
	}
	if dev, err := os.ReadFile("/proc/net/dev"); err == nil {
		c.rx, c.tx = parseNet(string(dev))
	}
	c.at = time.Now()
	return c, true
}

func (m *metricsRing) sample(prev, cur sysCounters) {
	dt := cur.at.Sub(prev.at).Seconds()
	if dt <= 0 {
		return
	}
	p := metricPoint{T: cur.at.UnixMilli()}
	if dtot := float64(cur.total - prev.total); dtot > 0 {
		p.CPU = 100 * (1 - float64(cur.idle-prev.idle)/dtot)
	}
	if mem, err := os.ReadFile("/proc/meminfo"); err == nil {
		if total, avail, ok := parseMem(string(mem)); ok {
			p.Mem = 100 * (1 - float64(avail)/float64(total))
			m.mu.Lock()
			m.memTotal = total
			m.mu.Unlock()
		}
	}
	if cur.rx >= prev.rx {
		p.Rx = float64(cur.rx-prev.rx) / dt
	}
	if cur.tx >= prev.tx {
		p.Tx = float64(cur.tx-prev.tx) / dt
	}
	m.mu.Lock()
	m.pts = append(m.pts, p)
	if len(m.pts) > metricsKeep {
		m.pts = m.pts[len(m.pts)-metricsKeep:]
	}
	m.mu.Unlock()
}

// run mesure en continu (premier point après une seconde, puis toutes les 5 secondes).
func (m *metricsRing) run() {
	prev, ok := readCounters()
	if !ok {
		return
	}
	wait := time.Second
	for {
		time.Sleep(wait)
		wait = metricsEvery
		cur, ok := readCounters()
		if !ok {
			continue
		}
		m.sample(prev, cur)
		prev = cur
	}
}

// metrics : l'historique des mesures, en JSON (lu toutes les 5 secondes par la page Activité).
func (s *Server) metrics(w http.ResponseWriter, r *http.Request, _ *store.Session) {
	s.metr.once.Do(func() { go s.metr.run() }) // sécurité : déjà lancé par New
	s.metr.mu.Lock()
	out := struct {
		Every    int           `json:"every"`
		MemTotal int64         `json:"memTotal"`
		Points   []metricPoint `json:"points"`
	}{int(metricsEvery / time.Millisecond), s.metr.memTotal, append([]metricPoint{}, s.metr.pts...)}
	s.metr.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(out)
}
