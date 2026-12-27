package web

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"mediahub/internal/addmedia"
	"mediahub/internal/importer"
	"mediahub/internal/rename"
	"mediahub/internal/store"
)

type fileEntry struct {
	Name, Folder        string // nom du fichier et son dossier (« Season 01 »)
	ID                  int64
	Path, Size, Quality string
	Present             bool
}
type filesData struct {
	MediaID   int64
	Kind      string
	Title     string
	Dir       string
	Files     []fileEntry
	Roots     []string
	Root      string
	Folder    string
	CanDelete bool
	Groups    []renameGroup // aperçu du renommage d'après le modèle de nommage
	Ready     int           // fichiers prêts à être renommés
}

// canDelete : la suppression de fichiers depuis l'interface n'est offerte qu'avec l'automatisation configurée.
func (s *Server) canDelete() bool { return s.Auto != nil && s.Auto() != nil }

func (s *Server) filesPage(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	d := filesData{MediaID: id}
	var root string
	if s.Store.DB.QueryRow(`SELECT kind, title, path, root_folder FROM media WHERE id=?`, id).Scan(&d.Kind, &d.Title, &d.Dir, &root) != nil {
		s.notFound(w, r, sess)
		return
	}
	d.Folder = filepath.Base(d.Dir)
	d.Root = filepath.Dir(d.Dir)
	d.Roots = addmedia.RootsFor(s.Store.DB, d.Kind)
	d.CanDelete = s.canDelete()
	rows, _ := s.Store.DB.Query(`SELECT id, relative_path, size, quality FROM media_file WHERE media_id=? ORDER BY relative_path`, id)
	for rows != nil && rows.Next() {
		var f fileEntry
		var sz int64
		if rows.Scan(&f.ID, &f.Path, &sz, &f.Quality) == nil {
			f.Size = humanSize(sz)
			_, err := os.Stat(filepath.Join(d.Dir, filepath.FromSlash(f.Path)))
			f.Present = err == nil
			f.Name = path.Base(f.Path)
			if dir := path.Dir(f.Path); dir != "." {
				f.Folder = dir
			}
			d.Files = append(d.Files, f)
		}
	}
	if rows != nil {
		rows.Close()
	}
	if moves, err := rename.Plan(s.Store.DB, id); err == nil {
		d.Groups = renameGroups(moves)
		for _, m := range moves {
			if m.Conflict == "" && m.New != "" {
				d.Ready++
			}
		}
	}
	s.render(w, "fichiers", http.StatusOK, view{Title: "Fichiers de " + d.Title, Fragment: frag(r), User: sess.UserName, CSRF: sess.CSRF, Crumbs: mediaCrumbs(d.MediaID, d.Title, "Fichiers"), Flash: r.URL.Query().Get("m"), Data: d})
}

// inside : le chemin joint reste sous base.
func inside(base, rel string) (string, bool) {
	p := filepath.Join(base, filepath.FromSlash(rel))
	return p, p != base && strings.HasPrefix(p, filepath.Clean(base)+string(filepath.Separator))
}

func (s *Server) fileDelete(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	back := fmt.Sprintf("/media/%d?ouvre=%s", id, url.QueryEscape(fmt.Sprintf("/media/%d/fichiers", id)))
	if !s.canDelete() {
		redirectMsg(w, r, back, "Suppression indisponible : automatisation non configurée.")
		return
	}
	var kind, title, dir string
	var msrc int
	if s.Store.DB.QueryRow(`SELECT kind, title, path, src_id FROM media WHERE id=?`, id).Scan(&kind, &title, &dir, &msrc) != nil {
		s.notFound(w, r, sess)
		return
	}
	var rel string
	var fsrc int64
	fid, _ := strconv.ParseInt(r.PostFormValue("fichier"), 10, 64)
	if s.Store.DB.QueryRow(`SELECT relative_path, src_id FROM media_file WHERE id=? AND media_id=?`, fid, id).Scan(&rel, &fsrc) != nil {
		redirectMsg(w, r, back, "Fichier inconnu.")
		return
	}
	abs, ok := inside(dir, rel)
	if !ok {
		redirectMsg(w, r, back, "Chemin refusé.")
		return
	}
	if _, err := os.Stat(abs); err == nil {
		if err := os.Remove(abs); err != nil {
			redirectMsg(w, r, back, "Suppression impossible : "+err.Error())
			return
		}
		// les sous-titres voisins suivent
		stem := strings.TrimSuffix(abs, filepath.Ext(abs))
		_ = os.Remove(stem + ".srt")
		if subs, _ := filepath.Glob(strings.NewReplacer("[", `\[`, "]", `\]`, "*", `\*`, "?", `\?`).Replace(stem) + ".*.srt"); len(subs) > 0 {
			for _, sub := range subs {
				_ = os.Remove(sub)
			}
		}
	}
	s.dropFileRows(kind, id, fsrc, rel)
	if kind == "series" {
		importer.PruneEmpty(dir)
	}
	s.logHistory(kind, msrc, "file_deleted", title, rel)
	redirectMsg(w, r, back, "Fichier supprimé définitivement.")
}

func (s *Server) dropFileRows(kind string, mediaID, fileSrc int64, rel string) {
	db := s.Store.DB
	_, _ = db.Exec(`DELETE FROM media_file WHERE media_id=? AND src_id=?`, mediaID, fileSrc)
	if kind == "series" {
		_, _ = db.Exec(`UPDATE episode SET file_src_id=0 WHERE media_id=? AND file_src_id=?`, mediaID, fileSrc)
	}
	_, _ = db.Exec(`UPDATE media SET size_on_disk=COALESCE((SELECT SUM(size) FROM media_file WHERE media_id=?),0) WHERE id=?`, mediaID, mediaID)
}

// mediaMove change le dossier d'un média : déplacement si l'ancien dossier est joignable, copie si autre disque ou lecture
// seule, rien du tout s'il est injoignable (les prochains téléchargements iront dans le nouveau).
func (s *Server) mediaMove(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	back := fmt.Sprintf("/media/%d?ouvre=%s", id, url.QueryEscape(fmt.Sprintf("/media/%d/fichiers", id)))
	var kind, title, dir string
	var msrc int
	if s.Store.DB.QueryRow(`SELECT kind, title, path, src_id FROM media WHERE id=?`, id).Scan(&kind, &title, &dir, &msrc) != nil {
		s.notFound(w, r, sess)
		return
	}
	root := filepath.Clean(r.PostFormValue("racine"))
	folder := strings.TrimSpace(r.PostFormValue("dossier"))
	okRoot := false
	for _, p := range addmedia.Roots(s.Store.DB) {
		if filepath.Clean(p) == root {
			okRoot = true
		}
	}
	if !okRoot || folder == "" || strings.ContainsAny(folder, `/\`) || folder == "." || folder == ".." {
		redirectMsg(w, r, back, "Dossier de destination refusé.")
		return
	}
	dest := filepath.Join(root, folder)
	if dest == dir {
		redirectMsg(w, r, back, "Rien à changer.")
		return
	}
	var active int
	_ = s.Store.DB.QueryRow(`SELECT COUNT(*) FROM download WHERE kind=? AND media_src_id=? AND state IN ('grabbed','downloading','completed','quarantine')`, kind, msrc).Scan(&active)
	if active > 0 {
		redirectMsg(w, r, back, "Un téléchargement est en cours pour ce média : attends sa fin.")
		return
	}
	if _, err := os.Lstat(dest); err == nil {
		redirectMsg(w, r, back, "La destination existe déjà : rien n'a été déplacé.")
		return
	}
	if _, busy := moving.Load(id); busy {
		redirectMsg(w, r, back, "Une copie est déjà en cours pour ce média.")
		return
	}
	if _, err := os.Stat(dir); err != nil { // ancien dossier injoignable : rien à déplacer, les prochains fichiers iront dans le nouveau
		if err := s.setPath(id, root, dest); err != nil {
			redirectMsg(w, r, back, "Base non mise à jour : "+err.Error())
			return
		}
		s.logHistory(kind, msrc, "media_moved", title, dir+" → "+dest+" (ancien dossier injoignable, aucun fichier déplacé)")
		toolBack(w, r, id, "", "Ancien dossier injoignable : aucun fichier déplacé. Les prochains téléchargements iront dans "+dest+".")
		return
	}
	if err := os.MkdirAll(root, 0o775); err != nil {
		redirectMsg(w, r, back, "Dossier racine inaccessible : "+err.Error())
		return
	}
	if err := renameFn(dir, dest); err == nil { // même disque, ancien dossier modifiable : déplacement instantané
		if err := s.setPath(id, root, dest); err != nil {
			_ = os.Rename(dest, dir) // retour arrière
			redirectMsg(w, r, back, "Base non mise à jour, déplacement annulé : "+err.Error())
			return
		}
		s.logHistory(kind, msrc, "media_moved", title, dir+" → "+dest)
		toolBack(w, r, id, "", "Déplacé vers "+dest+".")
		return
	}
	// autre disque ou ancien dossier en lecture seule : copie en arrière-plan (peut durer longtemps)
	moving.Store(id, struct{}{})
	go s.copyMedia(id, kind, title, msrc, dir, root, dest)
	toolBack(w, r, id, "", "Copie vers "+dest+" lancée : elle peut durer longtemps, le résultat apparaît dans l'historique du média. Le dossier ne change qu'à la fin.")
}

// copyMedia copie le dossier d'un média sur un autre disque, bascule le média, puis supprime l'original si son disque
// le permet ; en lecture seule, l'original est conservé (copie seule).
func (s *Server) copyMedia(id int64, kind, title string, msrc int, dir, root, dest string) {
	defer moving.Delete(id)
	fail := func(msg string) {
		s.Log.Error("copie du dossier d'un média", "media", id, "de", dir, "vers", dest, "err", msg)
		s.logHistory(kind, msrc, "media_move_failed", title, dir+" → "+dest+" : "+msg)
	}
	n, err := copyThenSwitch(dir, dest)
	if err != nil {
		fail(err.Error())
		return
	}
	if err := s.setPath(id, root, dest); err != nil {
		_ = os.RemoveAll(dest)
		fail("base non mise à jour, copie annulée : " + err.Error())
		return
	}
	switch {
	case refusEcriture(filepath.Dir(dir)) != refusAucun:
		s.logHistory(kind, msrc, "media_moved", title, fmt.Sprintf("%s → %s : %d fichier(s) copiés, original conservé (ancien disque en lecture seule)", dir, dest, n))
	case os.RemoveAll(dir) != nil:
		s.logHistory(kind, msrc, "media_moved", title, fmt.Sprintf("%s → %s : %d fichier(s) copiés, mais l'original n'a pas pu être supprimé en entier", dir, dest, n))
	default:
		s.logHistory(kind, msrc, "media_moved", title, fmt.Sprintf("%s → %s : %d fichier(s) copiés sur le nouveau disque, original supprimé", dir, dest, n))
	}
}

func (s *Server) setPath(id int64, root, dest string) error {
	_, err := s.Store.DB.Exec(`UPDATE media SET path=?, root_folder=?, raw=json_set(CASE WHEN json_valid(raw) THEN raw ELSE '{}' END,'$.path',?,'$.rootFolderPath',?) WHERE id=?`, dest, root, dest, root, id)
	return err
}
