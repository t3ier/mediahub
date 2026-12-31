package web

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"mediahub/internal/grab"
	"mediahub/internal/observe"
	"mediahub/internal/search"
	"mediahub/internal/store"
)

// Résoudre un téléchargement arrêté (quarantaine ou échec) depuis la file d'attente : la raison, les fichiers reçus et les
// issues possibles, sans passer par le serveur.

type stuckFile struct {
	Name, Size string
	Code, Note string // série en quarantaine : ce que l'import ferait de ce fichier
	Import     bool
	Compare
}

// Compare : le fichier en place d'un épisode face à ce téléchargement.
type Compare struct {
	Known  bool // épisode de la série
	Exists bool // il a déjà un fichier sur le disque
	Old    int  // score de ce fichier
	New    int  // score de ce téléchargement
	Text   string
	Better bool // recommandé : rien en place, meilleur score, ou même score et meilleure qualité
}

// stuckEpisode : un épisode réel de la série, proposé dans les listes.
func (c Compare) Gap() string { return fmt.Sprintf("%d → %d", c.Old, c.New) }

// Class : pastille verte si le score monte, rouge s'il baisse, neutre à égalité.
func (c Compare) Class() string {
	switch {
	case c.New > c.Old:
		return "ok"
	case c.New < c.Old:
		return "err"
	}
	return ""
}

type stuckEpisode struct {
	Code   string
	Season string // titre du groupe, sur le premier épisode de chaque saison
	Compare
}

type stuckData struct {
	ID                             int
	Target, Release, Reason, State string
	CanSkip                        bool // série : des fichiers ne sont pas reconnus, les autres peuvent être importés
	Files                          []stuckFile
	More                           int
	Episodes                       []stuckEpisode
	Depart                         string // premier épisode proposé pour l’association dans l’ordre
	Match                          bool   // tableau des correspondances (série en quarantaine)
	Pick                           bool   // film en quarantaine : désigner la vidéo à importer
	Partial                        bool   // pack déjà importé : seuls les épisodes laissés de côté restent à décider
}

// skippable : les raisons de quarantaine qui viennent d'un fichier en trop, pas du reste du téléchargement.
func skippable(reason string) bool {
	for _, p := range []string{"épisode non identifié", "numérotation absolue", "fichier non rattachable", "épisode absolu", "fichier couvrant", "épisode S", "numéro absolu"} {
		if strings.HasPrefix(reason, p) {
			return true
		}
	}
	return false
}

type stuck struct {
	id, media                  int
	kind, title, indexer, hash string
	state, detail, episodes    string
	season                     int
	partial                    bool // pack déjà importé, dont des épisodes ont été laissés de côté
}

// leftMark : ce que l'import écrit quand il garde le fichier en place d'un épisode (voir grab).
const leftMark = "laissé(s)"

func (s *Server) stuckDownload(id int) (x stuck, ok bool) {
	err := s.Store.DB.QueryRow(`SELECT id, kind, media_src_id, title, indexer, info_hash, state, detail, COALESCE(season,0), episodes FROM download
		WHERE id=? AND (state IN ('quarantine','failed') OR state='imported' AND kind='series' AND instr(detail, ?)>0)`, id, leftMark).
		Scan(&x.id, &x.kind, &x.media, &x.title, &x.indexer, &x.hash, &x.state, &x.detail, &x.season, &x.episodes)
	x.partial = x.state == "imported"
	return x, err == nil
}

func isVideo(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".mkv", ".mp4", ".avi", ".m4v", ".ts":
		return true
	}
	return false
}

// matchFiles ne garde que les vidéos et indique pour chacune l'épisode reconnu et le sort du fichier en place.
func (s *Server) matchFiles(d *stuckData) {
	if s.Auto == nil || s.Auto() == nil {
		return
	}
	var videos []stuckFile
	var names []string
	for _, f := range d.Files {
		if isVideo(f.Name) {
			videos, names = append(videos, f), append(names, f.Name)
		}
	}
	found, err := s.Auto().Preview(d.ID, names)
	if err != nil || len(videos) == 0 {
		return
	}
	for i, m := range found {
		videos[i].Code, videos[i].Note = m.Code, m.Note
	}
	d.Files, d.Match = videos, true
}

// seriesEpisodes : tous les épisodes connus de la série, dans l'ordre.
func (s *Server) seriesEpisodes(media, score int, better func(qualityID, total int) bool) (out []stuckEpisode) {
	var mediaID int64
	var dir string
	_ = s.Store.DB.QueryRow(`SELECT id, path FROM media WHERE kind='series' AND src_id=?`, media).Scan(&mediaID, &dir)
	bonus := observe.FileBonuses(s.Store.DB, mediaID)
	rows, err := s.Store.DB.Query(`SELECT e.season, e.number, COALESCE(f.id,0), COALESCE(f.quality,''), COALESCE(f.custom_format_score,0),
		COALESCE(json_extract(f.raw,'$.quality.quality.id'),0), COALESCE(f.relative_path,'') FROM episode e JOIN media m ON m.id=e.media_id
		LEFT JOIN media_file f ON f.media_id=e.media_id AND f.src_id=e.file_src_id
		WHERE m.kind='series' AND m.src_id=? ORDER BY e.season=0, e.season, e.number`, media)
	if err != nil {
		return nil
	}
	type row struct {
		se, n, points, qid int
		fid                int64
		quality, rel       string
	}
	var all []row
	for rows.Next() {
		var x row
		if rows.Scan(&x.se, &x.n, &x.fid, &x.quality, &x.points, &x.qid, &x.rel) == nil {
			all = append(all, x)
		}
	}
	rows.Close() // avant de comparer : better relit parfois les règles, et la base n'a qu'une connexion
	for i, x := range all {
		c := Compare{Known: true, Better: true, New: score, Text: "Épisode sans fichier : il sera ajouté"}
		if x.fid != 0 && !grab.Gone(dir, x.rel) {
			c.Exists, c.Old = true, x.points+bonus[x.fid]
			c.Better = better(x.qid, c.Old)
			c.Text = fmt.Sprintf("Fichier en place : %s, score %d", x.quality, c.Old)
		}
		var group string
		if i == 0 || x.se != all[i-1].se {
			group = fmt.Sprintf("Saison %d", x.se)
		}
		out = append(out, stuckEpisode{Code: fmt.Sprintf("S%02dE%02d", x.se, x.n), Season: group, Compare: c})
	}
	return out
}

// downloadFiles : les fichiers que qBittorrent a reçus pour ce torrent (rien s'il ne répond pas).
func (s *Server) downloadFiles(ctx context.Context, hash string) (files []stuckFile, more int) {
	if s.Auto == nil || s.Auto() == nil || s.Auto().Q == nil {
		return nil, 0
	}
	cctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	t, ok := s.torrents(cctx, s.Auto().Live)[strings.ToLower(hash)]
	if !ok || t.ContentPath == "" {
		return nil, 0
	}
	_ = filepath.WalkDir(t.ContentPath, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if len(files) >= 1500 {
			more++
			return nil
		}
		var size int64
		if i, err := d.Info(); err == nil {
			size = i.Size()
		}
		files = append(files, stuckFile{Name: filepath.Base(p), Size: humanSize(size)})
		return nil
	})
	return files, more
}

// compareFiles reporte sur chaque fichier ce que l'on sait de son épisode, et coche les fichiers recommandés.
func compareFiles(files []stuckFile, episodes []stuckEpisode) {
	by := make(map[[2]int]stuckEpisode, len(episodes))
	for _, e := range episodes {
		by[grab.ParseCode(e.Code)[0]] = e
	}
	taken := map[string]bool{} // deux fichiers cochés pour un même épisode feraient refuser l'envoi
	for i := range files {
		f := &files[i]
		eps := grab.ParseCode(f.Code)
		all := Compare{Known: len(eps) > 0, Better: len(eps) > 0}
		for _, k := range eps { // plusieurs épisodes : le mieux noté compte, et aucun ne doit y perdre
			e := by[k]
			all.Known, all.Better = all.Known && e.Known, all.Better && e.Better
			if all.Text == "" || e.Exists && (!all.Exists || e.Old > all.Old) {
				all.Exists, all.Old, all.New, all.Text = e.Exists, e.Old, e.New, e.Text
			}
		}
		f.Compare = all
		if all.Known {
			f.Note = all.Text
		}
		f.Import = all.Better && !taken[f.Code]
		taken[f.Code] = taken[f.Code] || f.Import
	}
}

func (s *Server) resolvePage(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	id, _ := strconv.Atoi(r.URL.Query().Get("id"))
	x, ok := s.stuckDownload(id)
	if !ok {
		backToQueue(w, r, "Ce téléchargement n'attend plus de décision")
		return
	}
	d := stuckData{ID: x.id, Release: x.title, Reason: x.detail, State: x.state, CanSkip: x.state == "quarantine" && x.kind == "series" && skippable(x.detail)}
	_ = s.Store.DB.QueryRow(`SELECT title FROM media WHERE kind=? AND src_id=?`, x.kind, x.media).Scan(&d.Target)
	d.Files, d.More = s.downloadFiles(r.Context(), x.hash)
	d.Partial = x.partial
	if x.partial && len(d.Files) == 0 {
		backToQueue(w, r, "Le torrent n'est plus dans qBittorrent : relance une recherche pour ces épisodes")
		return
	}
	if (x.state == "quarantine" || x.partial) && x.kind == "series" {
		s.matchFiles(&d)
		if d.Match {
			score, better, ok := s.Auto().Judge(x.id)
			if !ok {
				better = func(int, int) bool { return false }
			}
			d.Episodes = s.seriesEpisodes(x.media, score, better)
			compareFiles(d.Files, d.Episodes)
			d.Depart = depart(d.Episodes, d.Files)
		}
	}
	if x.state == "quarantine" && x.kind == "movie" {
		var videos []stuckFile
		for _, f := range d.Files {
			if isVideo(f.Name) {
				videos = append(videos, f)
			}
		}
		if len(videos) > 0 {
			d.Files, d.Pick = videos, true
		}
	}
	s.render(w, "resoudre", http.StatusOK, view{Title: "Résoudre", User: sess.UserName, CSRF: sess.CSRF, Data: d, Fragment: r.URL.Query().Get("fragment") == "1"})
}

func (s *Server) resolveRun(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	id, _ := strconv.Atoi(r.PostFormValue("id"))
	x, ok := s.stuckDownload(id)
	if !ok {
		backToQueue(w, r, "Ce téléchargement n'attend plus de décision")
		return
	}
	action := r.PostFormValue("action")
	switch {
	case action == "choisir" && x.state == "quarantine" && x.kind == "movie":
		name := r.PostFormValue("video")
		if name == "" || s.Auto == nil || s.Auto() == nil || s.Auto().SetManual(x.id, map[string]string{name: "film"}) != nil {
			backToQueue(w, r, "Aucun fichier choisi")
			return
		}
		_, _ = s.Store.DB.Exec(`UPDATE download SET state='completed', detail='' WHERE id=?`, x.id)
		backToQueue(w, r, "Import lancé avec ce fichier, il se fait dans la minute")
	case action == "associer" && (x.state == "quarantine" || x.partial) && x.kind == "series":
		codes := map[string]string{}
		for i, name := range r.PostForm["fichier"] {
			if r.PostFormValue("importer_"+strconv.Itoa(i)) == "" {
				continue
			}
			code := r.PostFormValue("code_" + strconv.Itoa(i))
			if grab.ParseCode(code) == nil {
				backToQueue(w, r, "Numéro d'épisode illisible pour "+name+" (forme attendue : S01E02)")
				return
			}
			for other, c := range codes {
				if strings.EqualFold(c, code) {
					backToQueue(w, r, "Deux fichiers cochés pour "+code+" : "+other+" et "+name)
					return
				}
			}
			codes[name] = code
		}
		if len(codes) == 0 {
			backToQueue(w, r, "Aucun fichier coché : rien à importer")
			return
		}
		if s.Auto == nil || s.Auto() == nil || s.Auto().SetManual(x.id, codes) != nil {
			backToQueue(w, r, "Correspondances non enregistrées")
			return
		}
		_, _ = s.Store.DB.Exec(`UPDATE download SET state='completed', detail='' WHERE id=?`, x.id)
		backToQueue(w, r, "Import lancé avec vos choix, il se fait dans la minute")
	case x.partial:
		backToQueue(w, r, "Coche les fichiers à importer")
	case action == "importer" && x.state == "quarantine":
		_ = s.Store.SetSetting("skip-unknown:"+strconv.Itoa(x.id), "1")
		fallthrough
	case action == "reessayer" && x.state == "quarantine":
		// « terminé » : le suivi de qBittorrent refait l'import à son prochain passage
		_, _ = s.Store.DB.Exec(`UPDATE download SET state='completed', detail='' WHERE id=?`, x.id)
		backToQueue(w, r, "Import relancé, il se fait dans la minute")
	case action == "reessayer":
		s.retryDownloads([]int{x.id})
		backToQueue(w, r, "Relancé : nouvelle recherche en cours")
	case action == "autre":
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		s.dropTorrent(ctx, x.hash)
		now := time.Now().UTC().Format(time.RFC3339)
		var n int
		_ = s.Store.DB.QueryRow(`SELECT COUNT(*) FROM blocklist WHERE title=? AND kind=? AND media_src_id=?`, x.title, x.kind, x.media).Scan(&n)
		if n == 0 {
			_, _ = s.Store.DB.Exec(`INSERT INTO blocklist(kind,media_src_id,indexer,title,info_hash,reason,created_at) VALUES(?,?,?,?,?,?,?)`,
				x.kind, x.media, x.indexer, x.title, x.hash, x.detail, now)
		}
		_, _ = s.Store.DB.Exec(`UPDATE download SET state='removed', removed_at=?, detail='remplacé par une autre version' WHERE id=?`, now, x.id)
		s.logHistory(x.kind, x.media, "blocklisted", x.title, x.detail)
		s.searchAgain(x.kind, x.media, x.season, x.episodes)
		backToQueue(w, r, "Release bloquée, recherche d'une autre version en cours")
	default:
		backToQueue(w, r, "Action inconnue")
	}
}

// searchAgain lance en arrière-plan la recherche automatique du contenu d'un téléchargement abandonné.
func (s *Server) searchAgain(kind string, media, season int, episodes string) {
	var mid int64
	if s.Search == nil || s.Store.DB.QueryRow(`SELECT id FROM media WHERE kind=? AND src_id=?`, kind, media).Scan(&mid) != nil {
		return
	}
	if t, ok := s.target(mid, season, parseInts(episodes)); ok {
		s.searchLater([]search.Target{t})
	}
}

// parseInts lit la liste d'épisodes d'un téléchargement (« [1,2] »).
func parseInts(s string) (out []int) {
	_ = json.Unmarshal([]byte(s), &out)
	return out
}

// depart : le plus petit épisode reconnu parmi les fichiers, sinon le premier de la série (hors spéciaux).
func depart(episodes []stuckEpisode, files []stuckFile) string {
	for _, e := range episodes {
		if slices.ContainsFunc(files, func(f stuckFile) bool { return f.Code == e.Code }) {
			return e.Code
		}
	}
	if len(episodes) > 0 {
		return episodes[0].Code // les spéciaux sont en fin de liste
	}
	return ""
}
