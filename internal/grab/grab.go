package grab

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"mediahub/internal/fr"
	"mediahub/internal/mediainfo"
	"net"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"mediahub/internal/notify"
	"mediahub/internal/observe"
	"mediahub/internal/qbit"
	"mediahub/internal/torrent"
)

// Modes de fonctionnement.
const (
	ModeOff    = "off"     // rien n'est envoyé ni enregistré
	ModeDryRun = "dry_run" // les décisions de téléchargement sont journalisées, rien n'est envoyé à qBittorrent
	ModeLive   = "live"
)

// Torrents est la partie de qBittorrent utilisée (remplaçable dans les tests).
type Torrents interface {
	Add(ctx context.Context, o qbit.AddOptions) error
	List(ctx context.Context, category string) ([]qbit.Torrent, error)
	Delete(ctx context.Context, hash string, deleteFiles bool) error
	SetSeedLimit(ctx context.Context, hash string, minutes int) error
}

// Service regroupe ce qu'il faut pour télécharger et suivre.
type Service struct {
	ahead sync.Map // dossiers dont la lecture anticipée est déjà lancée
	DB    *sql.DB
	Q     Torrents
	Fetch Fetcher
	Log   *slog.Logger
	// Emit publie une notification (réglages, filtres et mise en forme sont gérés par le paquet notify). Peut être nil.
	Emit func(notify.Message)

	Mode string
	// Categories : kind ("movie"/"series") → catégorie qBittorrent (toujours préfixée « mh- » : jamais « radarr »/« sonarr »).
	Categories map[string]string
	// SeedMinutes : indexeur → durée de seed minimale en minutes (0 ou absent : jamais retiré automatiquement).
	SeedMinutes map[string]int
	// DiskFull dit pourquoi une release de cette taille ne doit pas partir (réserve de disque) ; "" sinon.
	DiskFull func(size int64) string
	// Priority : indexeur → priorité réglée (1 passe en premier ; absent : 25).
	Priority map[string]int
	// QualityIndex classe la qualité d'une décision dans son profil (plus grand = meilleur).
	QualityIndex func(c observe.Candidate) int
	// Source départage deux releases de même rang et de même score ; MinGain est l'écart de score exigé par le profil.
	Source  func(c observe.Candidate) int
	MinGain func(c observe.Candidate) int
	// Prefer : règle « score d'abord » du profil (use : elle s'applique ; yes : a remplace b) ; PackShare : part d'un pack
	// à améliorer.
	Prefer    func(a, b observe.Candidate) (use, yes bool)
	PackShare func(c observe.Candidate) int
	// SavePath est le dossier de téléchargement transmis à qBittorrent (vide : défaut de la catégorie).
	SavePath string
	// ImportMode : off, dry_run ou live (voir importstep.go).
	ImportMode    string
	StagingDir    string // copie de repli (même volume que la bibliothèque)
	MinVideoBytes int64  // taille minimale d'une vidéo (défaut 100 Mo)
	// StallAfter : un torrent absent de qBittorrent depuis ce délai est considéré comme perdu (défaut 6 h).
	StallAfter time.Duration
	// ErrorAfter : délai pendant lequel un torrent en erreur dans qBittorrent (« error », « missingFiles ») reste en observation avant
	// d'être déclaré en échec et mis en liste de blocage (défaut 1 h ; négatif : tout de suite). Une panne de disque ou de chemin
	// ne doit pas bloquer des centaines de releases valides.
	ErrorAfter time.Duration

	grabMu sync.Mutex // flux, recherche, reprise et envoi manuel : un seul contrôle « déjà en cours » puis envoi à la fois

	errMu    sync.Mutex
	errSince map[string]time.Time // premier constat d'erreur, par infohash
	seen     map[string]bool      // torrents déjà listés par qBittorrent
	// Probe lit les caractéristiques techniques d'une vidéo (MediaInfo) pour le nom de fichier des épisodes. Peut être nil.
	Probe func(path, sceneName string) (*mediainfo.Info, error)
	// Retry est appelé après un échec de téléchargement (release mise en liste de blocage) : nouvelle recherche automatique
	// pour le même contenu (équivalent de « autoRedownloadFailed »). Peut être nil.
	Retry func(kind string, media, season int, episodes []int)
}

func (s *Service) log() *slog.Logger {
	if s.Log != nil {
		return s.Log
	}
	return slog.Default()
}

func (s *Service) event(now time.Time, kind string, media int, ev, title, detail string) {
	if _, err := s.DB.Exec(`INSERT INTO history(at,kind,media_src_id,event,title,detail) VALUES(?,?,?,?,?,?)`,
		now.UTC().Format(time.RFC3339), kind, media, ev, title, detail); err != nil {
		s.log().Error("historique", "err", err)
	}
}

// emit prépare et publie une notification : titre du média, affiche, puis les champs donnés.
func (s *Service) emit(ev, kind string, media int, release string, fields ...notify.Field) {
	if s.Emit == nil {
		return
	}
	title, poster := s.mediaLabel(kind, media)
	if title == "" { // le nom de la release ne sert que de titre faute de média : ailleurs il n'apporte rien
		title = release
	}
	if l := s.episodeTag(release); l != "" {
		title += " - " + l
	}
	s.Emit(notify.Message{Event: ev, Title: title, Thumbnail: poster, Fields: fields})
}

func fld(key, name, value string) notify.Field {
	return notify.Field{Key: key, Name: name, Value: value, Inline: key != "reason"}
}

// mediaLabel renvoie « Titre (année) » et l'URL de l'affiche du média.
func (s *Service) mediaLabel(kind string, src int) (string, string) {
	var title, raw string
	var year sql.NullInt64
	if s.DB.QueryRow(`SELECT title, year, raw FROM media WHERE kind=? AND src_id=?`, kind, src).Scan(&title, &year, &raw) != nil {
		return "", ""
	}
	if year.Valid && year.Int64 > 0 {
		title = fmt.Sprintf("%s (%d)", title, year.Int64)
	}
	var m struct {
		Images []struct {
			CoverType string `json:"coverType"`
			RemoteURL string `json:"remoteUrl"`
		} `json:"images"`
	}
	_ = json.Unmarshal([]byte(raw), &m)
	for _, im := range m.Images {
		if im.CoverType == "poster" {
			return title, im.RemoteURL
		}
	}
	return title, ""
}

func humanSize(n int64) string {
	if n <= 0 {
		return ""
	}
	const g = 1 << 30
	if n >= g {
		return fmt.Sprintf("%.2f Go", float64(n)/g)
	}
	return fmt.Sprintf("%.0f Mo", float64(n)/(1<<20))
}

func humanSeed(min int) string {
	switch {
	case min <= 0:
		return "illimité"
	case min%1440 == 0:
		return fmt.Sprintf("%d j", min/1440)
	case min%60 == 0:
		return fmt.Sprintf("%d h", min/60)
	}
	return fmt.Sprintf("%d min", min)
}

// episodesMonitored : comme Sonarr, une release n'est prise que si ses épisodes sont surveillés
// (pack de saison : tous les épisodes de la saison doivent l'être).
func (s *Service) episodesMonitored(c observe.Candidate) string {
	var total, mon int
	if len(c.Result.Seasons) > 0 { // pack de plusieurs saisons : chaque saison couverte doit être entièrement surveillée
		for _, n := range c.Result.Seasons {
			_ = s.DB.QueryRow(`SELECT COUNT(*), COALESCE(SUM(e.monitored),0) FROM episode e JOIN media m ON m.id=e.media_id
				WHERE m.kind='series' AND m.src_id=? AND e.season=?`, c.Result.MediaID, n).Scan(&total, &mon)
			if total == 0 || mon < total {
				return fmt.Sprintf("la saison %d du pack n'est pas entièrement surveillée (pack refusé)", n)
			}
		}
		return ""
	}
	if len(c.Result.Episodes) == 0 {
		_ = s.DB.QueryRow(`SELECT COUNT(*), COALESCE(SUM(e.monitored),0) FROM episode e JOIN media m ON m.id=e.media_id
			WHERE m.kind='series' AND m.src_id=? AND e.season=?`, c.Result.MediaID, c.Result.Season).Scan(&total, &mon)
		switch {
		case total == 0:
			return ""
		case mon == 0:
			return "aucun épisode de cette saison n'est surveillé"
		case mon < total:
			return "tous les épisodes de la saison ne sont pas surveillés (pack refusé)"
		}
		return ""
	}
	for _, n := range c.Result.Episodes {
		var m int
		if s.DB.QueryRow(`SELECT e.monitored FROM episode e JOIN media md ON md.id=e.media_id
			WHERE md.kind='series' AND md.src_id=? AND e.season=? AND e.number=?`, c.Result.MediaID, c.Result.Season, n).Scan(&m) == nil {
			total++
			mon += m
		}
	}
	if total > 0 && mon == 0 {
		return "épisode non surveillé"
	}
	return ""
}

// eligible : garde-fous avant tout téléchargement. Renvoie la raison du refus, ou "".
func (s *Service) eligible(c observe.Candidate) string { return s.eligibleFor(c, false) }

// eligibleFor : manual, la recherche a été lancée à la main sur ce média ; elle reprend aussi une release retirée à la main.
func (s *Service) eligibleFor(c observe.Candidate, manual bool) string {
	kind := c.Result.Kind
	if s.Categories[kind] == "" {
		return "type de média non automatisé"
	}
	var monitored int
	err := s.DB.QueryRow(`SELECT monitored FROM media WHERE kind=? AND src_id=?`, kind, c.Result.MediaID).Scan(&monitored)
	if err != nil {
		return "média inconnu"
	}
	if monitored == 0 {
		return "média non surveillé"
	}
	var n int
	if kind == "series" {
		if why := s.episodesMonitored(c); why != "" {
			return why
		}
	}
	if why := s.overlap(c); why != "" {
		return why
	}
	// déjà pris, écarté à l'import, ou retiré de mediahub en laissant le torrent : la redemander à chaque passage ne finirait jamais (un choix manuel reste possible)
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM download WHERE kind=? AND media_src_id=? AND title=? AND state='removed' AND (detail=? OR detail=?)`,
		kind, c.Result.MediaID, c.Item.Title, KeptInClient, RemovedInClient).Scan(&n)
	if n > 0 && !manual {
		return "release retirée d'Activité ou de qBittorrent à la main : lance la recherche depuis la fiche pour la reprendre"
	}
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM download WHERE kind=? AND media_src_id=? AND title=? AND (state='imported' OR detail LIKE 'non importé%')`,
		kind, c.Result.MediaID, c.Item.Title).Scan(&n)
	if n == 0 { // importée puis retirée de qBittorrent : reprise seulement si son fichier n'est plus là
		_ = s.DB.QueryRow(`SELECT COUNT(*) FROM download WHERE kind=? AND media_src_id=? AND title=? AND state='removed' AND imported_at<>''`,
			kind, c.Result.MediaID, c.Item.Title).Scan(&n)
		if n > 0 && !s.stillThere(c) {
			n = 0
		}
	}
	if n > 0 {
		return "release déjà téléchargée"
	}
	if kind == "series" && len(c.Result.Episodes) == 0 && !s.packUseful(c) {
		return "pack qui n'apporte rien : rien ne manque et la plupart des fichiers en place sont au moins aussi bons"
	}
	if s.DiskFull != nil { // téléchargements automatiques seulement : un choix manuel reste possible
		if why := s.DiskFull(c.Item.Size); why != "" {
			return why
		}
	}
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM blocklist WHERE kind=? AND media_src_id=? AND indexer=? AND title=?`,
		kind, c.Result.MediaID, c.Item.Indexer, c.Item.Title).Scan(&n)
	if n > 0 {
		return "release dans la liste de blocage"
	}
	if h := strings.ToLower(c.Item.InfoHash); h != "" {
		_ = s.DB.QueryRow(`SELECT COUNT(*) FROM blocklist WHERE info_hash=?`, h).Scan(&n)
		if n > 0 {
			return "infohash dans la liste de blocage"
		}
	}
	return ""
}

// Process choisit la meilleure release approuvée par film (un seul téléchargement par film et par passage)
// et l'envoie. Les séries ne sont pas encore prises en charge (import : jalon M6).
func (s *Service) Process(ctx context.Context, cands []observe.Candidate, now time.Time) (grabbed int, errs []error) {
	if s.Mode == ModeOff || s.Mode == "" {
		return 0, nil
	}
	s.grabMu.Lock()
	defer s.grabMu.Unlock()
	best := map[string]observe.Candidate{}
	var order []string
	for _, c := range cands {
		if c.Result.Kind != "movie" && c.Result.Kind != "series" {
			continue
		}
		if len(c.Result.Seasons) > 0 { // pack de plusieurs saisons : seulement par la recherche d'une série entière (ProcessSeries)
			noteSkip(ctx, "pack de plusieurs saisons, pris seulement par la recherche de la série entière")
			continue
		}
		if why := s.eligibleFor(c, isManual(ctx)); why != "" {
			noteSkip(ctx, why)
			s.log().Debug("release écartée", "titre", c.Item.Title, "raison", why)
			continue
		}
		id := groupKey(c)
		cur, ok := best[id]
		if !ok {
			order = append(order, id)
		}
		if !ok || s.better(c, cur) {
			best[id] = c
		}
	}
	sort.Strings(order)
	for _, id := range order {
		// un téléchargement lancé plus tôt dans ce passage peut déjà couvrir ces épisodes
		if why := s.overlap(best[id]); why != "" {
			noteSkip(ctx, why)
			s.log().Debug("release écartée", "titre", best[id].Item.Title, "raison", why)
			continue
		}
		ok, err := s.grabOne(ctx, best[id], now)
		if err != nil {
			errs = append(errs, err)
		}
		switch {
		case ok:
			grabbed++
		case err != nil: // le détail est dans le journal : il peut contenir l'adresse privée de l'indexeur
			noteSkip(ctx, "torrent non récupéré, ou refusé par qBittorrent")
		default:
			noteSkip(ctx, "déjà téléchargée ou en cours")
		}
	}
	return grabbed, errs
}

// prio : la priorité de l'indexeur de la release (plus petit = préféré).
func (s *Service) prio(c observe.Candidate) int {
	if p, ok := s.Priority[c.Item.Indexer]; ok && p > 0 {
		return p
	}
	return 25
}

// withBonus : le candidat noté avec le bonus de son indexeur, qui compte comme un format personnalisé.
func withBonus(c observe.Candidate) observe.Candidate {
	r := *c.Result
	r.Score, r.Bonus = r.Score+r.Bonus, 0
	c.Result = &r
	return c
}

// better : meilleure qualité du profil d'abord, puis meilleur score de formats, bonus d'indexeur compris ; à score égal l'indexeur prioritaire, puis
// le plus de seeders.
// Better : a serait choisie avant b par le téléchargement automatique (la recherche interactive suit le même ordre).
func (s *Service) Better(a, b observe.Candidate) bool { return s.better(a, b) }

func (s *Service) better(a, b observe.Candidate) bool {
	a, b = withBonus(a), withBonus(b)
	if use, yes := s.prefer(a, b); use {
		if yes {
			return true
		}
		if _, no := s.prefer(b, a); no {
			return false
		}
	}
	if s.QualityIndex != nil {
		if qa, qb := s.QualityIndex(a), s.QualityIndex(b); qa != qb {
			return qa > qb
		}
	}
	if a.Result.Score != b.Result.Score {
		return a.Result.Score > b.Result.Score
	}
	if s.Source != nil {
		if sa, sb := s.Source(a), s.Source(b); sa != sb {
			return sa > sb
		}
	}
	if pa, pb := s.prio(a), s.prio(b); pa != pb {
		return pa < pb
	}
	return seeders(a) > seeders(b)
}

func ints(v []int) string {
	b, _ := json.Marshal(v)
	if v == nil {
		return "[]"
	}
	return string(b)
}

func seeders(c observe.Candidate) int {
	if c.Item.Seeders == nil {
		return 0
	}
	return *c.Item.Seeders
}

func (s *Service) grabOne(ctx context.Context, c observe.Candidate, now time.Time) (bool, error) {
	return s.grab(ctx, c, now, 0)
}

// grab envoie une release. after : identifiant du téléchargement (pack de saison) après lequel celui-ci sera importé, ou 0.
func (s *Service) grab(ctx context.Context, c observe.Candidate, now time.Time, after int64) (bool, error) {
	kind, media := c.Result.Kind, c.Result.MediaID
	rollback := func() { // la release redevient candidate au prochain passage si elle est toujours dans le flux
		_, _ = s.DB.Exec(`DELETE FROM decision WHERE release_id=? AND source='mediahub'`, c.ReleaseID)
	}
	if c.Item.Link == "" {
		return false, fmt.Errorf("%s: pas de lien de téléchargement", c.Item.Title)
	}
	tor, magnet, err := s.Fetch(ctx, c.Item.Link)
	if err != nil {
		rollback()
		return false, fmt.Errorf("%s: %w", c.Item.Title, err)
	}
	var hash string
	if magnet != "" {
		m, err := torrent.ParseMagnet(magnet)
		if err != nil {
			s.block(now, c, "", "magnet invalide")
			return false, fmt.Errorf("%s: %w", c.Item.Title, err)
		}
		hash = m.InfoHash
	} else if hash, err = torrent.InfoHash(tor); err != nil {
		s.block(now, c, "", "torrent illisible")
		return false, fmt.Errorf("%s: %w", c.Item.Title, err)
	}
	if want := strings.ToLower(c.Item.InfoHash); want != "" && want != hash {
		s.block(now, c, hash, "infohash différent de celui annoncé par l'indexeur")
		return false, fmt.Errorf("%s: infohash incohérent", c.Item.Title)
	}
	var dup int
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM download WHERE info_hash=? AND state IN ('grabbed','downloading','completed','imported')`, hash).Scan(&dup)
	if dup > 0 {
		return false, nil
	}
	category := s.Categories[kind]
	state := "grabbed"
	if s.Mode == ModeDryRun {
		state = "dry_run"
	}
	res, err := s.DB.Exec(`INSERT INTO download(kind,media_src_id,season,seasons,episodes,title,indexer,info_hash,category,quality,quality_id,formats,languages,score,size,seed_minutes,state,release_id,grabbed_at,after_id,info_url)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, kind, media, seasonOf(c), seasonsOf(c), episodesOf(c), c.Item.Title, c.Item.Indexer, hash, category, c.Result.Quality,
		c.Result.QualityID, ints(c.Result.Formats), ints(c.Result.Languages), c.Result.Score, c.Item.Size, s.SeedMinutes[c.Item.Indexer], state, c.ReleaseID, now.UTC().Format(time.RFC3339), after, c.Item.InfoURL)
	if err != nil {
		return false, err
	}
	id, _ := res.LastInsertId()
	tag := fmt.Sprintf("mh-%d", id)
	_, _ = s.DB.Exec(`UPDATE download SET tag=? WHERE id=?`, tag, id)
	if s.Mode == ModeDryRun {
		s.event(now, kind, media, "dry_run_grab", c.Item.Title, fmt.Sprintf("indexeur=%s score=%d", c.Item.Indexer, c.Result.Score+c.Result.Bonus))
		return true, nil
	}
	err = s.Q.Add(ctx, qbit.AddOptions{Torrent: tor, Magnet: magnet, Category: category, Tag: tag, SavePath: s.SavePath})
	if err != nil && strings.Contains(err.Error(), "HTTP 409") && s.present(ctx, category, hash) {
		err = nil // déjà dans qBittorrent (relance, doublon) : on reprend son suivi
	}
	var netErr net.Error
	if errors.As(err, &netErr) { // coupure passagère : un second essai, sauf si l'ajout était en fait passé
		if s.present(ctx, category, hash) {
			err = nil
		} else {
			err = s.Q.Add(ctx, qbit.AddOptions{Torrent: tor, Magnet: magnet, Category: category, Tag: tag, SavePath: s.SavePath})
		}
	}
	if err != nil {
		_, _ = s.DB.Exec(`UPDATE download SET state='failed', detail=? WHERE id=?`, "envoi à qBittorrent: "+err.Error(), id)
		rollback() // panne d'infrastructure : pas de blocklist, on réessaiera
		s.event(now, kind, media, "grab_failed", c.Item.Title, err.Error())
		s.emit("qbit_error", kind, media, c.Item.Title, fld("reason", "Raison", fr.Explain("qBittorrent", err.Error())))
		return false, fmt.Errorf("%s: %w", c.Item.Title, err)
	}
	s.event(now, kind, media, "grabbed", c.Item.Title, fmt.Sprintf("indexeur=%s score=%d", c.Item.Indexer, c.Result.Score+c.Result.Bonus))
	s.emit("grab", kind, media, c.Item.Title, fld("quality", "Qualité", c.Result.Quality),
		fld("indexer", "Indexeur", c.Item.Indexer), fld("size", "Taille", humanSize(c.Item.Size)), fld("seed", "Seed requis", humanSeed(s.SeedMinutes[c.Item.Indexer])))
	s.log().Info("téléchargement lancé", "titre", c.Item.Title, "indexeur", c.Item.Indexer)
	return true, nil
}

// Skips : raisons pour lesquelles des releases acceptables n'ont pas été téléchargées pendant un appel.
type Skips struct {
	mu sync.Mutex
	n  map[string]int
}

type skipsKey struct{}

type byHandKey struct{}

// WithManual marque une recherche lancée à la main sur un média précis (bouton « Rechercher » de sa fiche).
func WithManual(ctx context.Context) context.Context {
	return context.WithValue(ctx, byHandKey{}, true)
}

func isManual(ctx context.Context) bool { return ctx.Value(byHandKey{}) != nil }

// WithSkips rend un contexte qui retient ces raisons : la recherche lancée à la main les montre.
func WithSkips(ctx context.Context) (context.Context, *Skips) {
	k := &Skips{n: map[string]int{}}
	return context.WithValue(ctx, skipsKey{}, k), k
}

func noteSkip(ctx context.Context, why string) {
	if k, ok := ctx.Value(skipsKey{}).(*Skips); ok {
		k.Note(why)
	}
}

// Note retient une raison.
func (k *Skips) Note(why string) {
	k.mu.Lock()
	k.n[why]++
	k.mu.Unlock()
}

// Main : la raison la plus fréquente ("" : aucune).
func (k *Skips) Main() string {
	k.mu.Lock()
	defer k.mu.Unlock()
	top := ""
	for w, n := range k.n {
		if top == "" || n > k.n[top] || n == k.n[top] && w < top {
			top = w
		}
	}
	return top
}

// KeptInClient : détail d'un téléchargement retiré de mediahub seulement ; son torrent continue dans qBittorrent. La
// recherche automatique ne le reprend pas, sinon il reviendrait aussitôt dans la file.
const KeptInClient = "retiré de mediahub, gardé dans qBittorrent"

// present : le torrent est déjà dans la catégorie de mediahub.
func (s *Service) present(ctx context.Context, category, hash string) bool {
	list, err := s.Q.List(ctx, category)
	return err == nil && slices.ContainsFunc(list, func(t qbit.Torrent) bool { return strings.EqualFold(t.Hash, hash) })
}

// block met une release en liste de blocage (jamais reprise automatiquement).
func (s *Service) block(now time.Time, c observe.Candidate, hash, reason string) {
	_, _ = s.DB.Exec(`INSERT INTO blocklist(kind,media_src_id,indexer,title,info_hash,reason,created_at) VALUES(?,?,?,?,?,?,?)`,
		c.Result.Kind, c.Result.MediaID, c.Item.Indexer, c.Item.Title, hash, reason, now.UTC().Format(time.RFC3339))
	s.event(now, c.Result.Kind, c.Result.MediaID, "blocklisted", c.Item.Title, reason)
	s.emit("blocklisted", c.Result.Kind, c.Result.MediaID, c.Item.Title, fld("reason", "Raison", reason), fld("indexer", "Indexeur", c.Item.Indexer))
}

// Live rend l'avancement en direct des torrents de mediahub (clé : empreinte en minuscules). Utilisé pour l'affichage
// seulement : une erreur ou un délai dépassé rend une table vide, jamais d'erreur.
func (s *Service) Live(ctx context.Context) map[string]qbit.Torrent {
	out := map[string]qbit.Torrent{}
	if s.Q == nil {
		return out
	}
	seen := map[string]bool{}
	for _, c := range s.Categories {
		if seen[c] {
			continue
		}
		seen[c] = true
		list, err := s.Q.List(ctx, c)
		if err != nil {
			continue
		}
		for _, t := range list {
			out[strings.ToLower(t.Hash)] = t
		}
	}
	return out
}

// Track met à jour l'état des téléchargements en cours à partir de qBittorrent, détecte les échecs
// et retire les torrents dont la durée de seed est atteinte (uniquement après un import réussi).
func (s *Service) Track(ctx context.Context, now time.Time) error {
	if s.Mode != ModeLive {
		return nil
	}
	cats := map[string]bool{}
	for _, c := range s.Categories {
		cats[c] = true
	}
	var errs []error
	for cat := range cats {
		list, err := s.Q.List(ctx, cat)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		byHash := map[string]qbit.Torrent{}
		for _, t := range list {
			byHash[strings.ToLower(t.Hash)] = t
		}
		rows, err := s.DB.Query(`SELECT id, kind, media_src_id, title, indexer, info_hash, state, seed_minutes, grabbed_at FROM download
			WHERE category=? AND state IN ('grabbed','downloading','completed','imported','quarantine')`, cat)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		type row struct {
			id, media, seedMin         int
			kind, title, indexer, hash string
			state, grabbedAt           string
		}
		var all []row
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.id, &r.kind, &r.media, &r.title, &r.indexer, &r.hash, &r.state, &r.seedMin, &r.grabbedAt); err != nil {
				rows.Close()
				return err
			}
			all = append(all, r)
		}
		rows.Close()
		var coming []string // à importer : leurs fichiers sont lus à l'avance
		for _, r := range all {
			if t, ok := byHash[r.hash]; ok && r.state != "imported" && r.state != "quarantine" && t.Stable() {
				coming = append(coming, t.ContentPath)
			}
		}
		s.readAhead(coming)
		for _, r := range all {
			t, ok := byHash[r.hash]
			if ok {
				s.clearError(absent + r.hash)
				s.noteSeen(r.hash)
			}
			if !ok {
				s.lost(now, r.id, r.kind, r.media, r.title, r.indexer, r.hash, r.state, r.grabbedAt, len(list))
				continue
			}
			if r.state == "quarantine" { // suivie seulement pour constater son retrait
				continue
			}
			if t.State != "error" && t.State != "missingFiles" {
				s.clearError(r.hash) // rétabli : le compte repart de zéro
			}
			switch {
			case r.state == "imported":
				if r.seedMin > 0 && t.SeedingTime >= int64(r.seedMin)*60 {
					if err := s.Q.Delete(ctx, r.hash, true); err != nil {
						errs = append(errs, err)
						continue
					}
					_, _ = s.DB.Exec(`UPDATE download SET state='removed', removed_at=? WHERE id=?`, now.UTC().Format(time.RFC3339), r.id)
					s.event(now, r.kind, r.media, "seed_done", r.title, fmt.Sprintf("seed %d min", t.SeedingTime/60))
					s.emit("seed_done", r.kind, r.media, r.title, fld("seed", "Seed effectué", humanSeed(int(t.SeedingTime/60))), fld("indexer", "Indexeur", r.indexer))
				} else if r.seedMin > 0 && t.SeedLimit != r.seedMin {
					// posée après l'import seulement : un torrent pas encore importé ne doit jamais partir tout seul
					if err := s.Q.SetSeedLimit(ctx, r.hash, r.seedMin); err != nil {
						errs = append(errs, err)
					}
				}
			case t.State == "error" || t.State == "missingFiles":
				if !s.errorLongEnough(r.hash, now) {
					continue // en observation : qBittorrent peut se rétablir (disque, chemin)
				}
				s.clearError(r.hash)
				s.fail(now, r.id, r.kind, r.media, r.title, r.indexer, r.hash, "qBittorrent: "+t.State)
			case t.Stable() && r.state != "completed":
				_, _ = s.DB.Exec(`UPDATE download SET state='completed', completed_at=? WHERE id=?`, now.UTC().Format(time.RFC3339), r.id)
				s.event(now, r.kind, r.media, "download_completed", r.title, "")
				s.emit("download_completed", r.kind, r.media, r.title, fld("size", "Taille", humanSize(t.Size)))
				if err := s.importOne(r.id, t.ContentPath, now); err != nil {
					errs = append(errs, err)
				}
			case r.state == "completed":
				if t.Stable() { // import reporté (erreur d'E/S, mode dry_run) : on réessaie
					if err := s.importOne(r.id, t.ContentPath, now); err != nil {
						errs = append(errs, err)
					}
				}
			case t.Progress > 0 && r.state == "grabbed":
				_, _ = s.DB.Exec(`UPDATE download SET state='downloading', detail=CASE WHEN detail=? THEN '' ELSE detail END WHERE id=?`, noSource, r.id)
			case r.state == "grabbed" && (t.State == "stalledDL" || t.State == "metaDL" || t.State == "forcedMetaDL"):
				if at, err := time.Parse(time.RFC3339, r.grabbedAt); err == nil && now.Sub(at) >= noSourceAfter {
					_, _ = s.DB.Exec(`UPDATE download SET detail=? WHERE id=? AND detail=''`, noSource, r.id)
				}
			}
		}
	}
	return errors.Join(errs...)
}

// RemovedInClient : le torrent a été supprimé dans qBittorrent avant l'import. Le téléchargement quitte Activité, sans
// échec ni blocage ; ce détail empêche de reprendre la même release toute seule (un choix manuel reste possible).
const RemovedInClient = "non importé : torrent supprimé dans qBittorrent"

// removedAfter : durée d'absence d'un torrent, quand qBittorrent liste bien les autres, avant de conclure à son retrait.
const removedAfter = 2 * time.Minute

func (s *Service) lost(now time.Time, id int, kind string, media int, title, indexer, hash, state, grabbedAt string, listed int) {
	// une liste vide ou incomplète (qBittorrent qui redémarre) ne doit rien conclure : l'absence doit durer (ErrorAfter)
	if state != "imported" && (state != "grabbed" || s.wasSeen(hash)) {
		// déjà vu dans qBittorrent puis disparu : quelqu'un l'a supprimé. Les autres torrents sont toujours listés, donc
		// ce n'est pas un redémarrage : inutile d'attendre davantage.
		if listed == 0 && !s.errorLongEnough(absent+hash, now) || listed > 0 && !s.errorFor(absent+hash, now, removedAfter) {
			return
		}
		s.clearError(absent + hash)
		_, _ = s.DB.Exec(`UPDATE download SET state='removed', removed_at=?, detail=? WHERE id=?`, now.UTC().Format(time.RFC3339), RemovedInClient, id)
		_, _ = s.DB.Exec(`DELETE FROM setting WHERE key=?`, manualKey(id))
		s.event(now, kind, media, "removed", title, "torrent supprimé dans qBittorrent")
		return
	}
	if !s.errorLongEnough(absent+hash, now) {
		return
	}
	if state == "imported" { // déjà importé : le fichier est dans la bibliothèque
		var seedMin int
		var at, why string
		_ = s.DB.QueryRow(`SELECT seed_minutes, COALESCE(imported_at,''), detail FROM download WHERE id=?`, id).Scan(&seedMin, &at, &why)
		done := false
		if t, err := time.Parse(time.RFC3339, at); err == nil && seedMin > 0 {
			done = now.Sub(t) >= time.Duration(seedMin)*time.Minute // le temps est écoulé : qBittorrent l'a retiré lui-même
		}
		if !strings.HasPrefix(why, "non importé") { // gardé : il empêche de reprendre la même release
			why = "retiré hors de mediahub"
			if done {
				why = ""
			}
		}
		_, _ = s.DB.Exec(`UPDATE download SET state='removed', removed_at=?, detail=? WHERE id=?`, now.UTC().Format(time.RFC3339), why, id)
		if done {
			s.event(now, kind, media, "seed_done", title, "retiré par qBittorrent")
			s.emit("seed_done", kind, media, title, fld("indexer", "Indexeur", indexer))
		}
		return
	}
	after := s.StallAfter
	if after == 0 {
		after = 6 * time.Hour
	}
	if t, err := time.Parse(time.RFC3339, grabbedAt); err == nil && now.Sub(t) < after {
		return // qBittorrent traite l'ajout de façon asynchrone
	}
	s.fail(now, id, kind, media, title, indexer, hash, "torrent absent de qBittorrent")
}

// absent préfixe, dans errSince, le premier constat d'un torrent introuvable.
const absent = "absent|"

// fail : le téléchargement est abandonné, la release est mise en liste de blocage et la recherche
// pourra reprendre sur une autre release.
func (s *Service) fail(now time.Time, id int, kind string, media int, title, indexer, hash, reason string) {
	// sans indexeur ni empreinte, la liste de blocage ne reconnaît pas la release : elle repartirait à chaque passage
	var ix, h string
	_ = s.DB.QueryRow(`SELECT indexer, info_hash FROM download WHERE id=?`, id).Scan(&ix, &h)
	if indexer == "" {
		indexer = ix
	}
	if hash == "" {
		hash = h
	}
	_, _ = s.DB.Exec(`UPDATE download SET state='failed', detail=? WHERE id=?`, reason, id)
	_, _ = s.DB.Exec(`INSERT INTO blocklist(kind,media_src_id,indexer,title,info_hash,reason,created_at) VALUES(?,?,?,?,?,?,?)`,
		kind, media, indexer, title, hash, reason, now.UTC().Format(time.RFC3339))
	s.event(now, kind, media, "download_failed", title, reason)
	s.emit("download_failed", kind, media, title, fld("reason", "Raison", reason), fld("indexer", "Indexeur", indexer))
	if s.Retry != nil {
		var season sql.NullInt64
		var eps string
		_ = s.DB.QueryRow(`SELECT season, episodes FROM download WHERE id=?`, id).Scan(&season, &eps)
		var nums []int
		_ = json.Unmarshal([]byte(eps), &nums)
		s.Retry(kind, media, int(season.Int64), nums)
	}
}

// groupKey : un téléchargement par film, ou par (série, saison, épisodes) pour les séries.
func groupKey(c observe.Candidate) string {
	if c.Result.Kind == "movie" {
		return fmt.Sprintf("m%09d", c.Result.MediaID)
	}
	return fmt.Sprintf("s%09d-%03d-%s", c.Result.MediaID, c.Result.Season, ints(c.Result.Episodes))
}

func seasonOf(c observe.Candidate) any {
	if c.Result.Kind != "series" || len(c.Result.Seasons) > 0 {
		return nil // pack de plusieurs saisons : voir la colonne seasons
	}
	return c.Result.Season
}

func seasonsOf(c observe.Candidate) string {
	if c.Result.Kind != "series" || len(c.Result.Seasons) == 0 {
		return ""
	}
	return ints(c.Result.Seasons)
}

func episodesOf(c observe.Candidate) string {
	if c.Result.Kind != "series" {
		return ""
	}
	return ints(c.Result.Episodes)
}

// ManualGrab envoie une release choisie par l'utilisateur. Garde-fous conservés : mode live, média possédé par
// mediahub. Ignorés volontairement : liste de blocage et rejets (l'utilisateur a tranché).
func (s *Service) ManualGrab(ctx context.Context, c observe.Candidate, now time.Time) error {
	if s.Mode != ModeLive || s.Q == nil {
		return fmt.Errorf("le téléchargement automatique n'est pas actif (mode live requis)")
	}
	if s.Categories[c.Result.Kind] == "" {
		return fmt.Errorf("type de média non automatisé")
	}
	var known int
	if err := s.DB.QueryRow(`SELECT 1 FROM media WHERE kind=? AND src_id=?`, c.Result.Kind, c.Result.MediaID).Scan(&known); err != nil {
		return fmt.Errorf("média inconnu")
	}
	s.grabMu.Lock()
	defer s.grabMu.Unlock()
	ok, err := s.grabOne(ctx, c, now)
	if err != nil {
		return err
	}
	if ok { // import : un choix manuel ne remplace pas un fichier mieux noté sans confirmation
		_, _ = s.DB.Exec(`UPDATE download SET manual=1 WHERE id=(SELECT MAX(id) FROM download WHERE kind=? AND media_src_id=? AND title=?)`, c.Result.Kind, c.Result.MediaID, c.Item.Title)
	}
	if !ok {
		return fmt.Errorf("cette release est déjà en cours de téléchargement ou déjà importée")
	}
	return nil
}

// noteSeen retient qu'un torrent a été listé par qBittorrent ; wasSeen le redit (oublié au redémarrage de mediahub : un
// torrent jamais parti reste alors traité comme un ajout qui n'a pas abouti).
func (s *Service) noteSeen(hash string) {
	s.errMu.Lock()
	if s.seen == nil {
		s.seen = map[string]bool{}
	}
	s.seen[hash] = true
	s.errMu.Unlock()
}

func (s *Service) wasSeen(hash string) bool {
	s.errMu.Lock()
	defer s.errMu.Unlock()
	return s.seen[hash]
}

// errorLongEnough : vrai quand le torrent est en erreur depuis au moins ErrorAfter (le premier constat démarre le compte).
func (s *Service) errorLongEnough(hash string, now time.Time) bool {
	after := s.ErrorAfter
	if after < 0 {
		return true
	}
	if after == 0 {
		after = time.Hour
	}
	return s.errorFor(hash, now, after)
}

// errorFor : vrai quand le constat dure depuis au moins after (le premier constat démarre le compte).
func (s *Service) errorFor(hash string, now time.Time, after time.Duration) bool {
	s.errMu.Lock()
	defer s.errMu.Unlock()
	first, ok := s.errSince[hash]
	if !ok {
		if s.errSince == nil {
			s.errSince = map[string]time.Time{}
		}
		s.errSince[hash] = now
		return false
	}
	return now.Sub(first) >= after
}

func (s *Service) clearError(hash string) {
	s.errMu.Lock()
	delete(s.errSince, hash)
	s.errMu.Unlock()
}

// episodeTag : « S01E03 », « S01E01–E04 » ou « S01 » (saison entière) pour la release suivie sous ce nom ; vide pour un film.
func (s *Service) episodeTag(release string) string {
	var season sql.NullInt64
	var eps string
	if s.DB.QueryRow(`SELECT season, episodes FROM download WHERE title=? ORDER BY id DESC LIMIT 1`, release).Scan(&season, &eps) != nil || !season.Valid {
		return ""
	}
	var n []int
	_ = json.Unmarshal([]byte(eps), &n)
	sort.Ints(n)
	switch len(n) {
	case 0:
		return fmt.Sprintf("S%02d", season.Int64)
	case 1:
		return fmt.Sprintf("S%02dE%02d", season.Int64, n[0])
	}
	return fmt.Sprintf("S%02dE%02d–E%02d", season.Int64, n[0], n[len(n)-1])
}
