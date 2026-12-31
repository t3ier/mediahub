package grab

import (
	"context"
	"strings"
	"testing"
	"time"

	"mediahub/internal/notify"
	"mediahub/internal/observe"
	"mediahub/internal/qbit"
	"mediahub/internal/torrent"
)

// Un torrent supprimé dans qBittorrent quitte Activité : ni échec, ni blocage, ni notification d'erreur, et la même
// release n'est pas reprise toute seule. Tant que qBittorrent ne liste plus rien (redémarrage), rien n'est conclu.
func TestTorrentRetireDansQbittorrent(t *testing.T) {
	hash, _ := torrent.InfoHash([]byte(torrentA))
	autre := qbit.Torrent{Hash: strings.Repeat("e", 40), State: "downloading", Progress: 0.5}
	for _, state := range []string{"downloading", "grabbed", "quarantine"} {
		e := newEnv(t, 1)
		var events []string
		e.svc.Emit = func(m notify.Message) { events = append(events, m.Event) }
		c := e.cand("/a.torrent", "public", 100, 5, 3, "")
		if n, errs := e.svc.Process(context.Background(), []observe.Candidate{c}, e.now); n != 1 {
			t.Fatal(n, errs)
		}
		// vu dans qBittorrent, en cours de téléchargement
		e.q.list["mh-films"] = []qbit.Torrent{{Hash: hash, State: "downloading", Progress: 0.3}, autre}
		e.svc.Track(context.Background(), e.now.Add(time.Minute))
		if state != "downloading" {
			e.st.DB.Exec(`UPDATE download SET state=?`, state)
		}
		// qBittorrent redémarre : liste vide, rien n'est conclu
		e.q.list["mh-films"] = nil
		e.svc.Track(context.Background(), e.now.Add(2*time.Minute))
		e.svc.Track(context.Background(), e.now.Add(10*time.Minute))
		if got := e.count(`SELECT COUNT(*) FROM download WHERE state=?`, state); got != 1 {
			t.Fatalf("%s : une liste vide ne doit rien conclure", state)
		}
		// revenu, puis supprimé par l'utilisateur : les autres torrents sont toujours listés
		progress := 0.4
		if state == "grabbed" { // ajouté mais pas encore commencé : l'état reste « grabbed »
			progress = 0
		}
		e.q.list["mh-films"] = []qbit.Torrent{{Hash: hash, State: "downloading", Progress: progress}, autre}
		e.svc.Track(context.Background(), e.now.Add(11*time.Minute))
		e.q.list["mh-films"] = []qbit.Torrent{autre}
		e.svc.Track(context.Background(), e.now.Add(12*time.Minute))
		if got := e.count(`SELECT COUNT(*) FROM download WHERE state=?`, state); got != 1 {
			t.Fatalf("%s : un seul constat ne suffit pas", state)
		}
		e.svc.Track(context.Background(), e.now.Add(15*time.Minute))
		if got := e.count(`SELECT COUNT(*) FROM download WHERE state='removed' AND removed_at<>''`); got != 1 {
			var st, detail string
			_ = e.st.DB.QueryRow(`SELECT state, detail FROM download`).Scan(&st, &detail)
			t.Fatalf("%s : le téléchargement devait quitter Activité (%s : %s)", state, st, detail)
		}
		if e.count(`SELECT COUNT(*) FROM blocklist`) != 0 {
			t.Errorf("%s : pas de blocage pour un retrait voulu", state)
		}
		for _, ev := range events {
			if ev == "download_failed" {
				t.Errorf("%s : pas de notification d'échec", state)
			}
		}
		// la même release n'est pas reprise toute seule
		if n, _ := e.svc.Process(context.Background(), []observe.Candidate{c}, e.now.Add(20*time.Minute)); n != 0 {
			t.Errorf("%s : la release retirée a été reprise", state)
		}
	}
}
