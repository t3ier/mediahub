package grab

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"mediahub/internal/decide"
	"mediahub/internal/feed"
	"mediahub/internal/notify"
	"mediahub/internal/observe"
	"mediahub/internal/qbit"
	"mediahub/internal/store"
	"mediahub/internal/torrent"
)

// fakeQ simule qBittorrent.
type fakeQ struct {
	mu      sync.Mutex
	added   []qbit.AddOptions
	list    map[string][]qbit.Torrent
	limits  map[string]int
	deleted []string
	addErr  error
}

func (f *fakeQ) Add(_ context.Context, o qbit.AddOptions) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.addErr != nil {
		return f.addErr
	}
	f.added = append(f.added, o)
	return nil
}
func (f *fakeQ) List(_ context.Context, c string) ([]qbit.Torrent, error) { return f.list[c], nil }
func (f *fakeQ) SetSeedLimit(_ context.Context, h string, m int) error {
	if f.limits == nil {
		f.limits = map[string]int{}
	}
	f.limits[h] = m
	return nil
}
func (f *fakeQ) Delete(_ context.Context, h string, files bool) error {
	f.deleted = append(f.deleted, h)
	return nil
}

const torrentA = "d4:infod6:lengthi5e4:name1:a12:piece lengthi16384e6:pieces20:01234567890123456789ee"
const torrentB = "d4:infod6:lengthi6e4:name1:b12:piece lengthi16384e6:pieces20:01234567890123456789ee"

type env struct {
	t    *testing.T
	st   *store.Store
	q    *fakeQ
	svc  *Service
	root string
	srv  *httptest.Server
	now  time.Time
	seq  int
}

func newEnv(t *testing.T, monitored int) *env {
	t.Helper()
	root := t.TempDir()
	st, err := store.Open(filepath.Join(root, "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	movieDir := filepath.Join(root, "Films", "Film (2024) {tmdb-1}")
	if _, err := st.DB.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,year,path,monitored,raw) VALUES(1,'movie',10,'Film',?,2024,?,?,'{}')`,
		"film", movieDir, monitored); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/a.torrent", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(torrentA)) })
	mux.HandleFunc("/b.torrent", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(torrentB)) })
	mux.HandleFunc("/m", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "magnet:?xt=urn:btih:"+strings.Repeat("c", 40)+"&dn=x", http.StatusFound)
	})
	mux.HandleFunc("/html", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("<html>login</html>")) })
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	q := &fakeQ{list: map[string][]qbit.Torrent{}}
	svc := &Service{DB: st.DB, Q: q, Fetch: HTTPFetcher(srv.Client()), Mode: ModeLive, ImportMode: ModeLive,
		Categories: map[string]string{"movie": "mh-films"}, SeedMinutes: map[string]int{"prive": 40320, "public": 240},
		StagingDir: filepath.Join(root, ".staging"), MinVideoBytes: 10,
		StallAfter: time.Hour}
	return &env{t: t, st: st, q: q, svc: svc, root: root, srv: srv, now: time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)}
}

func (e *env) cand(path, indexer string, score, qid int, seeders int, hash string) observe.Candidate {
	e.t.Helper()
	e.seq++
	// la release existe en base (la décision de mediahub aussi) comme après un passage RSS
	res, err := e.st.DB.Exec(`INSERT INTO release(indexer,guid_hash,title,first_seen,last_seen) VALUES(?,?,?,?,?)`, indexer, path+indexer+string(rune('A'+e.seq)), "Film.2024."+path, "x", "x")
	if err != nil {
		e.t.Fatal(err)
	}
	rid, _ := res.LastInsertId()
	if _, err := e.st.DB.Exec(`INSERT INTO decision(release_id,source,decided_at,approved) VALUES(?,'mediahub','x',1)`, rid); err != nil {
		e.t.Fatal(err)
	}
	return observe.Candidate{
		Item:      feed.Item{Indexer: indexer, Title: "Film.2024." + path, Link: e.srv.URL + path, Seeders: &seeders, InfoHash: hash, Size: 5000},
		Result:    &decide.Result{Kind: "movie", MediaID: 10, Quality: "WEBDL-1080p", QualityID: qid, Score: score, Formats: []int{7, 9}},
		ReleaseID: rid,
	}
}

func (e *env) count(q string, args ...any) int {
	var n int
	if err := e.st.DB.QueryRow(q, args...).Scan(&n); err != nil {
		e.t.Fatal(err)
	}
	return n
}

func TestUnmonitoredGate(t *testing.T) {
	e := newEnv(t, 0)
	n, errs := e.svc.Process(context.Background(), []observe.Candidate{e.cand("/a.torrent", "prive", 100, 5, 3, "")}, e.now)
	if n != 0 || len(errs) != 0 || len(e.q.added) != 0 || e.count(`SELECT COUNT(*) FROM download`) != 0 {
		t.Fatalf("média non surveillé : rien ne doit être téléchargé (n=%d)", n)
	}
}

func TestModeOffAndDryRun(t *testing.T) {
	e := newEnv(t, 1)
	e.svc.Mode = ModeOff
	if n, _ := e.svc.Process(context.Background(), []observe.Candidate{e.cand("/a.torrent", "prive", 100, 5, 3, "")}, e.now); n != 0 {
		t.Fatal("mode off")
	}
	e.svc.Mode = ModeDryRun
	if n, errs := e.svc.Process(context.Background(), []observe.Candidate{e.cand("/b.torrent", "prive", 100, 5, 3, "")}, e.now); n != 1 || len(errs) != 0 {
		t.Fatalf("dry_run n=%d %v", n, errs)
	}
	if len(e.q.added) != 0 {
		t.Fatal("dry_run ne doit rien envoyer à qBittorrent")
	}
	if e.count(`SELECT COUNT(*) FROM download WHERE state='dry_run'`) != 1 || e.count(`SELECT COUNT(*) FROM history WHERE event='dry_run_grab'`) != 1 {
		t.Fatal("dry_run doit être journalisé")
	}
}

func TestBestCandidateAndGrab(t *testing.T) {
	e := newEnv(t, 1)
	e.svc.QualityIndex = func(c observe.Candidate) int { return c.Result.QualityID }
	a := e.cand("/a.torrent", "public", 900, 5, 50, "") // score élevé mais qualité moindre
	b := e.cand("/b.torrent", "prive", 100, 8, 2, "")   // meilleure qualité du profil : gagne
	n, errs := e.svc.Process(context.Background(), []observe.Candidate{a, b}, e.now)
	if n != 1 || len(errs) != 0 || len(e.q.added) != 1 {
		t.Fatalf("n=%d errs=%v ajouts=%d", n, errs, len(e.q.added))
	}
	add := e.q.added[0]
	if add.Category != "mh-films" || !strings.HasPrefix(add.Tag, "mh-") || string(add.Torrent) != torrentB {
		t.Fatalf("ajout = category %q tag %q", add.Category, add.Tag)
	}
	var seed int
	var hash string
	_ = e.st.DB.QueryRow(`SELECT seed_minutes, info_hash FROM download`).Scan(&seed, &hash)
	want, _ := torrent.InfoHash([]byte(torrentB))
	if seed != 40320 || hash != want {
		t.Fatalf("seed=%d hash=%s (attendu %s)", seed, hash, want)
	}
	// un second passage pour le même film ne doit rien relancer
	n, _ = e.svc.Process(context.Background(), []observe.Candidate{e.cand("/a.torrent", "public", 1, 1, 1, "")}, e.now)
	if n != 0 || len(e.q.added) != 1 {
		t.Fatal("un seul téléchargement en cours par film")
	}
}

func TestMagnetRedirectAndBadLink(t *testing.T) {
	e := newEnv(t, 1)
	if n, errs := e.svc.Process(context.Background(), []observe.Candidate{e.cand("/m", "public", 1, 1, 1, "")}, e.now); n != 1 || len(errs) != 0 {
		t.Fatalf("magnet n=%d %v", n, errs)
	}
	if e.q.added[0].Magnet == "" || len(e.q.added[0].Torrent) != 0 {
		t.Fatal("un lien qui redirige vers un magnet doit être envoyé comme magnet")
	}
	// la page renvoyée n'est pas un torrent : erreur, la release reste re-candidate (décision effacée), aucune trace de l'URL
	e2 := newEnv(t, 1)
	c := e2.cand("/html", "public", 1, 1, 1, "")
	_, errs := e2.svc.Process(context.Background(), []observe.Candidate{c}, e2.now)
	if len(errs) != 1 || strings.Contains(errs[0].Error(), "127.0.0.1") {
		t.Fatalf("erreur attendue sans URL : %v", errs)
	}
	if e2.count(`SELECT COUNT(*) FROM decision WHERE release_id=?`, c.ReleaseID) != 0 {
		t.Fatal("la décision doit être effacée pour que la release soit reprise au prochain passage")
	}
}

func TestInfoHashMismatchBlocklisted(t *testing.T) {
	e := newEnv(t, 1)
	c := e.cand("/a.torrent", "public", 1, 1, 1, strings.Repeat("f", 40))
	if n, errs := e.svc.Process(context.Background(), []observe.Candidate{c}, e.now); n != 0 || len(errs) != 1 {
		t.Fatalf("n=%d errs=%v", n, errs)
	}
	if e.count(`SELECT COUNT(*) FROM blocklist`) != 1 || len(e.q.added) != 0 {
		t.Fatal("un infohash incohérent doit être bloqué et jamais envoyé")
	}
	// release en liste de blocage : écartée
	n, _ := e.svc.Process(context.Background(), []observe.Candidate{e.cand("/a.torrent", "public", 1, 1, 1, strings.Repeat("f", 40))}, e.now)
	if n != 0 {
		t.Fatal("blocklist")
	}
}

func TestQbitDown(t *testing.T) {
	e := newEnv(t, 1)
	e.q.addErr = errors.New("connexion refusée")
	c := e.cand("/a.torrent", "public", 1, 1, 1, "")
	n, errs := e.svc.Process(context.Background(), []observe.Candidate{c}, e.now)
	if n != 0 || len(errs) != 1 || e.count(`SELECT COUNT(*) FROM blocklist`) != 0 {
		t.Fatalf("n=%d errs=%v : une panne qBittorrent ne doit pas bloquer la release", n, errs)
	}
	if e.count(`SELECT COUNT(*) FROM decision WHERE release_id=?`, c.ReleaseID) != 0 || e.count(`SELECT COUNT(*) FROM download WHERE state='failed'`) != 1 {
		t.Fatal("la release doit pouvoir être reprise")
	}
	// qBittorrent revient : le même torrent peut être relancé (l'unicité ne porte que sur les états actifs)
	e.q.addErr = nil
	if n, _ := e.svc.Process(context.Background(), []observe.Candidate{e.cand("/a.torrent", "public", 1, 1, 1, "")}, e.now); n != 1 {
		t.Fatal("reprise après panne")
	}
}

// Cycle complet : grab → téléchargement → import (hardlink) → seed → retrait.
func TestFullLifecycle(t *testing.T) {
	e := newEnv(t, 1)
	// un ancien fichier connu du film (sera remplacé et supprimé)
	movieDir := filepath.Join(e.root, "Films", "Film (2024) {tmdb-1}")
	oldP := filepath.Join(movieDir, "Film.720p.mkv")
	os.MkdirAll(movieDir, 0o755)
	os.WriteFile(oldP, []byte(strings.Repeat("o", 2000)), 0o644)
	e.st.DB.Exec(`INSERT INTO media_file(media_id,src_id,relative_path,size,raw) VALUES(1,1,'Film.720p.mkv',2000,'{}')`)

	c := e.cand("/a.torrent", "prive", 100, 5, 3, "")
	if n, errs := e.svc.Process(context.Background(), []observe.Candidate{c}, e.now); n != 1 || len(errs) != 0 {
		t.Fatalf("grab n=%d %v", n, errs)
	}
	hash, _ := torrent.InfoHash([]byte(torrentA))
	dl := filepath.Join(e.root, "downloads", "Film.2024.1080p-GRP")
	os.MkdirAll(dl, 0o755)
	os.WriteFile(filepath.Join(dl, "Film.2024.1080p-GRP.mkv"), []byte(strings.Repeat("v", 5000)), 0o644)

	step := func(tt qbit.Torrent) {
		tt.Hash, tt.Category, tt.ContentPath = hash, "mh-films", dl
		e.q.list["mh-films"] = []qbit.Torrent{tt}
		e.now = e.now.Add(time.Minute)
		if err := e.svc.Track(context.Background(), e.now); err != nil {
			t.Fatal(err)
		}
	}
	state := func() string {
		var s string
		_ = e.st.DB.QueryRow(`SELECT state FROM download`).Scan(&s)
		return s
	}
	step(qbit.Torrent{State: "downloading", Progress: 0.4, AmountLeft: 100})
	if state() != "downloading" {
		t.Fatalf("état = %s", state())
	}
	step(qbit.Torrent{State: "stalledUP", Progress: 1})
	if state() != "imported" {
		t.Fatalf("état après import = %s", state())
	}
	dest := filepath.Join(movieDir, "Film.2024.1080p-GRP.mkv")
	a, _ := os.Stat(filepath.Join(dl, "Film.2024.1080p-GRP.mkv"))
	b, err := os.Stat(dest)
	if err != nil || !os.SameFile(a, b) {
		t.Fatalf("hardlink attendu dans la bibliothèque : %v", err)
	}
	if _, err := os.Stat(oldP); err == nil {
		t.Fatal("l'ancien fichier doit être supprimé")
	}
	if left, _ := filepath.Glob(filepath.Join(movieDir, "*.mh-ancien")); len(left) != 0 {
		t.Fatalf("fichier de côté oublié : %v", left)
	}
	var rel string
	var q int
	_ = e.st.DB.QueryRow(`SELECT relative_path FROM media_file WHERE media_id=1`).Scan(&rel)
	_ = e.st.DB.QueryRow(`SELECT COUNT(*) FROM media_file WHERE media_id=1`).Scan(&q)
	if rel != "Film.2024.1080p-GRP.mkv" || q != 1 {
		t.Fatalf("media_file = %q (%d lignes)", rel, q)
	}
	// seed : pas de retrait avant 28 jours
	step(qbit.Torrent{State: "stalledUP", Progress: 1, SeedingTime: 3 * 24 * 3600})
	if len(e.q.deleted) != 0 || state() != "imported" {
		t.Fatal("un torrent privé ne doit pas être retiré avant 40 320 minutes")
	}
	if len(e.q.limits) != 1 {
		t.Fatalf("limite confiée à qBittorrent : %v", e.q.limits)
	}
	for _, m := range e.q.limits {
		if m != 40320 {
			t.Fatalf("limite = %d", m)
		}
	}
	step(qbit.Torrent{State: "stalledUP", Progress: 1, SeedingTime: 40320 * 60})
	if len(e.q.deleted) != 1 || state() != "removed" {
		t.Fatalf("retrait après seed : supprimés=%v état=%s", e.q.deleted, state())
	}
	if _, err := os.Stat(dest); err != nil {
		t.Fatal("la suppression du torrent ne doit pas toucher au fichier de la bibliothèque (hardlink)")
	}
}

func TestImportDryRunAndQuarantineAndLost(t *testing.T) {
	e := newEnv(t, 1)
	e.svc.ImportMode = ModeDryRun
	e.svc.Process(context.Background(), []observe.Candidate{e.cand("/a.torrent", "public", 1, 1, 1, "")}, e.now)
	hash, _ := torrent.InfoHash([]byte(torrentA))
	dl := filepath.Join(e.root, "dl")
	os.MkdirAll(dl, 0o755)
	os.WriteFile(filepath.Join(dl, "a.mkv"), []byte(strings.Repeat("v", 500)), 0o644)
	os.WriteFile(filepath.Join(dl, "b.mkv"), []byte(strings.Repeat("v", 480)), 0o644)
	e.q.list["mh-films"] = []qbit.Torrent{{Hash: hash, State: "stalledUP", Progress: 1, ContentPath: dl}}

	// dry_run : rien dans la bibliothèque, le téléchargement reste « completed », plan journalisé une seule fois
	// (deux vidéos de taille comparable : en dry_run on voit directement la quarantaine)
	e.svc.Track(context.Background(), e.now)
	e.svc.Track(context.Background(), e.now.Add(time.Minute))
	var st string
	_ = e.st.DB.QueryRow(`SELECT state FROM download`).Scan(&st)
	if st != "quarantine" {
		t.Fatalf("deux vidéos comparables : quarantaine attendue, état = %s", st)
	}
	if _, err := os.Stat(filepath.Join(e.root, "Films")); err == nil {
		t.Fatal("la bibliothèque ne doit pas être touchée")
	}
	// un torrent absent de qBittorrent depuis plus de StallAfter : échec + blocklist
	e2 := newEnv(t, 1)
	e2.svc.Process(context.Background(), []observe.Candidate{e2.cand("/b.torrent", "public", 1, 1, 1, "")}, e2.now)
	e2.svc.Track(context.Background(), e2.now.Add(10*time.Minute))
	if e2.count(`SELECT COUNT(*) FROM download WHERE state='failed'`) != 0 {
		t.Fatal("trop tôt pour déclarer le torrent perdu")
	}
	e2.svc.Track(context.Background(), e2.now.Add(2*time.Hour))
	if e2.count(`SELECT COUNT(*) FROM download WHERE state='failed'`) != 1 || e2.count(`SELECT COUNT(*) FROM blocklist`) != 1 {
		t.Fatal("torrent perdu : échec et blocklist attendus")
	}
}

func TestQbitErrorState(t *testing.T) {
	e := newEnv(t, 1)
	var msgs []string
	e.svc.Emit = func(m notify.Message) { msgs = append(msgs, m.Event) }
	e.svc.Process(context.Background(), []observe.Candidate{e.cand("/a.torrent", "public", 1, 1, 1, "")}, e.now)
	hash, _ := torrent.InfoHash([]byte(torrentA))
	e.q.list["mh-films"] = []qbit.Torrent{{Hash: hash, State: "missingFiles"}}
	// délai de grâce : tant que l'erreur est récente, rien n'est déclaré en échec ni bloqué
	e.svc.ErrorAfter = 30 * time.Minute
	e.svc.Track(context.Background(), e.now)
	e.svc.Track(context.Background(), e.now.Add(10*time.Minute))
	if e.count(`SELECT COUNT(*) FROM download WHERE state='failed'`) != 0 || e.count(`SELECT COUNT(*) FROM blocklist`) != 0 {
		t.Fatal("une erreur qBittorrent récente ne doit ni échouer ni bloquer la release")
	}
	// rétabli puis de nouveau en erreur : le compte repart de zéro
	e.q.list["mh-films"] = []qbit.Torrent{{Hash: hash, State: "downloading", Progress: 0.1}}
	e.svc.Track(context.Background(), e.now.Add(20*time.Minute))
	e.q.list["mh-films"] = []qbit.Torrent{{Hash: hash, State: "error"}}
	e.svc.Track(context.Background(), e.now.Add(40*time.Minute))
	if e.count(`SELECT COUNT(*) FROM download WHERE state='failed'`) != 0 {
		t.Fatal("après un rétablissement, le délai de grâce doit repartir de zéro")
	}
	// erreur qui dure au-delà du délai : échec, liste de blocage et notification
	e.svc.Track(context.Background(), e.now.Add(80*time.Minute))
	if e.count(`SELECT COUNT(*) FROM download WHERE state='failed'`) != 1 || e.count(`SELECT COUNT(*) FROM blocklist`) != 1 || msgs[len(msgs)-1] != "download_failed" {
		t.Fatal("échec qBittorrent durable : download failed, blocklist et notification attendus")
	}
}

// qBittorrent refuse (409) un torrent qu'il a déjà : s'il est dans la catégorie de mediahub, le suivi reprend.
func TestAddConflictAdoptsExistingTorrent(t *testing.T) {
	e := newEnv(t, 1)
	e.q.addErr = errors.New("qbittorrent: POST /api/v2/torrents/add: HTTP 409: Conflict")
	h, err := torrent.InfoHash([]byte(torrentA))
	if err != nil {
		t.Fatal(err)
	}
	e.q.list["mh-films"] = []qbit.Torrent{{Hash: h}}
	n, errs := e.svc.Process(context.Background(), []observe.Candidate{e.cand("/a.torrent", "public", 1, 1, 1, "")}, e.now)
	if n != 1 || len(errs) != 0 || e.count(`SELECT COUNT(*) FROM download WHERE state='grabbed'`) != 1 {
		t.Fatalf("n=%d errs=%v : le torrent déjà présent doit être repris", n, errs)
	}
}

// Un téléchargement retiré de mediahub en gardant son torrent n'est pas repris par la recherche automatique.
func TestTorrentGardeNonRepris(t *testing.T) {
	e := newEnv(t, 1)
	c := e.cand("/a.torrent", "prive", 100, 5, 3, "")
	if n, errs := e.svc.Process(context.Background(), []observe.Candidate{c}, e.now); n != 1 {
		t.Fatal(n, errs)
	}
	if _, err := e.st.DB.Exec(`UPDATE download SET state='removed', detail=?`, KeptInClient); err != nil {
		t.Fatal(err)
	}
	// la raison est rendue à qui a lancé la recherche : sans elle, « rien de téléchargé » reste inexpliqué
	ctx, skips := WithSkips(context.Background())
	if n, _ := e.svc.Process(ctx, []observe.Candidate{c}, e.now); n != 0 {
		t.Fatal("torrent gardé dans qBittorrent : la même release ne doit pas revenir dans la file")
	}
	if why := skips.Main(); !strings.Contains(why, "retirée d'Activité") {
		t.Errorf("raison de l'écart : %q", why)
	}
	// une recherche lancée à la main depuis la fiche est une demande explicite : la release est reprise
	if n, errs := e.svc.Process(WithManual(context.Background()), []observe.Candidate{c}, e.now); n != 1 {
		t.Fatalf("recherche manuelle : la release retirée doit être reprise (%d, %v)", n, errs)
	}
}
