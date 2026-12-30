package web

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"mediahub/internal/addmedia"
	"mediahub/internal/importer"
	"mediahub/internal/observe"
	"mediahub/internal/rename"
	"mediahub/internal/store"
)

type fileEntry struct {
	Name, Folder        string // nom du fichier et son dossier (« Season 01 »)
	ID                  int64
	Path, Size, Quality string
	Score               int
	Present             bool
}
type filesData struct {
	MediaID   int64
	Kind      string
	Title     string
	Dir       string
	Files     []fileEntry
	CanDelete bool
	Groups    []renameGroup // aperçu du renommage d'après le modèle de nommage
	Ready     int           // fichiers prêts à être renommés
}

// canDelete : la suppression de fichiers depuis l'interface n'est offerte qu'avec l'automatisation configurée.
func (s *Server) canDelete() bool { return s.Auto != nil && s.Auto() != nil }

func (s *Server) filesPage(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	d := filesData{MediaID: id}
	if s.Store.DB.QueryRow(`SELECT kind, title, path FROM media WHERE id=?`, id).Scan(&d.Kind, &d.Title, &d.Dir) != nil {
		s.notFound(w, r, sess)
		return
	}
	d.CanDelete = s.canDelete()
	bonus := observe.FileBonuses(s.Store.DB, id)
	rows, _ := s.Store.DB.Query(`SELECT id, relative_path, size, quality, custom_format_score FROM media_file WHERE media_id=? ORDER BY relative_path`, id)
	for rows != nil && rows.Next() {
		var f fileEntry
		var sz int64
		if rows.Scan(&f.ID, &f.Path, &sz, &f.Quality, &f.Score) == nil {
			f.Size = humanSize(sz)
			f.Score += bonus[int64(f.ID)]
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
	redirectMsg(w, r, back, "")
}

func (s *Server) dropFileRows(kind string, mediaID, fileSrc int64, rel string) {
	db := s.Store.DB
	_, _ = db.Exec(`DELETE FROM media_file WHERE media_id=? AND src_id=?`, mediaID, fileSrc)
	if kind == "series" {
		_, _ = db.Exec(`UPDATE episode SET file_src_id=0 WHERE media_id=? AND file_src_id=?`, mediaID, fileSrc)
	}
	_, _ = db.Exec(`UPDATE media SET size_on_disk=COALESCE((SELECT SUM(size) FROM media_file WHERE media_id=?),0) WHERE id=?`, mediaID, mediaID)
}

// moveMedia change le dossier racine d'un média et dit ce qui s'est passé : déplacement si l'ancien dossier est joignable,
// copie si autre disque ou lecture seule, rien du tout s'il est injoignable (les prochains téléchargements iront dans le nouveau).
func (s *Server) moveMedia(id int64, root string) string {
	var kind, title, dir string
	var msrc int
	if s.Store.DB.QueryRow(`SELECT kind, title, path, src_id FROM media WHERE id=?`, id).Scan(&kind, &title, &dir, &msrc) != nil {
		return "Média introuvable."
	}
	folder := filepath.Base(filepath.Clean(dir))
	if !slices.ContainsFunc(addmedia.Roots(s.Store.DB), func(p string) bool { return filepath.Clean(p) == root }) || strings.Trim(folder, `./\`) == "" {
		return "Dossier racine refusé."
	}
	dest := filepath.Join(root, folder)
	var active int
	_ = s.Store.DB.QueryRow(`SELECT COUNT(*) FROM download WHERE kind=? AND media_src_id=? AND state IN ('grabbed','downloading','completed','quarantine')`, kind, msrc).Scan(&active)
	if active > 0 {
		return "Dossier inchangé : un téléchargement est en cours pour ce média, attends sa fin."
	}
	if _, err := os.Lstat(dest); err == nil {
		return "Dossier inchangé : la destination existe déjà."
	}
	if _, busy := moving.Load(id); busy {
		return "Une copie est déjà en cours pour ce média."
	}
	if _, err := os.Stat(dir); err != nil { // ancien dossier injoignable : rien à déplacer, les prochains fichiers iront dans le nouveau
		if err := s.setPath(id, root, dest); err != nil {
			return "Dossier inchangé : " + err.Error()
		}
		s.logHistory(kind, msrc, "media_moved", title, dir+" → "+dest+" (ancien dossier injoignable, aucun fichier déplacé)")
		return "Ancien dossier injoignable : aucun fichier déplacé. Les prochains téléchargements iront dans " + dest + "."
	}
	if err := os.MkdirAll(root, 0o775); err != nil {
		return "Dossier racine inaccessible : " + err.Error()
	}
	if err := renameFn(dir, dest); err == nil { // même disque, ancien dossier modifiable : déplacement instantané
		if err := s.setPath(id, root, dest); err != nil {
			_ = os.Rename(dest, dir) // retour arrière
			return "Déplacement annulé : " + err.Error()
		}
		s.logHistory(kind, msrc, "media_moved", title, dir+" → "+dest)
		return "Déplacé vers " + dest + "."
	}
	// autre disque ou ancien dossier en lecture seule : copie en arrière-plan (peut durer longtemps)
	moving.Store(id, struct{}{})
	go s.copyMedia(id, kind, title, msrc, dir, root, dest)
	return "Copie vers " + dest + " lancée : elle peut durer longtemps, le résultat apparaît dans l'historique d'Activité."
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
