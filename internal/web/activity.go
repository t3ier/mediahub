package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"mediahub/internal/fr"
	"mediahub/internal/grab"
	"mediahub/internal/search"
	"mediahub/internal/store"
)

type dlRow struct {
	ID, MediaID                                 int64
	Poster                                      string
	Title, Kind, State, StateLabel, Detail      string
	Indexer, Quality, Size, When, Scope, Target string
	Ago, Class, Icon                            string
	Actionable                                  bool
	Hash                                        string
	Paused                                      bool // torrent arrêté dans qBittorrent
	HasPct                                      bool // avancement en direct connu (qBittorrent a répondu)
	Importing                                   bool
	InfoURL                                     string // page de la release chez l'indexeur
	Pct                                         int
	Speed                                       string
	Wait                                        int       // qBittorrent ne télécharge pas : 1 sans source, 2 recherche des informations, 3 en file
	At                                          time.Time // date de lancement, pour le tri
	Bytes                                       int64     // taille en octets, pour le tri
}

type histRow struct {
	When, Ago, Event, Title, Detail, Kind, Icon, Class string
	MediaID                                            int64
	Media, Poster                                      string
	Times                                              int // échecs identiques regroupés
}

type evOpt struct{ Key, Label string }
type blockRow struct {
	ID, MediaID                              int64
	Poster                                   string
	Title, Indexer, Reason, When, Ago, Media string
}
type wantRow struct {
	ID               int64
	Title, What, Air string
	Poster           string
	Queued           bool
	Last, LastAt     string // résultat de la dernière recherche, et depuis quand
}

type activityData struct {
	Tab         string
	Queue       []dlRow
	History     []histRow
	Blocklist   []blockRow
	Missing     []wantRow
	Level       string
	LoadErr     string
	MissingN    int
	MissingDL   int    // manquants qu'un téléchargement en cours va apporter
	Searching   string // « 12 / 160 (films et saisons) » pendant une recherche des manquants
	QueueN      int
	HistoryN    int
	BlockN      int
	Events      []evOpt
	Event       string
	Page, Pages int
	Prev, Next  string
	Sorts       []colHead // tri de la file d'attente (liens)
	SortLabel   string
	Filter, Q   string // file d'attente : filtre d'état et recherche
	Chips       []chip
	FailedN     int // téléchargements en échec dans la file (bouton « Tout relancer »)
}

const activityPage = 50

// paginate renseigne Page/Pages/Prev/Next pour `total` lignes et renvoie le décalage SQL.
func (d *activityData) paginate(r *http.Request, total int, base string) int {
	d.Pages = max(1, (total+activityPage-1)/activityPage)
	p, _ := strconv.Atoi(r.URL.Query().Get("page"))
	d.Page = min(max(p, 1), d.Pages)
	sep := "?"
	if strings.Contains(base, "?") {
		sep = "&"
	}
	if d.Page > 1 {
		d.Prev = base + sep + "page=" + strconv.Itoa(d.Page-1)
	}
	if d.Page < d.Pages {
		d.Next = base + sep + "page=" + strconv.Itoa(d.Page+1)
	}
	return (d.Page - 1) * activityPage
}

var stateLabels = map[string]string{
	"dry_run": "simulation", "grabbed": "envoyé à qBittorrent", "downloading": "en cours", "completed": "terminé, import en attente",
	"quarantine": "en quarantaine (action requise)", "imported": "importé", "failed": "échec", "removed": "retiré",
}

var eventLabels = map[string]string{
	"grabbed": "Téléchargement lancé", "download_completed": "Téléchargement terminé", "imported": "Ajouté à la bibliothèque après téléchargement",
	"download_failed": "Téléchargement ou import échoué", "grab_failed": "Envoi à qBittorrent échoué", "quarantine": "Mis en quarantaine",
	"blocklisted": "Release bloquée", "duplicate_skipped": "Doublon non importé", "seed_done": "Partage terminé, torrent retiré",
	"removed": "Téléchargement retiré ou relancé à la main", "added": "Média ajouté au suivi", "media_deleted": "Média supprimé",
	"media_moved": "Dossier du média déplacé", "media_move_failed": "Déplacement de dossier échoué", "file_deleted": "Fichier supprimé",
	"renamed": "Fichiers renommés", "config": "Réglage importé", "config_edit": "Réglage modifié", "task_edit": "Tâche planifiée modifiée",
	"task_run": "Tâche lancée à la main", "restore": "Sauvegarde restaurée", "system": "Service mediahub",
	"dry_run_grab": "Simulation de téléchargement", "dry_run_import": "Simulation d'import",
}

func label(m map[string]string, k string) string {
	if v, ok := m[k]; ok {
		return v
	}
	return k
}

func (s *Server) activity(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	tab := r.URL.Query().Get("onglet")
	if tab != "historique" && tab != "blocklist" && tab != "manquants" {
		tab = "file"
	}
	d := activityData{Tab: tab}
	db := s.Store.DB
	_ = db.QueryRow(`SELECT COUNT(*) FROM download WHERE state IN ('grabbed','downloading','completed','quarantine','failed','dry_run')`).Scan(&d.QueueN) // mêmes états que la liste
	_ = db.QueryRow(`SELECT COUNT(*) FROM download WHERE state='failed'`).Scan(&d.FailedN)
	_ = db.QueryRow(`SELECT COUNT(*) FROM history`).Scan(&d.HistoryN)
	_ = db.QueryRow(`SELECT COUNT(*) FROM blocklist`).Scan(&d.BlockN)
	d.MissingN = s.missingCount()
	d.MissingDL = s.missingDownloading()
	d.Searching = s.missingProgress()
	// Les affiches sont cherchées une fois le curseur de la liste refermé : la base n'a qu'une connexion, une requête
	// lancée pendant le parcours des lignes attendrait indéfiniment.
	ref := s.mediaRefs()
	var srcs []int
	switch tab {
	case "file":
		rows, err := db.Query(`SELECT d.id, d.kind, d.title, d.state, d.detail, d.indexer, d.quality, d.size, d.grabbed_at, d.season, d.episodes, d.seasons, d.media_src_id, d.info_hash, d.info_url,
			COALESCE((SELECT title FROM media m WHERE m.kind=d.kind AND m.src_id=d.media_src_id),'(média supprimé)')
			FROM download d WHERE d.state IN ('grabbed','downloading','completed','quarantine','failed','dry_run') ORDER BY d.id DESC`)
		if err != nil {
			s.fail(w, err)
			return
		}
		defer rows.Close()
		for rows.Next() {
			var x dlRow
			var size int64
			var at, eps, seasons string
			var season *int
			var msrc int
			if rows.Scan(&x.ID, &x.Kind, &x.Title, &x.State, &x.Detail, &x.Indexer, &x.Quality, &size, &at, &season, &eps, &seasons, &msrc, &x.Hash, &x.InfoURL, &x.Target) != nil {
				continue
			}
			x.StateLabel = label(stateLabels, x.State)
			if size > 0 {
				x.Size, x.Bytes = humanSize(size), size
			}
			if t, err := time.Parse(time.RFC3339, at); err == nil {
				x.When, x.Ago, x.At = fr.DateTime(t), fr.Ago(t, time.Now()), t
			}
			x.Class, x.Icon = map[string]string{"downloading": "info", "grabbed": "info", "completed": "ok", "quarantine": "warn", "failed": "err"}[x.State],
				map[string]string{"downloading": "telechargement", "grabbed": "telechargement", "completed": "ok", "quarantine": "attention", "failed": "erreur", "dry_run": "play"}[x.State]
			if season != nil {
				var nums []int
				_ = json.Unmarshal([]byte(eps), &nums)
				sort.Ints(nums)
				x.Scope = scopeText(*season, nums)
			}
			if seasons != "" && seasons != "[]" { // pack de plusieurs saisons
				var all []int
				_ = json.Unmarshal([]byte(seasons), &all)
				codes := make([]string, len(all))
				for i, n := range all {
					codes[i] = scopeText(n, nil)
				}
				x.Scope = strings.Join(codes, " ")
			}
			x.Actionable = x.State != "dry_run"
			srcs = append(srcs, msrc)
			d.Queue = append(d.Queue, x)
		}
		rows.Close()
		s.queueProgress(r.Context(), d.Queue)
		for i := range d.Queue {
			pct, importing := grab.Importing(int(d.Queue[i].ID))
			markImport(&d.Queue[i], pct, importing)
		}
		for i := range d.Queue { // avant le tri : les affiches suivent leur ligne
			if m, ok := ref(d.Queue[i].Kind, srcs[i]); ok {
				d.Queue[i].MediaID, d.Queue[i].Poster = m.ID, m.Poster
			}
		}
		d.Sorts, d.SortLabel = sortQueue(d.Queue, r.URL.Query())
		filterQueue(&d, r)
	case "historique":
		d.Event = r.URL.Query().Get("evenement")
		where := ""
		var args []any
		if d.Event != "" {
			where = ` WHERE event=?`
			args = append(args, d.Event)
		}
		var total int
		_ = db.QueryRow(`SELECT COUNT(*) FROM (SELECT 1 FROM history`+where+groupeEchecs+`)`, args...).Scan(&total)
		base := "/activite?onglet=historique"
		if d.Event != "" {
			base += "&evenement=" + url.QueryEscape(d.Event)
		}
		off := d.paginate(r, total, base)
		// MAX(id) : les autres colonnes viennent alors de la dernière des lignes regroupées (SQLite).
		rows, err := db.Query(`SELECT MAX(id), COUNT(*), at, event, title, detail, kind, media_src_id FROM history`+where+groupeEchecs+` ORDER BY 1 DESC LIMIT ? OFFSET ?`, append(args, activityPage, off)...)
		if err != nil {
			s.fail(w, err)
			return
		}
		defer rows.Close()
		for rows.Next() {
			var h histRow
			var at string
			var msrc int
			var id int64
			if rows.Scan(&id, &h.Times, &at, &h.Event, &h.Title, &h.Detail, &h.Kind, &msrc) != nil {
				continue
			}
			srcs = append(srcs, msrc)
			if t, err := time.Parse(time.RFC3339, at); err == nil {
				h.Ago = fr.Ago(t, time.Now())
				at = fr.DateTime(t)
			}
			st, ok := eventStyle[h.Event]
			if !ok {
				st = [2]string{"info", ""}
			}
			h.Icon, h.Class = st[0], st[1]
			h.When, h.Event = at, label(eventLabels, h.Event)
			d.History = append(d.History, h)
		}
		rows.Close()
		for i := range d.History {
			if m, ok := ref(d.History[i].Kind, srcs[i]); ok {
				d.History[i].MediaID, d.History[i].Media, d.History[i].Poster = m.ID, m.Title, m.Poster
			}
		}
		er, err := db.Query(`SELECT DISTINCT event FROM history ORDER BY event`)
		if err == nil {
			for er.Next() {
				var e string
				if er.Scan(&e) == nil {
					d.Events = append(d.Events, evOpt{e, label(eventLabels, e)})
				}
			}
			er.Close()
			sort.Slice(d.Events, func(i, j int) bool { return d.Events[i].Label < d.Events[j].Label })
		}
	case "blocklist":
		var total int
		_ = db.QueryRow(`SELECT COUNT(*) FROM blocklist`).Scan(&total)
		off := d.paginate(r, total, "/activite?onglet=blocklist")
		rows, err := db.Query(`SELECT b.id, b.title, b.indexer, b.reason, b.created_at, b.kind, b.media_src_id FROM blocklist b ORDER BY b.id DESC LIMIT ? OFFSET ?`, activityPage, off)
		if err != nil {
			s.fail(w, err)
			return
		}
		defer rows.Close()
		var kinds []string
		for rows.Next() {
			var b blockRow
			var at, kind string
			var msrc int
			if rows.Scan(&b.ID, &b.Title, &b.Indexer, &b.Reason, &at, &kind, &msrc) != nil {
				continue
			}
			srcs, kinds = append(srcs, msrc), append(kinds, kind)
			if t, err := time.Parse(time.RFC3339, at); err == nil {
				b.When, b.Ago = fr.DateTime(t), fr.Ago(t, time.Now())
			}
			d.Blocklist = append(d.Blocklist, b)
		}
		rows.Close()
		for i := range d.Blocklist {
			if m, ok := ref(kinds[i], srcs[i]); ok {
				d.Blocklist[i].MediaID, d.Blocklist[i].Media, d.Blocklist[i].Poster = m.ID, m.Title, m.Poster
			}
		}
	case "manquants":
		today := time.Now().Format("2006-01-02")
		off := d.paginate(r, d.MissingN, "/activite?onglet=manquants")
		rows, err := db.Query(`SELECT m.id, m.title, 'Film', substr(COALESCE(json_extract(m.raw,'$.digitalRelease'), json_extract(m.raw,'$.physicalRelease'), json_extract(m.raw,'$.inCinemas'), ''), 1, 10), 0, 0, COALESCE((SELECT json_extract(j.value,'$.remoteUrl') FROM json_each(m.raw,'$.images') j WHERE json_extract(j.value,'$.coverType')='poster' LIMIT 1),'') FROM media m WHERE m.kind='movie' AND m.monitored=1 AND NOT EXISTS (SELECT 1 FROM media_file f WHERE f.media_id=m.id)
			UNION ALL
			SELECT m.id, m.title, printf('S%02dE%02d - %s', e.season, e.number, e.title), e.air_date, e.season, e.number, COALESCE((SELECT json_extract(j.value,'$.remoteUrl') FROM json_each(m.raw,'$.images') j WHERE json_extract(j.value,'$.coverType')='poster' LIMIT 1),'') FROM episode e JOIN media m ON m.id=e.media_id
			WHERE m.monitored=1 AND e.monitored=1 AND e.season>0 AND e.file_src_id=0 AND e.air_date<>'' AND e.air_date<=?
			ORDER BY 4 DESC, 2 LIMIT ? OFFSET ?`, today, activityPage, off)
		if err != nil {
			s.fail(w, err)
			return
		}
		defer rows.Close()
		var lus []wantRow
		var ou [][2]int
		for rows.Next() {
			var x wantRow
			var se, n int
			if rows.Scan(&x.ID, &x.Title, &x.What, &x.Air, &se, &n, &x.Poster) == nil {
				x.Air = fr.ISODate(x.Air)
				lus, ou = append(lus, x), append(ou, [2]int{se, n})
			}
		}
		rows.Close() // la base n'a qu'une connexion
		file := s.queued()
		for i, x := range lus {
			se, n := ou[i][0], ou[i][1]
			x.Queued = file[fmt.Sprint(x.ID)] || (se > 0 && (file[fmt.Sprintf("%d:%d", x.ID, se)] || file[fmt.Sprintf("%d:%d:%d", x.ID, se, n)]))
			// le plus précis d'abord : l'épisode, sa saison, puis le média entier
			var at string
			if db.QueryRow(`SELECT message, at FROM search_result WHERE media_id=? AND (season=? AND episode IN (?, 0) OR season=0 AND episode=0) ORDER BY season DESC, episode DESC LIMIT 1`, x.ID, se, n).Scan(&x.Last, &at) == nil {
				if t, err := time.Parse(time.RFC3339, at); err == nil {
					x.LastAt = t.Local().Format("02/01 à 15:04")
				}
			}
			d.Missing = append(d.Missing, x)
		}
	}
	s.render(w, "activite", http.StatusOK, view{Title: "Activité", User: sess.UserName, CSRF: sess.CSRF, Flash: r.URL.Query().Get("m"), Data: d})
}

// mediaRef : le média d'une ligne d'activité (lien vers sa fiche, affiche).
type mediaRef struct {
	ID            int64
	Title, Poster string
}

// mediaRefs renvoie une recherche de média par (type, identifiant source), mémorisée le temps d'une requête.
func (s *Server) mediaRefs() func(kind string, src int) (mediaRef, bool) {
	type key struct {
		kind string
		src  int
	}
	seen := map[key]*mediaRef{}
	return func(kind string, src int) (mediaRef, bool) {
		if kind != "series" && kind != "movie" {
			return mediaRef{}, false
		}
		k := key{kind, src}
		if m, ok := seen[k]; ok {
			if m == nil {
				return mediaRef{}, false
			}
			return *m, true
		}
		var m mediaRef
		if s.Store.DB.QueryRow(`SELECT m.id, m.title, COALESCE((SELECT json_extract(j.value,'$.remoteUrl') FROM json_each(m.raw,'$.images') j WHERE json_extract(j.value,'$.coverType')='poster' LIMIT 1),'') FROM media m WHERE m.kind=? AND m.src_id=?`, kind, src).Scan(&m.ID, &m.Title, &m.Poster) != nil {
			seen[k] = nil
			return mediaRef{}, false
		}
		seen[k] = &m
		return m, true
	}
}

func (s *Server) logHistory(kind string, media int, event, title, detail string) {
	_, _ = s.Store.DB.Exec(`INSERT INTO history(at,kind,media_src_id,event,title,detail) VALUES(?,?,?,?,?,?)`,
		time.Now().UTC().Format(time.RFC3339), kind, media, event, title, detail)
}

// dropTorrent retire le torrent de qBittorrent avec ses fichiers de téléchargement : la bibliothèque a son propre lien
// (hardlink ou copie), elle n'est pas touchée.
func (s *Server) dropTorrent(ctx context.Context, hash string) {
	if s.Auto == nil || hash == "" {
		return
	}
	if svc := s.Auto(); svc != nil && svc.Q != nil {
		if err := svc.Q.Delete(ctx, hash, true); err != nil {
			s.Log.Warn("retrait du torrent", "err", err)
		}
	}
}

func (s *Server) activityRemove(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	s.changeDownload(w, r, false)
}
func (s *Server) activityBlock(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	s.changeDownload(w, r, true)
}

func (s *Server) changeDownload(w http.ResponseWriter, r *http.Request, block bool) {
	id, _ := strconv.Atoi(r.PostFormValue("id"))
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	if !s.endDownload(ctx, id, block) {
		backToQueue(w, r, "Téléchargement introuvable ou déjà terminé")
		return
	}
	backToQueue(w, r, "Fait")
}

// activityRemoveMany retire les téléchargements cochés dans la file (mêmes effets que le retrait un par un).
func (s *Server) activityRemoveMany(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	_ = r.ParseForm()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Minute)
	defer cancel()
	n := 0
	for _, v := range r.PostForm["id"] {
		if id, err := strconv.Atoi(v); err == nil && s.endDownload(ctx, id, false) {
			n++
		}
	}
	backToQueue(w, r, fmt.Sprintf("Téléchargements retirés : %d", n))
}

// endDownload retire le torrent et clôt le suivi (en le mettant en liste de blocage si block).
func (s *Server) endDownload(ctx context.Context, id int, block bool) bool {
	var kind, title, indexer, hash, state string
	var media int
	err := s.Store.DB.QueryRow(`SELECT kind, media_src_id, title, indexer, info_hash, state FROM download WHERE id=?`, id).Scan(&kind, &media, &title, &indexer, &hash, &state)
	if err != nil || state == "imported" || state == "removed" || state == "dry_run" {
		return false
	}
	s.dropTorrent(ctx, hash)
	now := time.Now().UTC().Format(time.RFC3339)
	if block {
		_, _ = s.Store.DB.Exec(`INSERT INTO blocklist(kind,media_src_id,indexer,title,info_hash,reason,created_at) VALUES(?,?,?,?,?,?,?)`,
			kind, media, indexer, title, hash, "mis en liste de blocage manuellement", now)
		_, _ = s.Store.DB.Exec(`UPDATE download SET state='failed', detail='bloqué manuellement' WHERE id=?`, id)
		s.logHistory(kind, media, "blocklisted", title, "bloqué manuellement")
	} else {
		_, _ = s.Store.DB.Exec(`UPDATE download SET state='removed', removed_at=?, detail='retiré manuellement' WHERE id=?`, now, id)
		s.logHistory(kind, media, "removed", title, "retiré manuellement")
	}
	return true
}

func (s *Server) blocklistDelete(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	id, _ := strconv.Atoi(r.PostFormValue("id"))
	_, _ = s.Store.DB.Exec(`DELETE FROM blocklist WHERE id=?`, id)
	http.Redirect(w, r, "/activite?onglet=blocklist&m=Entrée+retirée+de+la+liste+de+blocage", http.StatusSeeOther)
}

// failedEvents : les événements d'échec de l'historique ; groupeEchecs n'en montre qu'un par release répétée.
const failedEvents = `('download_failed','grab_failed')`
const groupeEchecs = ` GROUP BY CASE WHEN event IN ` + failedEvents + ` THEN event||title ELSE id END`

// clearFailures efface les échecs : les téléchargements en échec quittent la file (la liste de blocage est gardée) et
// les lignes d'échec quittent l'historique.
func (s *Server) clearFailures(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	var hashes []string
	rows, err := s.Store.DB.Query(`SELECT info_hash FROM download WHERE state='failed'`)
	if err != nil {
		s.fail(w, err)
		return
	}
	for rows.Next() {
		var h string
		if rows.Scan(&h) == nil {
			hashes = append(hashes, h)
		}
	}
	rows.Close()
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	for _, h := range hashes {
		s.dropTorrent(ctx, h)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = s.Store.DB.Exec(`UPDATE download SET state='removed', removed_at=?, detail='échec effacé' WHERE state='failed'`, now)
	if _, err := s.Store.DB.Exec(`DELETE FROM history WHERE event IN ` + failedEvents); err != nil {
		s.fail(w, err)
		return
	}
	backToQueue(w, r, "Échecs effacés")

}

// missingCount : épisodes sortis et films suivis sans fichier (badge d'onglet).
func (s *Server) missingCount() int {
	var n int
	today := time.Now().Format("2006-01-02")
	_ = s.Store.DB.QueryRow(`SELECT (SELECT COUNT(*) FROM media m WHERE m.kind='movie' AND m.monitored=1 AND NOT EXISTS (SELECT 1 FROM media_file f WHERE f.media_id=m.id))
		+ (SELECT COUNT(*) FROM episode e JOIN media m ON m.id=e.media_id WHERE m.monitored=1 AND e.monitored=1 AND e.season>0 AND e.file_src_id=0 AND e.air_date<>'' AND e.air_date<=?)`, today).Scan(&n)
	return n
}

// missingDownloading compte, parmi les manquants, ceux qu'un téléchargement en cours doit apporter.
func (s *Server) missingDownloading() (n int) {
	file := s.queued()
	if len(file) == 0 {
		return 0
	}
	rows, err := s.Store.DB.Query(`SELECT m.id, 0, 0 FROM media m WHERE m.kind='movie' AND m.monitored=1 AND NOT EXISTS (SELECT 1 FROM media_file f WHERE f.media_id=m.id)
		UNION ALL SELECT m.id, e.season, e.number FROM episode e JOIN media m ON m.id=e.media_id
		WHERE m.monitored=1 AND e.monitored=1 AND e.season>0 AND e.file_src_id=0 AND e.air_date<>'' AND e.air_date<=?`, time.Now().Format("2006-01-02"))
	if err != nil {
		return 0
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var season, num int
		if rows.Scan(&id, &season, &num) == nil && (file[fmt.Sprint(id)] || season > 0 && (file[fmt.Sprintf("%d:%d", id, season)] || file[fmt.Sprintf("%d:%d:%d", id, season, num)])) {
			n++
		}
	}
	return n
}

// queueProgress ajoute l'avancement en direct aux téléchargements en cours.
// qBittorrent est interrogé avec un délai court : s'il ne répond pas, la file s'affiche sans avancement.
func (s *Server) queueProgress(ctx context.Context, rows []dlRow) {
	if s.Auto == nil {
		return
	}
	svc := s.Auto()
	if svc == nil || svc.Q == nil {
		return
	}
	need := false
	for _, x := range rows {
		if x.State == "downloading" || x.State == "grabbed" {
			need = true
		}
	}
	if !need {
		return
	}
	cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	live := s.torrents(cctx, svc.Live)
	for i := range rows {
		x := &rows[i]
		t, ok := live[strings.ToLower(x.Hash)]
		if !ok || (x.State != "downloading" && x.State != "grabbed") {
			continue
		}
		x.HasPct, x.Pct, x.Paused = true, int(t.Progress*100), t.Paused()
		if t.Progress >= 1 { // fini dans qBittorrent : mediahub ne l'a pas encore importé
			x.StateLabel, x.Class, x.Icon = "terminé, à importer", "ok", "ok"
			continue
		}
		if x.Paused {
			x.StateLabel, x.Class, x.Icon = "en pause", "warn", "pause"
			continue
		}
		switch t.State {
		case "stalledDL":
			x.Wait, x.StateLabel, x.Class = 1, "en attente de sources", ""
		case "metaDL", "forcedMetaDL":
			x.Wait, x.StateLabel, x.Class = 2, "récupération des informations", ""
		case "queuedDL":
			x.Wait, x.StateLabel, x.Class = 3, "dans la file de qBittorrent", ""
		case "checkingDL", "checkingUP", "checkingResumeData":
			x.StateLabel = "vérification"
		case "downloading", "forcedDL":
			x.StateLabel = "en cours"
		}
		if t.DLSpeed > 0 && x.Wait == 0 {
			x.Speed = speedText(t.DLSpeed) // sert à classer ce qui avance vraiment
		}
	}
}

// activityPause met en pause ou reprend le torrent d'un téléchargement, dans qBittorrent (action « pause » ou « reprendre »).
func (s *Server) activityPause(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	id, _ := strconv.Atoi(r.PostFormValue("id"))
	pause := r.PostFormValue("action") != "reprendre"
	var hash, state string
	if err := s.Store.DB.QueryRow(`SELECT info_hash, state FROM download WHERE id=?`, id).Scan(&hash, &state); err != nil || state == "dry_run" || state == "imported" || state == "removed" {
		backToQueue(w, r, "Téléchargement introuvable ou déjà terminé")
		return
	}
	svc := (*grab.Service)(nil)
	if s.Auto != nil {
		svc = s.Auto()
	}
	if svc == nil || svc.Q == nil {
		backToQueue(w, r, "qBittorrent n'est pas configuré")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	pauser, ok := svc.Q.(interface {
		SetPaused(ctx context.Context, hash string, paused bool) error
	})
	if !ok {
		backToQueue(w, r, "Pause indisponible avec ce client qBittorrent")
		return
	}
	defer s.forgetTorrents() // l'état change : la page suivante le relit
	if err := pauser.SetPaused(ctx, strings.ToLower(hash), pause); err != nil {
		backToQueue(w, r, "qBittorrent n'a pas répondu : "+fr.Explain("qBittorrent", err.Error()))
		return
	}
	msg := "Téléchargement repris"
	if pause {
		msg = "Téléchargement mis en pause"
	}
	backToQueue(w, r, msg)
}

// speedText : le débit toujours en Mo/s, avec une décimale (« 4,2 Mo/s », « 0,3 Mo/s »).
func speedText(bps int64) string {
	return strings.Replace(strconv.FormatFloat(float64(bps)/1048576, 'f', 1, 64), ".", ",", 1) + " Mo/s"
}

// queueSorts : tris proposés pour la file d'attente (liste blanche). First = sens au premier clic.
var queueSorts = []struct{ Key, Label, First string }{
	{"date", "Date", "desc"}, {"avancement", "Avancement", "desc"}, {"etat", "État", "asc"}, {"nom", "Nom", "asc"},
}

// markImport : un import en attente est un téléchargement fini (100 %) ; pendant l'import, la barre suit l'import.
func markImport(x *dlRow, pct int, importing bool) {
	if importing || x.State == "completed" || x.State == "quarantine" {
		x.HasPct, x.Pct, x.Paused, x.Wait, x.Speed = true, 100, false, 0, ""
	}
	if importing {
		x.Importing, x.HasPct, x.Pct, x.StateLabel, x.Class, x.Icon = true, true, pct, "import en cours", "import", "telechargement"
	}
}

// progressGroup : ordre par avancement demandé : import en cours, terminé, en cours de téléchargement, puis le reste.
func progressGroup(x dlRow) int {
	switch {
	case x.Importing:
		return 4
	case x.State == "quarantine": // action requise
		return 3
	case x.State != "failed" && x.HasPct && x.Pct >= 100:
		return 2
	case (x.State == "downloading" || x.State == "grabbed") && !x.Paused && x.Wait == 0:
		return 1
	}
	return 0
}

// stateRank classe les états du plus actif au plus terminé ; ce qui attend qBittorrent passe en dernier.
func stateRank(x dlRow) int {
	switch {
	case x.Importing:
		return -1
	case x.Wait > 0 && !x.Paused:
		return 10 + x.Wait
	case x.State == "downloading" && !x.Paused:
		return 0
	case x.State == "grabbed" && !x.Paused:
		return 1
	case x.Paused:
		return 2
	case x.State == "quarantine":
		return 3
	case x.State == "failed":
		return 4
	case x.State == "completed":
		return 5
	}
	return 6
}

// sortQueue trie la file d'attente selon ?tri= et ?sens= (défaut : les plus avancés d'abord) et renvoie les liens des
// en-têtes de tri. Le tri se fait ici et non en SQL : l'avancement vient de qBittorrent, pas de la base.
func sortQueue(rows []dlRow, qs url.Values) ([]colHead, string) {
	key, dir := qs.Get("tri"), qs.Get("sens")
	known := false
	for _, c := range queueSorts {
		if c.Key == key {
			known = true
			if dir != "asc" && dir != "desc" {
				dir = c.First
			}
		}
	}
	if !known {
		key, dir = "avancement", "desc"
	}
	less := map[string]func(a, b dlRow) int{
		"date": func(a, b dlRow) int { return a.At.Compare(b.At) },
		"nom":  func(a, b dlRow) int { return strings.Compare(strings.ToLower(a.Title), strings.ToLower(b.Title)) },
		"etat": func(a, b dlRow) int {
			if c := cmpInt(int64(stateRank(a)), int64(stateRank(b))); c != 0 {
				return c
			}
			return cmpInt(int64(b.Pct), int64(a.Pct)) // à état égal, le plus avancé d'abord
		},
		"avancement": func(a, b dlRow) int { // sans avancement connu : toujours après ceux qui en ont un, quel que soit le sens
			first := -1 // valeur de comparaison qui place « a » avant « b » dans le sens demandé
			if dir == "desc" {
				first = 1
			}
			switch {
			case a.HasPct && !b.HasPct:
				return first
			case !a.HasPct && b.HasPct:
				return -first
			}
			if c := cmpInt(int64(progressGroup(a)), int64(progressGroup(b))); c != 0 && a.HasPct {
				return c
			}
			return cmpInt(int64(a.Pct), int64(b.Pct))
		},
	}[key]
	sort.SliceStable(rows, func(i, j int) bool {
		c := less(rows[i], rows[j])
		if c == 0 { // à égalité : les plus récents d'abord, pour un ordre stable d'une actualisation à l'autre
			return rows[i].ID > rows[j].ID
		}
		if dir == "desc" {
			return c > 0
		}
		return c < 0
	})
	var heads []colHead
	label := ""
	for _, c := range queueSorts {
		h, next := colHead{Label: c.Label}, c.First
		if c.Key == key {
			h.Dir, label = dir, c.Label
			next = map[string]string{"asc": "desc", "desc": "asc"}[dir]
		}
		h.URL = "/activite?tri=" + c.Key + "&sens=" + next
		heads = append(heads, h)
	}
	return heads, label
}

func cmpInt(a, b int64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// ---------- relancer un téléchargement en échec ----------

// retryDownloads relance les téléchargements en échec donnés (tous si ids est nil) : la release est retirée de la liste de
// blocage, le téléchargement quitte la file, puis une nouvelle recherche automatique démarre en arrière-plan pour le même
// contenu (la même release sera reprise si elle reste la meilleure). Renvoie le nombre de téléchargements relancés.
func (s *Server) retryDownloads(ids []int) int {
	q := `SELECT id, kind, media_src_id, season, episodes, title, info_hash FROM download WHERE state='failed'`
	var args []any
	if ids != nil {
		if len(ids) == 0 {
			return 0
		}
		q += ` AND id IN (?` + strings.Repeat(",?", len(ids)-1) + `)`
		for _, id := range ids {
			args = append(args, id)
		}
	}
	type fail struct {
		id, media int
		kind, eps string
		title     string
		hash      string
		season    *int
	}
	rows, err := s.Store.DB.Query(q, args...)
	if err != nil {
		return 0
	}
	var list []fail
	for rows.Next() { // la base n'a qu'une connexion : on lit tout avant d'écrire
		var f fail
		if rows.Scan(&f.id, &f.kind, &f.media, &f.season, &f.eps, &f.title, &f.hash) == nil {
			list = append(list, f)
		}
	}
	rows.Close()
	now := time.Now().UTC().Format(time.RFC3339)
	seen := map[string]bool{}
	var targets []search.Target
	for _, f := range list {
		_, _ = s.Store.DB.Exec(`DELETE FROM blocklist WHERE (info_hash<>'' AND info_hash=?) OR (title=? AND kind=? AND media_src_id=?)`, f.hash, f.title, f.kind, f.media)
		_, _ = s.Store.DB.Exec(`UPDATE download SET state='removed', removed_at=?, detail='relancé' WHERE id=?`, now, f.id)
		s.logHistory(f.kind, f.media, "removed", f.title, "relancé manuellement")
		if s.Search == nil {
			continue
		}
		var mid int64
		if s.Store.DB.QueryRow(`SELECT id FROM media WHERE kind=? AND src_id=?`, f.kind, f.media).Scan(&mid) != nil {
			continue
		}
		season := 0
		if f.season != nil {
			season = *f.season
		}
		var nums []int
		_ = json.Unmarshal([]byte(f.eps), &nums)
		key := fmt.Sprintf("%d/%d/%v", mid, season, nums)
		if seen[key] {
			continue
		}
		seen[key] = true
		if t, ok := s.target(mid, season, nums); ok {
			targets = append(targets, t)
		}
	}
	if len(targets) > 0 {
		s.searchLater(targets)
	}
	return len(list)
}

func (s *Server) activityRetry(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	id, _ := strconv.Atoi(r.PostFormValue("id"))
	if s.retryDownloads([]int{id}) == 0 {
		backToQueue(w, r, "Ce téléchargement n'est plus en échec")
		return
	}
	backToQueue(w, r, "Relancé : nouvelle recherche en cours")
}

func (s *Server) activityRetryAll(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	n := s.retryDownloads(nil)
	backToQueue(w, r, fmt.Sprintf("Relancés : %d, recherches en arrière-plan", n))
}
