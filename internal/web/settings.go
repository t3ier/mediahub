package web

import (
	"context"
	"encoding/json"
	"fmt"
	"mediahub/internal/feed"
	"mediahub/internal/observe"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"mediahub/internal/backup"
	"mediahub/internal/cfgedit"
	"mediahub/internal/importer"
	"mediahub/internal/jobs"
	"mediahub/internal/rename"
	"mediahub/internal/store"
)

var appNames = map[string]string{"sonarr": "Séries", "radarr": "Films"}

func validApp(a string) bool { return a == "sonarr" || a == "radarr" }

// mutate : sauvegarde de la base avant toute modification de configuration, puis journal.
func (s *Server) mutate(what string, fn func() error) error {
	if _, err := backup.Run(s.Store.DB, s.Cfg.Backup.Dir, s.Cfg.Backup.Keep, time.Now()); err != nil {
		return fmt.Errorf("sauvegarde préalable impossible, rien n'a été modifié : %w", err)
	}
	if err := fn(); err != nil {
		return err
	}
	s.logHistory("config", 0, "config_edit", "", what)
	_ = s.Store.SetSetting("config.edited", time.Now().UTC().Format(time.RFC3339))
	return nil
}

// rescore : les scores des fichiers suivent les réglages ; en arrière-plan, le contrôle audio peut lire des fichiers.
func (s *Server) rescore() {
	if s.Auto == nil || s.Auto() == nil {
		return
	}
	a := s.Auto()
	go func() {
		if n, err := a.Rescore(); err != nil {
			s.Log.Warn("recalcul des scores", "err", err)
		} else {
			s.Log.Info("scores recalculés", "fichiers", n)
		}
	}()
}

// revalue : après un changement de points, les étiquettes restent, les scores suivent.
func (s *Server) revalue() {
	if s.Auto == nil || s.Auto() == nil {
		return
	}
	if _, err := s.Auto().Revalue(); err != nil {
		s.Log.Warn("mise à jour des scores", "err", err)
	}
}

func (s *Server) settingsIndex(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	s.render(w, "reglages", http.StatusOK, view{Title: "Réglages", User: sess.UserName, CSRF: sess.CSRF, Flash: r.URL.Query().Get("m"),
		Data: map[string]any{"Auto": jobs.AutoSearchOn(s.Store), "Maj": s.majState(),
			"Reserve": jobs.DiskReservePct(s.Store), "ReserveGo": s.reserveGo()}})
}

// reserveGo : la réserve traduite en Go, "" si le disque ne se mesure pas.
func (s *Server) reserveGo() string {
	_, total, ok := importer.Space(s.Cfg.Automation.LibraryRoot)
	if !ok {
		return ""
	}
	return fmt.Sprintf("%.0f Go", float64(total)*jobs.DiskReservePct(s.Store)/100/1e9)
}

// diskReserveSave enregistre la part du disque à garder libre.
func (s *Server) diskReserveSave(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	p, err := strconv.ParseFloat(strings.Replace(strings.TrimSpace(r.PostFormValue("pct")), ",", ".", 1), 64)
	if err != nil || p < 0 || p > 90 {
		redirectMsg(w, r, "/reglages", "Non enregistré : indiquez un pourcentage entre 0 et 90.")
		return
	}
	if err := s.Store.SetSetting(jobs.DiskReserveKey, strconv.FormatFloat(p, 'f', -1, 64)); err != nil {
		redirectMsg(w, r, "/reglages", "Non enregistré : "+err.Error())
		return
	}
	s.logHistory("system", 0, "config_edit", "", fmt.Sprintf("espace disque à garder libre : %g %%", p))
	redirectMsg(w, r, "/reglages", "Enregistré.")
}

// autoSearchSave enregistre la case « Rechercher automatiquement les éléments suivis de la bibliothèque ».
func (s *Server) autoSearchSave(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	v, msg := "0", "Recherche automatique désactivée : mediahub ne télécharge plus rien de lui-même."
	if r.PostFormValue("active") == "1" {
		v, msg = "1", "Recherche automatique activée : les éléments manquants vont être cherchés."
		if pb := jobs.LibraryProblem(s.Cfg); pb != "" {
			msg = "Recherche automatique activée. Elle démarrera quand le disque sera là : " + pb + "."
		}
	}
	if err := s.Store.SetSetting(jobs.AutoSearchKey, v); err != nil {
		redirectMsg(w, r, "/reglages", "Non enregistré : "+err.Error())
		return
	}
	_ = s.Store.SetSetting("missing.last_run", "") // cochée : premier passage à la minute suivante
	s.logHistory("system", 0, "config_edit", "", "recherche automatique : "+map[string]string{"0": "désactivée", "1": "activée"}[v])
	redirectMsg(w, r, "/reglages", msg)
}

// ---------- profils ----------

type profRow struct {
	App      string // application dont la copie est ouverte
	ID, Used int
	Name     string
}

// profilesList : une seule liste, les profils servent aux films et aux séries (cfgedit.MergeProfiles les aligne au démarrage).
// La copie des films, qui connaît toutes les qualités, est celle qu'on modifie.
func (s *Server) profilesList(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	var out []profRow
	for _, app := range []string{"radarr", "sonarr"} {
		for _, p := range cfgedit.SortedProfiles(s.Store.DB, app) {
			id := p[0].(int)
			if app == "sonarr" && cfgedit.ProfileTwin(s.Store.DB, app, id) != 0 {
				continue // déjà dans la liste
			}
			out = append(out, profRow{app, id, cfgedit.ProfileUsers(s.Store.DB, app, id), p[1].(string)})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	s.render(w, "profils", http.StatusOK, view{Title: "Profils de qualité", User: sess.UserName, CSRF: sess.CSRF, Flash: r.URL.Query().Get("m"), Data: out})
}

type profItem struct {
	ID      int
	Name    string
	Allowed bool
}
type profGroupe struct {
	Titre string
	Items []profItem
}

// parDefinition range les qualités de la 4K à la SD, sans changer leur ordre de préférence à l'intérieur d'un groupe.
func parDefinition(items []profItem) []profGroupe {
	groupes := []profGroupe{{Titre: "4K (2160p)"}, {Titre: "1080p"}, {Titre: "720p"}, {Titre: "SD (480p et moins)"}, {Titre: "Autres"}}
	for _, it := range items {
		i := 4
		switch n := it.Name; {
		case strings.Contains(n, "2160"):
			i = 0
		case strings.Contains(n, "1080"):
			i = 1
		case strings.Contains(n, "720"):
			i = 2
		case strings.Contains(n, "480"), strings.Contains(n, "576"), n == "SDTV", n == "DVD", n == "DVD-R":
			i = 3
		}
		groupes[i].Items = append(groupes[i].Items, it)
	}
	return slices.DeleteFunc(groupes, func(g profGroupe) bool { return len(g.Items) == 0 })
}

type profScore struct {
	ID    int
	Name  string
	Score int
}
type profEdit struct {
	DownGap, UpGap, Floor, PackShare  int
	App                               string
	ID                                int
	Name                              string
	UpgradeAllowed                    bool
	Cutoff                            int
	CutoffScore, MinScore, MinUpgrade int
	Items                             []profItem
	Groupes                           []profGroupe // les mêmes qualités, rangées par définition
	Scores                            []profScore
}

func (s *Server) profileForm(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	app := r.PathValue("app")
	id, _ := strconv.Atoi(r.PathValue("id"))
	var raw string
	if !validApp(app) || s.Store.DB.QueryRow(`SELECT raw FROM quality_profile WHERE app=? AND src_id=?`, app, id).Scan(&raw) != nil {
		s.notFound(w, r, sess)
		return
	}
	var o map[string]any
	_ = json.Unmarshal([]byte(raw), &o)
	n := func(k string) int { f, _ := o[k].(float64); return int(f) }
	d := profEdit{App: app, ID: id, Name: fmt.Sprint(o["name"]), Cutoff: n("cutoff"), CutoffScore: n("cutoffFormatScore"), MinScore: n("minFormatScore"), MinUpgrade: n("minUpgradeFormatScore")}
	d.UpgradeAllowed, _ = o["upgradeAllowed"].(bool)
	d.DownGap, d.UpGap, d.Floor, d.PackShare = n("mhDownGap"), n("mhUpGap"), n("mhFloor"), n("mhPackShare")
	if d.PackShare == 0 {
		d.PackShare = 50
	}
	cfgedit.Ungroup(o)
	d.Cutoff = n("cutoff")
	items, _ := o["items"].([]any)
	for i := len(items) - 1; i >= 0; i-- { // du meilleur au moins bon
		it, _ := items[i].(map[string]any)
		pi := profItem{ID: cfgedit.ItemID(it)}
		pi.Allowed, _ = it["allowed"].(bool)
		if q, ok := it["quality"].(map[string]any); ok {
			pi.Name = fmt.Sprint(q["name"])
		}
		d.Items = append(d.Items, pi)
	}
	d.Groupes = parDefinition(d.Items)
	fi, _ := o["formatItems"].([]any)
	for _, x := range fi {
		m, _ := x.(map[string]any)
		f, _ := m["format"].(float64)
		sc, _ := m["score"].(float64)
		d.Scores = append(d.Scores, profScore{int(f), fmt.Sprint(m["name"]), int(sc)})
	}
	sort.SliceStable(d.Scores, func(i, j int) bool { return d.Scores[i].Score > d.Scores[j].Score })
	s.render(w, "profil", http.StatusOK, view{Title: "Profil " + d.Name, Fragment: frag(r), User: sess.UserName, CSRF: sess.CSRF, Flash: r.URL.Query().Get("m"), Data: d})
}

func atoi(s string) int { n, _ := strconv.Atoi(strings.TrimSpace(s)); return n }

func (s *Server) profileSave(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	app := r.PathValue("app")
	id, _ := strconv.Atoi(r.PathValue("id"))
	back := fmt.Sprintf("/reglages/profils/%s/%d", app, id)
	if !validApp(app) {
		s.notFound(w, r, sess)
		return
	}
	_ = r.ParseForm()
	u := cfgedit.ProfileUpdate{Name: r.PostFormValue("nom"), UpgradeAllowed: r.PostFormValue("upgrade") == "1", DownGap: atoi(r.PostFormValue("ecart_descente")), UpGap: atoi(r.PostFormValue("ecart_montee")), Floor: atoi(r.PostFormValue("plancher")), PackShare: atoi(r.PostFormValue("part_pack")), Cutoff: atoi(r.PostFormValue("seuil")),
		CutoffScore: atoi(r.PostFormValue("score_seuil")), MinScore: atoi(r.PostFormValue("score_min")), MinUpgrade: atoi(r.PostFormValue("score_diff")),
		Allowed: map[int]bool{}, Scores: map[int]int{}}
	for k, v := range r.PostForm {
		switch {
		case strings.HasPrefix(k, "q_"):
			u.Allowed[atoi(k[2:])] = len(v) > 0 && v[0] == "1"
		case strings.HasPrefix(k, "f_"):
			u.Scores[atoi(k[2:])] = atoi(v[0])
		}
	}
	// une case décochée n'est pas envoyée : on la déclare absente via la liste présente dans le formulaire
	for _, k := range r.PostForm["tous_q"] {
		if _, ok := u.Allowed[atoi(k)]; !ok {
			u.Allowed[atoi(k)] = false
		}
	}
	err := s.mutate("profil "+app+" "+strconv.Itoa(id)+" modifié", func() error { return cfgedit.SaveProfile(s.Store.DB, app, id, u) })
	if err != nil {
		redirectMsg(w, r, back, "Non enregistré : "+err.Error())
		return
	}
	s.revalue()
	redirectMsg(w, r, "/reglages/profils", "Profil enregistré. Une sauvegarde de la base a été faite juste avant.")
}

func (s *Server) profileClone(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	app := r.PathValue("app")
	id, _ := strconv.Atoi(r.PathValue("id"))
	if !validApp(app) {
		s.notFound(w, r, sess)
		return
	}
	var nid int
	err := s.mutate("profil "+app+" "+strconv.Itoa(id)+" dupliqué", func() (e error) {
		nid, e = cfgedit.CloneProfile(s.Store.DB, app, id, r.PostFormValue("nom"))
		return
	})
	if err != nil {
		redirectMsg(w, r, "/reglages/profils", "Non dupliqué : "+err.Error())
		return
	}
	redirectMsg(w, r, fmt.Sprintf("/reglages/profils/%s/%d", app, nid), "Profil dupliqué : adapte la copie.")
}

func (s *Server) profileDelete(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	app := r.PathValue("app")
	id, _ := strconv.Atoi(r.PathValue("id"))
	if !validApp(app) {
		s.notFound(w, r, sess)
		return
	}
	err := s.mutate("profil "+app+" "+strconv.Itoa(id)+" supprimé", func() error { return cfgedit.DeleteProfile(s.Store.DB, app, id) })
	if err != nil {
		redirectMsg(w, r, "/reglages/profils", "Non supprimé : "+err.Error())
		return
	}
	redirectMsg(w, r, "/reglages/profils", "Profil supprimé.")
}

// ---------- formats personnalisés ----------

type specRow struct {
	Index            int
	Kind, Name, Only string // Only : « films » ou « séries » quand la condition ne vaut que pour ce type
	Editable         bool
	Value            string
	Negate, Required bool
}
type fmtEdit struct {
	App, Label    string
	ID            int
	Name          string
	IncludeRename bool
	Specs         []specRow
}
type fmtRow struct {
	ID   int
	Name string
	Used int // profils (séries et films) qui lui donnent des points
}
type fmtList struct {
	App, Label string
	Rows       []fmtRow
}

// formatsList : une seule liste. Les formats sont communs aux séries et aux films (cfgedit.MergeFormats les aligne au
// démarrage) ; la liste se lit côté séries, et chaque modification est reportée côté films par cfgedit.
func (s *Server) formatsList(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	l := fmtList{App: "sonarr", Label: "Formats personnalisés"}
	rows, _ := s.Store.DB.Query(`SELECT f.src_id, f.name,
		(SELECT COUNT(*) FROM quality_profile p, json_each(p.raw,'$.formatItems') j WHERE json_extract(j.value,'$.score')<>0
			AND ((p.app=f.app AND json_extract(j.value,'$.format')=f.src_id) OR (p.app<>f.app AND json_extract(j.value,'$.name')=f.name)))
		FROM custom_format f WHERE f.app='sonarr' ORDER BY f.name COLLATE NOCASE`)
	for rows != nil && rows.Next() {
		var f fmtRow
		if rows.Scan(&f.ID, &f.Name, &f.Used) == nil {
			l.Rows = append(l.Rows, f)
		}
	}
	if rows != nil {
		rows.Close()
	}
	s.render(w, "formats", http.StatusOK, view{Title: "Formats personnalisés", User: sess.UserName, CSRF: sess.CSRF, Flash: r.URL.Query().Get("m"), Data: l})
}

func (s *Server) formatForm(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	app := r.PathValue("app")
	id, _ := strconv.Atoi(r.PathValue("id"))
	var raw string
	if !validApp(app) || s.Store.DB.QueryRow(`SELECT raw FROM custom_format WHERE app=? AND src_id=?`, app, id).Scan(&raw) != nil {
		s.notFound(w, r, sess)
		return
	}
	var o map[string]any
	_ = json.Unmarshal([]byte(raw), &o)
	d := fmtEdit{App: app, Label: "Commun aux séries et aux films", ID: id, Name: fmt.Sprint(o["name"])}
	d.IncludeRename, _ = o["includeCustomFormatWhenRenaming"].(bool)
	specs, _ := o["specifications"].([]any)
	for i, x := range specs {
		sp, _ := x.(map[string]any)
		row := specRow{Index: i, Name: fmt.Sprint(sp["name"])}
		row.Kind, row.Value, row.Only = cfgedit.SpecLabel(sp, app)
		row.Negate, _ = sp["negate"].(bool)
		row.Required, _ = sp["required"].(bool)
		if fields, _ := sp["fields"].([]any); len(fields) > 0 {
			f, _ := fields[0].(map[string]any)
			row.Editable = f["type"] == "textbox" || f["type"] == "number"
		}
		d.Specs = append(d.Specs, row)
	}
	s.render(w, "format", http.StatusOK, view{Title: "Format " + d.Name, Fragment: frag(r), User: sess.UserName, CSRF: sess.CSRF, Flash: r.URL.Query().Get("m"), Data: d})
}

func (s *Server) formatSave(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	app := r.PathValue("app")
	id, _ := strconv.Atoi(r.PathValue("id"))
	back := fmt.Sprintf("/reglages/formats/%s/%d", app, id)
	if !validApp(app) {
		s.notFound(w, r, sess)
		return
	}
	u := cfgedit.FormatUpdate{Name: r.PostFormValue("nom"), IncludeRename: r.PostFormValue("renommage") == "1", NewRegex: r.PostFormValue("nouvelle")}
	for i := 0; i < atoi(r.PostFormValue("nb")); i++ {
		k := strconv.Itoa(i)
		u.Specs = append(u.Specs, cfgedit.SpecUpdate{Value: r.PostFormValue("v_" + k), Negate: r.PostFormValue("n_"+k) == "1", Required: r.PostFormValue("r_"+k) == "1", Delete: r.PostFormValue("d_"+k) == "1"})
	}
	err := s.mutate("format "+app+" "+strconv.Itoa(id)+" modifié", func() error { return cfgedit.SaveFormat(s.Store.DB, app, id, u) })
	if err != nil {
		redirectMsg(w, r, back, "Non enregistré : "+err.Error())
		return
	}
	s.rescore()
	redirectMsg(w, r, "/reglages/formats", "Format enregistré. Une sauvegarde de la base a été faite juste avant.")
}

func (s *Server) formatClone(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	app := r.PathValue("app")
	id, _ := strconv.Atoi(r.PathValue("id"))
	if !validApp(app) {
		s.notFound(w, r, sess)
		return
	}
	var nid int
	err := s.mutate("format "+app+" "+strconv.Itoa(id)+" dupliqué", func() (e error) {
		nid, e = cfgedit.CloneFormat(s.Store.DB, app, id, r.PostFormValue("nom"))
		return
	})
	if err != nil {
		redirectMsg(w, r, "/reglages/formats", "Non dupliqué : "+err.Error())
		return
	}
	redirectMsg(w, r, fmt.Sprintf("/reglages/formats/%s/%d", app, nid), "Format dupliqué (score 0 dans tous les profils) : adapte la copie.")
}

func (s *Server) formatDelete(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	app := r.PathValue("app")
	id, _ := strconv.Atoi(r.PathValue("id"))
	if !validApp(app) {
		s.notFound(w, r, sess)
		return
	}
	err := s.mutate("format "+app+" "+strconv.Itoa(id)+" supprimé", func() error { return cfgedit.DeleteFormat(s.Store.DB, app, id) })
	if err != nil {
		redirectMsg(w, r, "/reglages/formats", "Non supprimé : "+err.Error())
		return
	}
	redirectMsg(w, r, "/reglages/formats", "Format supprimé (et retiré des profils).")
}

// ---------- tailles de qualité ----------

type sizeRow struct {
	ID                  int
	Name                string
	Min, Preferred, Max string // vide : sans limite (valeur absente dans Sonarr et Radarr)
}
type sizeData struct {
	App, Label string
	Rows       []sizeRow
}

func (s *Server) sizesForm(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	app := r.PathValue("app")
	var raw string
	if !validApp(app) || s.Store.DB.QueryRow(`SELECT json FROM arr_config WHERE app=? AND name='qualitydefinition'`, app).Scan(&raw) != nil {
		s.notFound(w, r, sess)
		return
	}
	var defs []map[string]any
	_ = json.Unmarshal([]byte(raw), &defs)
	d := sizeData{App: app, Label: appNames[app]}
	for _, x := range defs {
		q, _ := x["quality"].(map[string]any)
		id, _ := q["id"].(float64)
		val := func(k string) string {
			if v, ok := x[k].(float64); ok {
				return strconv.FormatFloat(v, 'f', -1, 64)
			}
			return ""
		}
		d.Rows = append(d.Rows, sizeRow{int(id), fmt.Sprint(x["title"]), val("minSize"), val("preferredSize"), val("maxSize")})
	}
	s.render(w, "tailles", http.StatusOK, view{Title: "Tailles de qualité", User: sess.UserName, CSRF: sess.CSRF, Flash: r.URL.Query().Get("m"), Data: d})
}

func (s *Server) sizesSave(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	app := r.PathValue("app")
	if !validApp(app) {
		s.notFound(w, r, sess)
		return
	}
	_ = r.ParseForm()
	upd := map[int]cfgedit.SizeUpdate{}
	f := func(k string) float64 {
		v, _ := strconv.ParseFloat(strings.ReplaceAll(strings.TrimSpace(k), ",", "."), 64)
		return v
	}
	for k, v := range r.PostForm {
		if strings.HasPrefix(k, "min_") {
			id := atoi(k[4:])
			upd[id] = cfgedit.SizeUpdate{Min: f(v[0]), Preferred: f(r.PostFormValue("pref_" + k[4:])), Max: f(r.PostFormValue("max_" + k[4:]))}
		}
	}
	back := "/reglages/tailles/" + app
	if err := s.mutate("tailles de qualité "+app+" modifiées", func() error { return cfgedit.SaveSizes(s.Store.DB, app, upd) }); err != nil {
		redirectMsg(w, r, back, "Non enregistré : "+err.Error())
		return
	}
	redirectMsg(w, r, back, "Tailles enregistrées.")
}

// ---------- nommage ----------

type namingField struct{ Key, Label, Value string }
type namingData struct {
	Rename  bool // séries : renommer les épisodes à l'import
	Fields  []namingField
	Preview string
	Err     string
	// films
	MovieRename  bool
	MovieFormat  string
	MoviePreview string
	MovieErr     string
}

var namingLabels = map[string]string{"standardEpisodeFormat": "Épisodes standard", "dailyEpisodeFormat": "Épisodes quotidiens", "animeEpisodeFormat": "Épisodes d'anime",
	"seriesFolderFormat": "Dossier de série", "seasonFolderFormat": "Dossier de saison", "specialsFolderFormat": "Dossier des spéciaux"}

func (s *Server) namingForm(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	var raw string
	d := namingData{Rename: true}
	if s.Store.DB.QueryRow(`SELECT json FROM arr_config WHERE app='sonarr' AND name='config_naming'`).Scan(&raw) == nil {
		var o map[string]any
		_ = json.Unmarshal([]byte(raw), &o)
		if v, ok := o["renameEpisodes"].(bool); ok {
			d.Rename = v
		}
		for _, k := range cfgedit.NamingFields {
			v, _ := o[k].(string) // une clé absente donne un champ vide
			d.Fields = append(d.Fields, namingField{k, namingLabels[k], v})
		}
		if p, err := cfgedit.Preview(raw); err != nil {
			d.Err = err.Error()
		} else {
			d.Preview = p
		}
	}
	var mraw string
	_ = s.Store.DB.QueryRow(`SELECT json FROM arr_config WHERE app='radarr' AND name='config_naming'`).Scan(&mraw)
	mc := rename.ParseMovieConfig(mraw)
	d.MovieRename, d.MovieFormat = mc.Rename, mc.Format
	if p, err := cfgedit.PreviewMovie(mraw); err != nil {
		d.MovieErr = err.Error()
	} else {
		d.MoviePreview = p
	}
	s.render(w, "nommage", http.StatusOK, view{Title: "Nommage", User: sess.UserName, CSRF: sess.CSRF, Flash: r.URL.Query().Get("m"), Data: d})
}

func (s *Server) namingSave(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	vals := map[string]string{}
	for _, k := range cfgedit.NamingFields {
		if v := r.PostFormValue(k); v != "" {
			vals[k] = v
		}
	}
	vals["renameEpisodes"] = "0"
	if r.PostFormValue("renommer") == "1" {
		vals["renameEpisodes"] = "1"
	}
	if err := s.mutate("formats de nommage modifiés", func() error { return cfgedit.SaveNaming(s.Store.DB, vals) }); err != nil {
		redirectMsg(w, r, "/reglages/nommage", "Non enregistré : "+err.Error())
		return
	}
	redirectMsg(w, r, "/reglages/nommage", "Formats enregistrés. Les fichiers existants ne sont pas renommés : utilise « Renommer » série par série.")
}

// movieNamingSave enregistre le nommage des films (renommer à l'import, format du nom de fichier).
func (s *Server) movieNamingSave(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	on, format := r.PostFormValue("renommer") == "1", r.PostFormValue("format")
	if err := s.mutate("nommage des films modifié", func() error { return cfgedit.SaveMovieNaming(s.Store.DB, on, format) }); err != nil {
		redirectMsg(w, r, "/reglages/nommage", "Non enregistré : "+err.Error())
		return
	}
	redirectMsg(w, r, "/reglages/nommage", "Nommage des films enregistré. Les fichiers existants ne sont pas renommés : utilise « Renommer » sur la fiche d'un film.")
}

// ---------- indexeurs ----------

type idxRow struct {
	Name, Impl, URL, APIPath, Cats, Slug string
	RSS, Auto                            bool
	MultiLangs                           []langChoice
	Priority, Seed, MinSeeders, Bonus    int
	Result                               string
	CatSource                            string      // indexeur, memoire ou standard
	CatList                              []catChoice // catégories à cocher (vide : Nyaa)
	HasKey                               bool        // une clé d'API propre à l'indexeur est enregistrée
	key                                  string      // jamais affichée
	NyaaCat, NyaaFilter                  string
	NyaaCats, NyaaFilters                []nyaaChoice
}

type langChoice struct {
	ID      int
	Label   string
	Flag    string // symbole de drapeaux.svg
	Checked bool
}

// multiChoices : les langues proposées pour les releases « MULTi ». Identifiants communs à Sonarr et Radarr.
var multiChoices = []langChoice{{ID: 4, Label: "Allemand", Flag: "de"}, {ID: 1, Label: "Anglais", Flag: "gb"}, {ID: 10, Label: "Chinois", Flag: "cn"},
	{ID: 21, Label: "Coréen", Flag: "kr"}, {ID: 3, Label: "Espagnol", Flag: "es"}, {ID: 2, Label: "Français", Flag: "fr"}, {ID: 5, Label: "Italien", Flag: "it"},
	{ID: 8, Label: "Japonais", Flag: "jp"}, {ID: 7, Label: "Néerlandais", Flag: "nl"}, {ID: 12, Label: "Polonais", Flag: "pl"}, {ID: 18, Label: "Portugais", Flag: "pt"},
	{ID: 11, Label: "Russe", Flag: "ru"}, {ID: -2, Label: "Version originale", Flag: "vo"}}

func langChoices(checked []int) []langChoice {
	out := slices.Clone(multiChoices)
	for i := range out {
		out[i].Checked = slices.Contains(checked, out[i].ID)
	}
	return out
}

// formLanguages : les langues cochées, dans l'ordre proposé.
func formLanguages(r *http.Request) (out []int) {
	for _, c := range multiChoices {
		if slices.Contains(r.PostForm["multi_lang"], strconv.Itoa(c.ID)) {
			out = append(out, c.ID)
		}
	}
	return out
}

type nyaaChoice struct{ Value, Label string }

// Catégories vidéo et filtres de Nyaa (le site n'annonce pas ses catégories : la liste est celle de son formulaire).
var nyaaCats = []nyaaChoice{{"0_0", "Toutes les catégories"}, {"1_0", "Anime (tout)"}, {"1_2", "Anime, traduit en anglais"}, {"1_3", "Anime, traduit dans une autre langue"},
	{"1_4", "Anime, brut (sans sous-titres)"}, {"1_1", "Anime, clips musicaux (AMV)"}, {"4_0", "Prises de vues réelles (tout)"}, {"4_1", "Prises de vues réelles, traduit en anglais"},
	{"4_3", "Prises de vues réelles, traduit dans une autre langue"}, {"4_4", "Prises de vues réelles, brut"}, {"4_2", "Idoles et clips promotionnels"}}
var nyaaFilters = []nyaaChoice{{"0", "Aucun filtre"}, {"1", "Sans les remakes"}, {"2", "Publications de confiance uniquement"}}

// idxData : la liste et les valeurs proposées à l'ajout d'un indexeur.
type idxData struct {
	Rows []idxRow
	New  idxRow
}

func (s *Server) loadIdx() []idxRow {
	var raw string
	var list []map[string]any
	if s.Store.DB.QueryRow(`SELECT json FROM arr_config WHERE app='sonarr' AND name='indexer'`).Scan(&raw) != nil || json.Unmarshal([]byte(raw), &list) != nil {
		return nil
	}
	var out []idxRow
	for _, o := range list {
		r := idxRow{Name: fmt.Sprint(o["name"]), Impl: fmt.Sprint(o["implementation"])}
		var multi []int
		r.RSS, _ = o["enableRss"].(bool)
		r.Auto, _ = o["enableAutomaticSearch"].(bool)
		if p, ok := o["priority"].(float64); ok {
			r.Priority = int(p)
		}
		fields, _ := o["fields"].([]any)
		for _, x := range fields {
			f, _ := x.(map[string]any)
			switch f["name"] {
			case "baseUrl":
				r.URL = fmt.Sprint(f["value"])
			case "apiPath":
				r.APIPath = fmt.Sprint(f["value"])
			case "apiKey":
				v, _ := f["value"].(string)
				r.key = feed.OwnKey(v)
				r.HasKey = r.key != ""
			case "additionalParameters":
				if v, _ := f["value"].(string); r.Impl == "Nyaa" {
					if q, err := url.ParseQuery(strings.TrimPrefix(v, "&")); err == nil {
						r.NyaaCat, r.NyaaFilter = q.Get("cats"), q.Get("filter")
					}
				}
			case "categories":
				var c []string
				if l, ok := f["value"].([]any); ok {
					for _, v := range l {
						c = append(c, fmt.Sprint(int(v.(float64))))
					}
				}
				r.Cats = strings.Join(c, ", ")
			case "seedCriteria.seedTime":
				if v, ok := f["value"].(float64); ok {
					r.Seed = int(v)
				}
			case "multiLanguages":
				l, _ := f["value"].([]any)
				for _, v := range l {
					if n, ok := v.(float64); ok {
						multi = append(multi, int(n))
					}
				}
			case "mhBonus":
				if v, ok := f["value"].(float64); ok {
					r.Bonus = int(v)
				}
			case "minimumSeeders":
				if v, ok := f["value"].(float64); ok {
					r.MinSeeders = int(v)
				}
			}
		}
		if r.Impl == "Nyaa" {
			if r.NyaaCat == "" {
				r.NyaaCat = "0_0"
			}
			if r.NyaaFilter == "" {
				r.NyaaFilter = "0"
			}
			r.NyaaCats, r.NyaaFilters = nyaaCats, nyaaFilters
		}
		r.MultiLangs = langChoices(multi)
		r.Slug = strconv.Itoa(len(out))
		out = append(out, r)
	}
	return out
}

func (s *Server) indexersPage(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	rows := s.loadIdx()
	s.fillCategories(r.Context(), rows)
	added := idxRow{MultiLangs: langChoices(nil), NyaaCat: "1_0", NyaaFilter: "0", NyaaCats: nyaaCats, NyaaFilters: nyaaFilters, RSS: true, Auto: true, Priority: 25, MinSeeders: 1, CatList: checkedCats(standardCats, ""), CatSource: "standard"}
	s.render(w, "indexeurs", http.StatusOK, view{Title: "Indexeurs", User: sess.UserName, CSRF: sess.CSRF, Flash: r.URL.Query().Get("m"), Data: idxData{Rows: rows, New: added}})
}

func (s *Server) indexerSave(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	name := r.PostFormValue("nom")
	cats := strings.Join(r.PostForm["categories"], ",") // une case par catégorie, ou la saisie libre « 2000, 5000 »
	u := cfgedit.IndexerUpdate{NewName: r.PostFormValue("nouveau_nom"), APIKey: r.PostFormValue("cle"), NyaaCat: r.PostFormValue("nyaa_cat"), NyaaFilter: r.PostFormValue("nyaa_filtre"), RSS: r.PostFormValue("rss") == "1", Auto: r.PostFormValue("auto") == "1", Interactive: true,
		Priority: atoi(r.PostFormValue("priorite")), BaseURL: strings.TrimSpace(r.PostFormValue("url")), APIPath: strings.TrimSpace(r.PostFormValue("apipath")),
		Categories: cats, SeedMinutes: atoi(r.PostFormValue("seed")), MinSeeders: atoi(r.PostFormValue("seeders")), Bonus: atoi(r.PostFormValue("bonus")), MultiLanguages: formLanguages(r)}
	if err := s.mutate("indexeur "+name+" modifié", func() error { return cfgedit.SaveIndexer(s.Store.DB, name, u) }); err != nil {
		redirectMsg(w, r, "/reglages/indexeurs", "Non enregistré : "+err.Error())
		return
	}
	s.rescore()
	redirectMsg(w, r, "/reglages/indexeurs", "Indexeur enregistré.")
}

// indexerAdd ajoute un indexeur (Torznab ou Nyaa) aux séries et aux films.
func (s *Server) indexerAdd(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	n := cfgedit.IndexerNew{Name: r.PostFormValue("nom"), Impl: r.PostFormValue("type"), IndexerUpdate: cfgedit.IndexerUpdate{
		APIKey: r.PostFormValue("cle"), NyaaCat: r.PostFormValue("nyaa_cat"), NyaaFilter: r.PostFormValue("nyaa_filtre"),
		RSS: r.PostFormValue("rss") == "1", Auto: r.PostFormValue("auto") == "1", Interactive: true,
		Priority: atoi(r.PostFormValue("priorite")), BaseURL: strings.TrimSpace(r.PostFormValue("url")), APIPath: strings.TrimSpace(r.PostFormValue("apipath")),
		Categories: r.PostFormValue("categories"), SeedMinutes: atoi(r.PostFormValue("seed")), MinSeeders: atoi(r.PostFormValue("seeders")), Bonus: atoi(r.PostFormValue("bonus")), MultiLanguages: formLanguages(r)}}
	if err := s.mutate("indexeur "+n.Name+" ajouté", func() error { return cfgedit.AddIndexer(s.Store.DB, n) }); err != nil {
		redirectMsg(w, r, "/reglages/indexeurs", "Non ajouté : "+err.Error())
		return
	}
	s.rescore()
	redirectMsg(w, r, "/reglages/indexeurs", "Indexeur ajouté. Teste la connexion avec le bouton radar.")
}

func (s *Server) indexerDelete(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	name := r.PostFormValue("nom")
	if err := s.mutate("indexeur "+name+" supprimé", func() error { return cfgedit.DeleteIndexer(s.Store.DB, name) }); err != nil {
		redirectMsg(w, r, "/reglages/indexeurs", "Non supprimé : "+err.Error())
		return
	}
	redirectMsg(w, r, "/reglages/indexeurs", "Indexeur supprimé.")
}

func (s *Server) indexerTest(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	name := r.PostFormValue("nom")
	key, err := s.Cfg.ProwlarrKey()
	if err != nil {
		redirectMsg(w, r, "/reglages/indexeurs", "Clé Prowlarr illisible.")
		return
	}
	srcs, _, err := observe.Sources(s.Store.DB, key)
	if err == nil && len(srcs) == 0 {
		srcs, _, err = observe.SearchSources(s.Store.DB, key)
	}
	for _, src := range srcs {
		if src.Name != name {
			continue
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		n, terr := feed.Test(ctx, &http.Client{Timeout: 30 * time.Second}, src)
		if terr != nil {
			redirectMsg(w, r, "/reglages/indexeurs", name+" : échec — "+terr.Error())
			return
		}
		redirectMsg(w, r, "/reglages/indexeurs", fmt.Sprintf("%s : OK, %d résultat(s) reçus.", name, n))
		return
	}
	redirectMsg(w, r, "/reglages/indexeurs", name+" : introuvable ou désactivé (activer au moins le RSS pour tester).")
}
