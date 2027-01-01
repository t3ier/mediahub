package web

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"mediahub/internal/addmedia"
	"mediahub/internal/fr"
	"mediahub/internal/langue"
	"mediahub/internal/observe"
	"mediahub/internal/renumber"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"mediahub/internal/grab"
	"mediahub/internal/store"
)

const pageSize = 50

type mediaRow struct {
	ID          int64
	Title, Kind string
	Status      string
	Year        sql.NullInt64
	Monitored   bool
	Profile     string
	Root        string // dossier racine seul (sans le dossier du média)
	Have, Total int
	Manque      int // suivis, diffusés et sans fichier
	Size        string
	Poster      string
	Added       string
	Queued      bool   // un téléchargement est en file
	Sub         string // ligne sous le titre : la valeur sur laquelle on trie
}

// sortValue : ce que la grille écrit sous le titre, pour que le tri choisi se lise.
func sortValue(m mediaRow, tri string) string {
	switch tri {
	case "profil":
		return m.Profile
	case "dossier":
		return m.Root
	case "taille":
		return m.Size
	case "ajout":
		return m.Added
	case "fichiers":
		return fmt.Sprintf("%d / %d", m.Have, m.Total)
	}
	if m.Year.Valid {
		return strconv.FormatInt(m.Year.Int64, 10)
	}
	return ""
}

// triTitre : le titre sans ses accents, pour que « À la recherche… » se range avec les A et non après les Z.
const triTitre = "plie(m.sort_title)"

// titreContient : filtre SQL (média « m », un paramètre) sur tous les titres d'un média : le titre affiché, le titre
// français, le titre d'origine et les titres alternatifs. « L'Attaque des Titans » trouve ainsi « Attack on Titan ».
const titreContient = `instr(plie(m.title) || '|' || plie(COALESCE(json_extract(m.raw,'$.titleFR'),'')) || '|' || plie(COALESCE(json_extract(m.raw,'$.originalTitle'),''))
	|| '|' || COALESCE((SELECT group_concat(plie(json_extract(a.value,'$.title')), '|') FROM json_each(m.raw,'$.alternateTitles') a),''), plie(?)) > 0`

// colHead : en-tête de colonne triable (clic = tri, second clic = sens inverse).
type colHead struct {
	Label, URL, Dir string // Dir : "asc", "desc" ou "" si la colonne n'est pas le tri courant
}

type libraryData struct {
	Kind, Q                string
	Monitor, Sort          string
	Dir                    string
	Cols                   []colHead
	Rows                   []mediaRow
	Count                  int
	NSeries, NMovies, NAll int // compteurs des onglets, filtres en cours appliqués
	Pages                  int
	Next                   string // la même liste, avec 50 éléments de plus
	Self                   string // adresse de la page courante (retour après une action sur la sélection)
	Filters                []filterChoice
}

// filterChoice : un choix du bouton « Filtrer ».
type filterChoice struct {
	Label, Value, URL string
	Count             int
	On                bool
}

// Actif : le type choisi, affiché sur le bouton (vide : tout).
func (d libraryData) Actif() string {
	for _, c := range d.Filters {
		if c.On && c.Value != "all" {
			return c.Label
		}
	}
	return ""
}

type epRow struct {
	Season    int
	Number    int
	Title     string
	AirDate   string
	Monitored bool
	HasFile   bool
	Quality   string
	Score     int
	Queued    bool // un téléchargement est en file
	Upcoming  bool // pas encore diffusé
	File      fileRow
}

type seasonRow struct {
	Number      int
	Have, Total int
	Mon         int // épisodes suivis
	Sans        int // épisodes diffusés sans fichier, suivis ou non
	Manque      int // parmi eux, ceux qui sont suivis
}

// Complet : tout ce qui est suivi et déjà diffusé est là. Un épisode annoncé, ou qu'on ne suit pas, ne manque pas.
func (x seasonRow) Complet() bool { return x.Manque == 0 && x.Have > 0 }

type fileRow struct {
	Name, Path, Quality, Group, Size, Added string
	Voices, Subs                            []nomDrapeau
	Tech                                    []string
	Score                                   int
}

type mediaData struct {
	Fanart      string // grande image en tête de fiche ; vide : affiche et titre
	M           mediaRow
	Path        string
	Overview    string
	Extrait     string // début de la description quand elle dépasse 250 caractères
	Tmdb        sql.NullInt64
	Tvdb        sql.NullInt64
	Imdb        string
	Seasons     []seasonRow
	Files       []fileRow
	Reglages    addData // fenêtre « Réglages » : les mêmes champs que l'ajout
	CanSearch   bool
	CanDelete   bool // la suppression peut aussi effacer le dossier du disque
	FirstSeason int
	Live        *liveDL
}

func humanSize(n int64) string {
	const u = 1024.0
	f := float64(n)
	switch {
	case f >= u*u*u*u:
		return virgule(fmt.Sprintf("%.2f To", f/(u*u*u*u)))
	case f >= u*u*u:
		return virgule(fmt.Sprintf("%.1f Go", f/(u*u*u)))
	case f >= u*u:
		return fmt.Sprintf("%.0f Mo", f/(u*u))
	}
	return fmt.Sprintf("%d o", n)
}

// virgule : séparateur décimal français.
func virgule(s string) string { return strings.Replace(s, ".", ",", 1) }

var statuts = map[string]string{"released": "Sorti", "continuing": "En cours de diffusion", "ended": "Terminée", "announced": "Annoncé", "inCinemas": "En salles", "upcoming": "À venir", "deleted": "Retiré de TMDB", "tba": "Date inconnue"}

var langues = strings.NewReplacer("French", "Français", "English", "Anglais", "Japanese", "Japonais", "German", "Allemand", "Spanish", "Espagnol", "Italian", "Italien", "Korean", "Coréen", "Chinese", "Chinois", "Portuguese", "Portugais", "Russian", "Russe", "Unknown", "Inconnue")

func statut(s string) string {
	if v, ok := statuts[s]; ok {
		return v
	}
	return s
}

// nomDrapeau : une langue, et le drapeau qui le représente (vide : la langue est écrite).
type nomDrapeau struct{ Nom, Drapeau string }

func drapeaux(noms []string) (out []nomDrapeau) {
	for _, n := range noms {
		out = append(out, nomDrapeau{n, langue.Pays(n)})
	}
	return out
}

// describe range les caractéristiques d'un fichier en pastilles : voix et sous-titres lus par MediaInfo (à défaut,
// langues annoncées par la release et indications de son nom), puis résolution et codecs.
func (f *fileRow) describe(kind, info, languages string) {
	var m map[string]any
	_ = json.Unmarshal([]byte(info), &m)
	str := func(k string) string { v, _ := m[k].(string); return v }
	voix := grab.TrackLanguages(str("audioLanguages"))
	if len(voix) == 0 {
		annonce := grab.LanguageLabel(kind, languages) // identifiants « [2,1] » ; à défaut, des noms
		if annonce == "" {
			annonce = languages
		}
		voix = liste(langues.Replace(annonce))
	}
	f.Voices, f.Subs = drapeaux(voix), drapeaux(liste(grab.SubtitleLabel(f.Name, str("subtitles"))))
	for _, k := range []string{"resolution", "videoCodec", "audioCodec"} {
		if v := str(k); v != "" {
			f.Tech = append(f.Tech, v)
		}
	}
}

// liste découpe « a, b » (ou un tableau JSON de langues) en éléments ; vide pour un texte vide.
func liste(s string) (out []string) {
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '[' || r == ']' || r == '"' }) {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	s.Log.Error("base de données", "err", err)
	http.Error(w, "erreur interne", http.StatusInternalServerError)
}

func (s *Server) library(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	kind := r.URL.Query().Get("type")
	if kind != "movie" && kind != "series" {
		kind = "all"
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	qs := r.URL.Query()
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	d := libraryData{Kind: kind, Q: q, Monitor: qs.Get("suivi"), Sort: qs.Get("tri")}
	where, args := "1=1", []any{}
	switch d.Monitor {
	case "oui":
		where += " AND m.monitored=1"
	case "non":
		where += " AND m.monitored=0"
	}
	// tri par clic sur l'en-tête d'une colonne : liste blanche de colonnes, sens validé
	sortCols := []struct{ Key, Label, SQL, First string }{
		{"titre", "Titre", triTitre, "asc"}, {"annee", "Année", "m.year", "desc"}, {"profil", "Profil", "COALESCE(p.name,'')", "asc"},
		{"dossier", "Dossier", "COALESCE(NULLIF(m.root_folder,''), m.path)", "asc"},
		{"fichiers", "Fichiers", "CASE WHEN m.kind='movie' THEN (SELECT COUNT(*) FROM media_file f WHERE f.media_id=m.id) ELSE (SELECT COUNT(*) FROM media_file f WHERE f.media_id=m.id)*1.0/MAX(1,(SELECT COUNT(*) FROM episode e WHERE e.media_id=m.id AND e.season>0)) END", "desc"},
		{"taille", "Taille", "m.size_on_disk", "desc"}, {"ajout", "Ajouté", "m.added_at", "desc"},
	}
	order := triTitre + " ASC"
	if d.Sort == "" {
		d.Sort = "titre"
	}
	for _, c := range sortCols {
		if c.Key != d.Sort {
			continue
		}
		d.Dir = qs.Get("sens")
		if d.Dir != "asc" && d.Dir != "desc" {
			d.Dir = c.First
		}
		order = c.SQL + " " + strings.ToUpper(d.Dir) + ", " + triTitre + " ASC"
	}
	if d.Dir == "" {
		d.Sort, d.Dir = "titre", "asc"
	}
	for _, c := range sortCols {
		h := colHead{Label: c.Label}
		next := c.First
		if c.Key == d.Sort {
			h.Dir = d.Dir
			next = map[string]string{"asc": "desc", "desc": "asc"}[d.Dir]
		}
		h.URL = fmt.Sprintf("/bibliotheque?type=%s&q=%s&suivi=%s&tri=%s&sens=%s", kind, url.QueryEscape(q), d.Monitor, c.Key, next)
		d.Cols = append(d.Cols, h)
	}
	if q != "" {
		where += " AND " + titreContient
		args = append(args, q)
	}
	// une seule lecture pour les trois compteurs des onglets (filtres en cours appliqués), puis le filtre de type
	if err := s.Store.DB.QueryRow("SELECT COALESCE(SUM(m.kind='series'),0), COALESCE(SUM(m.kind='movie'),0) FROM media m WHERE "+where, args...).Scan(&d.NSeries, &d.NMovies); err != nil {
		s.fail(w, err)
		return
	}
	d.NAll = d.NSeries + d.NMovies
	d.Count = d.NAll
	if kind != "all" {
		d.Count = map[string]int{"series": d.NSeries, "movie": d.NMovies}[kind]
		where += " AND m.kind = ?"
		args = append(args, kind)
	}
	// La page n contient tout ce qui précède : la liste s'allonge au défilement, et son adresse la redonne en entier.
	d.Pages = max(1, (d.Count+pageSize-1)/pageSize)
	page = min(page, d.Pages)
	rows, err := s.Store.DB.Query(`SELECT m.id, m.title, m.year, m.monitored, m.status, m.size_on_disk,
		COALESCE(p.name,''),
		CASE m.kind WHEN 'series' THEN (SELECT COUNT(*) FROM episode e WHERE e.media_id = m.id AND e.season > 0 AND e.monitored = 1 AND COALESCE(e.file_src_id,0) <> 0)
			ELSE (SELECT COUNT(*) FROM media_file f WHERE f.media_id = m.id) END,
		(SELECT COUNT(*) FROM episode e WHERE e.media_id = m.id AND e.season > 0 AND e.monitored = 1),
		(SELECT COUNT(*) FROM episode e WHERE e.media_id = m.id AND e.season > 0 AND e.monitored = 1 AND COALESCE(e.file_src_id,0) = 0 AND e.air_date <> '' AND e.air_date <= ?),
		COALESCE((SELECT json_extract(j.value,'$.remoteUrl') FROM json_each(m.raw,'$.images') j WHERE json_extract(j.value,'$.coverType')='poster' LIMIT 1),''), m.kind, m.added_at, COALESCE(m.root_folder,''), COALESCE(m.path,'')
		FROM media m LEFT JOIN quality_profile p ON p.src_id = m.quality_profile_id AND p.app = CASE m.kind WHEN 'series' THEN 'sonarr' ELSE 'radarr' END
		WHERE `+where+` ORDER BY `+order+` LIMIT ?`, append(append([]any{time.Now().Format("2006-01-02")}, args...), page*pageSize)...)
	if err != nil {
		s.fail(w, err)
		return
	}
	defer rows.Close()
	for rows.Next() {
		var m mediaRow
		var size int64
		var rootFolder, mpath string
		if err := rows.Scan(&m.ID, &m.Title, &m.Year, &m.Monitored, &m.Status, &size, &m.Profile, &m.Have, &m.Total, &m.Manque, &m.Poster, &m.Kind, &m.Added, &rootFolder, &mpath); err != nil {
			s.fail(w, err)
			return
		}
		if m.Size = "—"; size > 0 {
			m.Size = humanSize(size)
		}
		m.Root = strings.TrimRight(strings.ReplaceAll(rootFolder, "\\", "/"), "/")
		if m.Root == "" && mpath != "" { // média sans racine enregistrée : le parent de son dossier
			m.Root = path.Dir(strings.TrimRight(strings.ReplaceAll(mpath, "\\", "/"), "/"))
		}
		if len(m.Added) >= 10 {
			m.Added = fr.ISODate(m.Added[:10])
		}
		if m.Kind == "movie" {
			m.Total = 1
			m.Manque = max(0, 1-m.Have)
		}
		m.Sub = sortValue(m, d.Sort)
		d.Rows = append(d.Rows, m)
	}
	rows.Close()
	queued := s.inQueue()
	for i := range d.Rows {
		d.Rows[i].Queued = queued[d.Rows[i].ID]
	}
	link := func(p int) string {
		return fmt.Sprintf("/bibliotheque?type=%s&q=%s&suivi=%s&tri=%s&sens=%s&page=%d", kind, url.QueryEscape(q), d.Monitor, d.Sort, d.Dir, p)
	}
	d.Self = link(page)
	filtre := func(k string) string {
		return fmt.Sprintf("/bibliotheque?type=%s&q=%s&suivi=%s&tri=%s&sens=%s", k, url.QueryEscape(q), d.Monitor, d.Sort, d.Dir)
	}
	for _, c := range []filterChoice{{Label: "Tout", Value: "all", Count: d.NAll}, {Label: "Films", Value: "movie", Count: d.NMovies}, {Label: "Séries", Value: "series", Count: d.NSeries}} {
		c.On, c.URL = kind == c.Value, filtre(c.Value)
		d.Filters = append(d.Filters, c)
	}
	if page < d.Pages {
		d.Next = link(page + 1)
	}
	s.render(w, "library", http.StatusOK, view{Title: "Médias", Q: d.Q, User: sess.UserName, CSRF: sess.CSRF, Data: d})
}

// sansFichier : l'épisode e est diffusé et n'a pas de fichier. Un paramètre : la date du jour.
const sansFichier = `(e.air_date <> '' AND e.air_date <= ? AND NOT EXISTS(SELECT 1 FROM media_file f WHERE f.media_id = e.media_id AND f.src_id = e.file_src_id AND e.file_src_id <> 0))`

func (s *Server) mediaPage(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.notFound(w, r, sess)
		return
	}
	var d mediaData
	var size int64
	err = s.Store.DB.QueryRow(`SELECT m.id, m.kind, m.title, m.year, m.monitored, m.status, m.size_on_disk, m.path, m.overview,
		m.tmdb_id, m.tvdb_id, COALESCE(m.imdb_id,''), COALESCE(p.name,''),
		COALESCE((SELECT json_extract(j.value,'$.remoteUrl') FROM json_each(m.raw,'$.images') j WHERE json_extract(j.value,'$.coverType')='poster' LIMIT 1),'')
		,`+fanartSQL+`
		FROM media m LEFT JOIN quality_profile p ON p.src_id = m.quality_profile_id AND p.app = CASE m.kind WHEN 'series' THEN 'sonarr' ELSE 'radarr' END WHERE m.id = ?`, id).
		Scan(&d.M.ID, &d.M.Kind, &d.M.Title, &d.M.Year, &d.M.Monitored, &d.M.Status, &size, &d.Path, &d.Overview,
			&d.Tmdb, &d.Tvdb, &d.Imdb, &d.M.Profile, &d.M.Poster, &d.Fanart)
	if err == sql.ErrNoRows {
		s.notFound(w, r, sess)
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	if d.M.Size = "—"; size > 0 {
		d.M.Size = humanSize(size)
	}

	if d.M.Kind == "movie" {
		bonus := observe.FileBonuses(s.Store.DB, id)
		frows, err := s.Store.DB.Query(`SELECT id, relative_path, size, quality, release_group, languages, custom_format_score, added_at, media_info
			FROM media_file WHERE media_id = ? ORDER BY relative_path`, id)
		if err != nil {
			s.fail(w, err)
			return
		}
		defer frows.Close()
		for frows.Next() {
			var fid, sz int64
			var f fileRow
			var info string
			var languages string
			if err := frows.Scan(&fid, &f.Path, &sz, &f.Quality, &f.Group, &languages, &f.Score, &f.Added, &info); err != nil {
				s.fail(w, err)
				return
			}
			f.Size, f.Name = humanSize(sz), path.Base(f.Path)
			f.Score += bonus[fid]
			f.describe("movie", info, languages)
			if len(f.Added) >= 10 {
				f.Added = fr.ISODate(f.Added[:10])
			}
			d.Files = append(d.Files, f)
		}
	} else {
		// seuls les totaux de chaque saison sont calculés ici ; les épisodes d'une saison ne sont lus (et envoyés)
		// que lorsqu'elle est dépliée : voir mediaSeason.
		today := time.Now().Format("2006-01-02")
		srows, err := s.Store.DB.Query(`SELECT e.season, COUNT(*), COALESCE(SUM(e.monitored = 1), 0),
			COALESCE(SUM(EXISTS(SELECT 1 FROM media_file f WHERE f.media_id = e.media_id AND f.src_id = e.file_src_id AND e.file_src_id <> 0)), 0),
			COALESCE(SUM(`+sansFichier+`), 0), COALESCE(SUM(e.monitored = 1 AND `+sansFichier+`), 0)
			FROM episode e WHERE e.media_id = ? GROUP BY e.season ORDER BY e.season DESC`, today, today, id)
		if err != nil {
			s.fail(w, err)
			return
		}
		defer srows.Close()
		for srows.Next() {
			var sr seasonRow
			if err := srows.Scan(&sr.Number, &sr.Total, &sr.Mon, &sr.Have, &sr.Sans, &sr.Manque); err != nil {
				s.fail(w, err)
				return
			}
			d.Seasons = append(d.Seasons, sr)
		}
	}
	if len(d.Seasons) > 0 {
		d.FirstSeason = d.Seasons[0].Number
	}
	d.Reglages = addData{Kind: d.M.Kind, Edit: true, Profiles: addmedia.Profiles(s.Store.DB, d.M.Kind), Root: filepath.Dir(filepath.Clean(d.Path)), Numerotation: renumber.Choice(s.Store.DB, d.M.ID)}
	for _, p := range addmedia.RootsFor(s.Store.DB, d.M.Kind) {
		d.Reglages.Roots = append(d.Reglages.Roots, filepath.Clean(p))
	}
	if !slices.Contains(d.Reglages.Roots, d.Reglages.Root) { // rangé hors des dossiers racines actuels : il y reste tant qu'on n'en choisit pas un autre
		d.Reglages.Roots = append([]string{d.Reglages.Root}, d.Reglages.Roots...)
	}
	_ = s.Store.DB.QueryRow(`SELECT COALESCE(quality_profile_id,0), series_type, COALESCE(CASE WHEN json_valid(raw) THEN json_extract(raw,'$.minimumAvailability') END,'') FROM media WHERE id=?`, id).
		Scan(&d.Reglages.ProfileID, &d.Reglages.Type, &d.Reglages.Dispo)
	if !slices.ContainsFunc(d.Reglages.Profiles, func(p addmedia.Profile) bool { return p.ID == d.Reglages.ProfileID }) {
		d.Reglages.ProfileID = 0 // profil supprimé : à choisir, jamais le premier de la liste d'office
	}
	d.CanSearch = s.Search != nil
	d.Live = summarize(s.liveQueue(r.Context(), id))
	d.Overview = s.overviewFR(r.Context(), id, d.M.Kind, int(d.Tmdb.Int64), int(d.Tvdb.Int64), d.Overview)
	d.Extrait = extrait(d.Overview, 250)
	d.CanDelete = s.canDelete()
	s.render(w, "media", http.StatusOK, view{Title: d.M.Title, User: sess.UserName, CSRF: sess.CSRF, Flash: r.URL.Query().Get("m"), Data: d})
}

// overviewFR renvoie le résumé en français (TMDB) quand il existe, sinon le résumé déjà connu (anglais pour un média
// importé de Sonarr ou Radarr). Le résultat est gardé en base : TMDB n'est interrogé qu'à la première visite, puis
// une fois par mois tant qu'aucun résumé français n'existe.
func (s *Server) overviewFR(ctx context.Context, id int64, kind string, tmdbID, tvdbID int, fallback string) string {
	var txt, at string
	if s.Store.DB.QueryRow(`SELECT overview_fr, overview_fr_at FROM media WHERE id=?`, id).Scan(&txt, &at) != nil {
		return fallback
	}
	if txt != "" {
		return txt
	}
	if t, err := time.Parse(time.RFC3339, at); err == nil && time.Since(t) < 30*24*time.Hour {
		return fallback
	}
	c := s.tmdbClient()
	if c == nil || (tmdbID <= 0 && tvdbID <= 0) {
		return fallback
	}
	// La page ne attend pas TMDB : le résumé est cherché en arrière-plan (une fois par mois au plus tant qu'il manque)
	// et s'affichera à la visite suivante. La date est posée tout de suite pour qu'une seule recherche parte.
	_, _ = s.Store.DB.Exec(`UPDATE media SET overview_fr_at=? WHERE id=?`, time.Now().UTC().Format(time.RFC3339), id)
	go func() {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		got, err := c.OverviewFR(cctx, kind, tmdbID, tvdbID)
		if err != nil {
			s.Log.Debug("résumé français indisponible", "id", id, "err", err)
			return
		}
		_, _ = s.Store.DB.Exec(`UPDATE media SET overview_fr=? WHERE id=?`, got, id)
	}()
	return fallback
}

// seasonData : les épisodes d'une saison, chargés quand elle est dépliée.
type seasonData struct {
	MediaID   int64
	Title     string
	CanSearch bool
	Episodes  []epRow
}

// mediaSeason rend le tableau des épisodes d'une saison (fragment inséré dans la fiche à l'ouverture de la saison).
func (s *Server) mediaSeason(w http.ResponseWriter, r *http.Request, sess *store.Session) {
	id, err1 := strconv.ParseInt(r.PathValue("id"), 10, 64)
	n, err2 := strconv.Atoi(r.PathValue("n"))
	if err1 != nil || err2 != nil {
		s.notFound(w, r, sess)
		return
	}
	d := seasonData{MediaID: id, CanSearch: s.Search != nil}
	if s.Store.DB.QueryRow(`SELECT title FROM media WHERE id = ? AND kind = 'series'`, id).Scan(&d.Title) != nil {
		s.notFound(w, r, sess)
		return
	}
	bonus := observe.FileBonuses(s.Store.DB, id)
	rows, err := s.Store.DB.Query(`SELECT e.number, e.title, e.air_date, e.monitored, COALESCE(f.quality,''), COALESCE(f.custom_format_score,0), COALESCE(f.id,0),
		COALESCE(f.relative_path,''), COALESCE(f.size,0), COALESCE(f.release_group,''), COALESCE(f.languages,''), COALESCE(f.added_at,''), COALESCE(f.media_info,'')
		FROM episode e LEFT JOIN media_file f ON f.media_id = e.media_id AND f.src_id = e.file_src_id AND e.file_src_id <> 0
		WHERE e.media_id = ? AND e.season = ? ORDER BY e.number`, id, n)
	if err != nil {
		s.fail(w, err)
		return
	}
	defer rows.Close()
	today := time.Now().Format("2006-01-02")
	for rows.Next() {
		e := epRow{Season: n}
		var size, fid int64
		var languages, info string
		f := &e.File
		if err := rows.Scan(&e.Number, &e.Title, &e.AirDate, &e.Monitored, &e.Quality, &e.Score, &fid, &f.Path, &size, &f.Group, &languages, &f.Added, &info); err != nil {
			s.fail(w, err)
			return
		}
		e.HasFile = fid != 0
		e.Score += bonus[fid]
		if e.HasFile {
			f.Size, f.Name = humanSize(size), path.Base(f.Path)
			f.describe("series", info, languages)
			if len(f.Added) >= 10 {
				f.Added = fr.ISODate(f.Added[:10])
			}
		}
		e.Upcoming = e.AirDate == "" || e.AirDate > today
		e.AirDate = fr.ISODate(e.AirDate)
		d.Episodes = append(d.Episodes, e)
	}
	rows.Close() // la base n'a qu'une connexion
	file := s.queued()
	for i := range d.Episodes {
		e := &d.Episodes[i]
		e.Queued = file[fmt.Sprintf("%d:%d", id, n)] || file[fmt.Sprintf("%d:%d:%d", id, n, e.Number)]
	}
	s.render(w, "saison", http.StatusOK, view{Title: d.Title + ", saison " + strconv.Itoa(n), Fragment: frag(r), User: sess.UserName, CSRF: sess.CSRF, Crumbs: mediaCrumbs(id, d.Title, "Saison "+strconv.Itoa(n)), Data: d})
}

// extrait : les max premiers caractères de texte, coupés entre deux mots ; "" si tout tient.
func extrait(texte string, max int) string {
	r := []rune(texte)
	if len(r) <= max {
		return ""
	}
	cut := string(r[:max])
	if i := strings.LastIndexByte(cut, ' '); i > len(cut)/2 {
		cut = cut[:i]
	}
	return strings.TrimRight(cut, " ,;:.") + "…"
}
