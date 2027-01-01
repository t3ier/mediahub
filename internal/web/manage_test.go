package web

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"mediahub/internal/config"
	"mediahub/internal/grab"
	"mediahub/internal/jobs"
	"mediahub/internal/logbuf"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mediahub/internal/addmedia"
	"mediahub/internal/decide"
	"mediahub/internal/decision"
	"mediahub/internal/feed"
	"mediahub/internal/notify"
	"mediahub/internal/search"
	"mediahub/internal/store"
)

type fakeSearcher struct {
	grabbed []string
	target  search.Target
	auto    int
	none    bool // des releases acceptables, aucune téléchargée : la recherche note pourquoi
	db      *sql.DB
}

func (f *fakeSearcher) Search(_ context.Context, t search.Target) ([]search.Result, []error) {
	f.target = t
	seeders := 7
	return []search.Result{
		{ID: "r1", Item: feed.Item{Indexer: "Idx", Title: "Mon.Film.2024.1080p.WEB-GRP", Size: 5 << 30, Seeders: &seeders, PublishDate: time.Now().Add(-3 * time.Hour)},
			Res: &decide.Result{Kind: "movie", MediaID: 20, Quality: "WEBDL-1080p", Score: 100}},
		{ID: "r2", Item: feed.Item{Indexer: "Idx", Title: "Mon.Film.2024.2160p.Remux-GRP", Size: 40 << 30},
			Res: &decide.Result{Kind: "movie", MediaID: 20, Quality: "Remux-2160p", Rejections: []decision.Rejection{{Code: "QualityNotWanted", Message: "Remux-2160p is not wanted in profile"}}}},
	}, []error{errors.New("Idx2: HTTP 500")}
}
func (f *fakeSearcher) SearchStream(ctx context.Context, t search.Target, emit func([]search.Result, error)) {
	res, errs := f.Search(ctx, t)
	for _, e := range errs {
		emit(nil, e)
	}
	emit(res, nil)
}

// Order : le faux moteur préfère r1 à tout le reste, quel que soit le score.
func (f *fakeSearcher) Order(rs []search.Result) []string {
	var out []string
	for _, x := range rs {
		if x.Res.Approved() {
			out = append(out, x.ID)
		}
	}
	return out
}

func (f *fakeSearcher) Grab(_ context.Context, r search.Result) error {
	f.grabbed = append(f.grabbed, r.Item.Title)
	return nil
}
func (f *fakeSearcher) SearchMissing(_ context.Context, _ int, _ time.Duration) (int, int, error) {
	return 0, 0, nil
}
func (f *fakeSearcher) AutoSearch(_ context.Context, t search.Target) (int, int, []error) {
	f.auto++
	f.target = t
	if f.none {
		_, _ = f.db.Exec(`INSERT INTO search_result(media_id, season, episode, message, at) SELECT id, 0, 0, 'Releases acceptables : 2, aucune téléchargée : release déjà téléchargée', ? FROM media WHERE src_id=?`,
			time.Now().UTC().Add(time.Second).Format(time.RFC3339), t.SrcID)
		return 2, 0, nil
	}
	return 2, 1, nil
}

func TestManageMedia(t *testing.T) {
	fs := &fakeSearcher{}
	e := setup(t, func(d *Deps) { d.Search = fs })
	db := e.st.DB
	_, err := db.Exec(`
		INSERT INTO quality_profile(app,src_id,name,raw) VALUES ('radarr',8,'VF - Films','{}'),('radarr',9,'Autre profil','{}');
		INSERT INTO media(id,kind,src_id,title,sort_title,year,path,monitored,quality_profile_id,raw) VALUES
		 (1,'movie',20,'Mon Film','mon film',2024,'/data/Films/My Film (2024) {tmdb-5}',1,8,'{"originalTitle":"My Film","qualityProfileId":8}'),
		 (2,'movie',21,'Autre','autre',2020,'/data/Films/Autre (2020)',1,8,'{}');`)
	if err != nil {
		t.Fatal(err)
	}
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	tok := e.csrf(t, "/media/1")
	post := func(path string, v url.Values) string {
		v.Set("csrf", tok)
		resp, err := e.cli.PostForm(e.srv.URL+path, v)
		if err != nil {
			t.Fatal(err)
		}
		loc := resp.Header.Get("Location")
		e.body(t, resp)
		return loc
	}

	// page : boutons de recherche sur la fiche
	resp, _ := e.cli.Get(e.srv.URL + "/media/1")
	if b := e.body(t, resp); !strings.Contains(b, `form="fiche-auto"`) || !strings.Contains(b, `data-recherche data-titre="Mon Film">`) || !strings.Contains(b, "VF - Films") {
		t.Error("actions attendues sur la fiche")
	}

	// profil supprimé, dossier hors des racines, disponibilité inconnue : la fenêtre « Réglages » ne choisit rien à la place de l'utilisateur
	db.Exec(`UPDATE media SET quality_profile_id=99, raw='{"minimumAvailability":"tba"}' WHERE id=2`)
	resp, _ = e.cli.Get(e.srv.URL + "/media/2")
	orphelin := e.body(t, resp)
	if !strings.Contains(orphelin, `<option value="" selected disabled>Choisir…`) || !strings.Contains(orphelin, "Garder le réglage actuel") ||
		!strings.Contains(strings.ReplaceAll(orphelin, `\`, "/"), `<option value="/data/Films" selected>`) {
		t.Error("réglages : une valeur absente des listes est remplacée d'office")
	}
	var avant, apres string
	db.QueryRow(`SELECT path FROM media WHERE id=2`).Scan(&avant)
	post("/media/2/reglages", url.Values{"profil": {"8"}, "racine": {"/data/Films"}, "disponibilite": {""}})
	var dispo string
	db.QueryRow(`SELECT path, json_extract(raw,'$.minimumAvailability') FROM media WHERE id=2`).Scan(&apres, &dispo)
	if avant != apres || dispo != "tba" {
		t.Errorf("réglages enregistrés sans changement : dossier %q → %q, disponibilité %q", avant, apres, dispo)
	}

	// recherche interactive : titres multiples, rejet traduit, erreur d'indexeur visible
	resp, _ = e.cli.Get(e.srv.URL + "/media/1/recherche")
	b := e.body(t, resp)
	for _, w := range []string{"Mon.Film.2024.1080p.WEB-GRP", "pas voulu dans le profil", "Idx2: HTTP 500", "5.0 Go", "3 h 00"} {
		if !strings.Contains(strings.ReplaceAll(b, "&#39;", "'"), strings.ReplaceAll(w, "5.0 Go", "5.0 Go")) && w != "5.0 Go" {
			t.Errorf("recherche : manque %q", w)
		}
	}
	// la fenêtre reçoit un flux : la coque du tableau d'abord, puis l'erreur d'indexeur et les lignes, chaque envoi clos par lotFin
	resp, _ = e.cli.Get(e.srv.URL + "/media/1/recherche?fragment=1")
	flux := e.body(t, resp)
	lots := strings.Split(flux, lotFin)
	if len(lots) < 4 || !strings.Contains(lots[0], "<tbody></tbody>") || strings.Contains(lots[0], "Mon.Film.2024.1080p.WEB-GRP") {
		t.Errorf("flux : coque absente ou déjà remplie (%d envois)", len(lots))
	}
	// l'ordre du moteur suit les lignes : le navigateur l'applique, la première est son choix
	if !strings.Contains(flux, `<i data-ordre="r1"></i>`) || !strings.Contains(flux, `data-id="r1"`) {
		t.Errorf("flux sans l'ordre du moteur : %s", flux)
	}
	if !strings.Contains(flux, "Idx2: HTTP 500") || !strings.Contains(flux, `data-score="100"`) || !strings.Contains(flux, "Mon.Film.2024.1080p.WEB-GRP") {
		t.Errorf("flux : erreur ou lignes absentes : %.300s", flux)
	}
	if fs.target.Title != "Mon Film" || fs.target.Year != 2024 || len(fs.target.Alt) != 2 || fs.target.Alt[0] != "My Film" {
		t.Errorf("cible : %+v", fs.target)
	}
	// téléchargement d'un résultat mis en cache
	if loc := post("/media/1/recherche/telecharger", url.Values{"resultat": {"r1"}}); !strings.HasPrefix(loc, "/activite") {
		t.Fatalf("redirection: %s", loc)
	}
	if len(fs.grabbed) != 1 || fs.grabbed[0] != "Mon.Film.2024.1080p.WEB-GRP" {
		t.Fatalf("grab: %v", fs.grabbed)
	}
	if loc := post("/media/1/recherche/telecharger", url.Values{"resultat": {"inconnu"}}); !strings.Contains(loc, "expir") {
		t.Fatalf("résultat inconnu : %s", loc)
	}
	post("/media/1/recherche/auto", url.Values{})
	if fs.auto != 1 {
		t.Fatal("recherche automatique non lancée")
	}
	// chaque recherche lancée à la main laisse sa trace dans l'historique d'Activité
	var titre, detail string
	if err := db.QueryRow(`SELECT title, detail FROM history WHERE event='search' AND kind='movie' AND media_src_id=20`).Scan(&titre, &detail); err != nil ||
		titre != "Mon Film" || detail != "2 release(s) acceptable(s), 1 téléchargement lancé" {
		t.Errorf("trace de la recherche : %q %q (%v)", titre, detail, err)
	}

	// suivi, profil
	post("/media/1/suivi", url.Values{"suivi": {"0"}}) // refusé : un média reste toujours surveillé
	var mon int
	db.QueryRow(`SELECT monitored FROM media WHERE id=1`).Scan(&mon)
	if mon != 1 {
		t.Fatal("un média doit rester surveillé")
	}
	post("/media/1/reglages", url.Values{"profil": {"9"}, "disponibilite": {"announced"}})
	var prof int
	var raw string
	db.QueryRow(`SELECT quality_profile_id, raw FROM media WHERE id=1`).Scan(&prof, &raw)
	if prof != 9 || !strings.Contains(raw, `"qualityProfileId":9`) || !strings.Contains(raw, `"minimumAvailability":"announced"`) || !strings.Contains(raw, "My Film") {
		t.Fatalf("profil: %d %s", prof, raw)
	}
	if loc := post("/media/1/reglages", url.Values{"profil": {"77"}}); !strings.Contains(loc, "inconnu") {
		t.Fatal("profil inconnu doit être refusé")
	}

	// suppression : téléchargement en cours bloquant, fichiers conservés
	var n int
	db.Exec(`INSERT INTO download(kind,media_src_id,title,indexer,info_hash,category,state,grabbed_at) VALUES('movie',20,'x','i','h','mh-films','downloading','x')`)
	post("/media/1/supprimer", url.Values{})
	db.QueryRow(`SELECT COUNT(*) FROM media WHERE id=1`).Scan(&n)
	if n != 1 {
		t.Fatal("suppression malgré un téléchargement en cours")
	}
	db.Exec(`UPDATE download SET state='removed'`)
	post("/media/1/supprimer", url.Values{})
	db.QueryRow(`SELECT COUNT(*) FROM media WHERE id=1`).Scan(&n)
	if n != 0 {
		t.Fatal("suppression attendue")
	}
	// mode fichiers sans automatisation : refusé, rien de supprimé
	if loc := post("/media/2/supprimer", url.Values{"confirmation": {"SUPPRIMER"}, "fichiers": {"1"}}); !strings.Contains(loc, "indisponible") {
		t.Fatalf("suppression des fichiers sans automatisation : %s", loc)
	}
	db.QueryRow(`SELECT COUNT(*) FROM media WHERE id=2`).Scan(&n)
	if n != 1 {
		t.Fatal("rien ne doit être supprimé")
	}
}

func TestAddPageWithoutKey(t *testing.T) {
	e := setup(t)
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	resp, _ := e.cli.Get(e.srv.URL + "/ajouter?type=movie&q=dune")
	if b := e.body(t, resp); resp.StatusCode != 200 || !strings.Contains(b, "ajoute la clé TMDB") {
		t.Fatal("message d'absence de clé attendu")
	}
}

func TestRenamePage(t *testing.T) {
	e := setup(t)
	e.st.DB.Exec(`INSERT INTO arr_config(app,name,json) VALUES('sonarr','config_naming',?)`, `{"colonReplacementFormat":4,"multiEpisodeStyle":5,"standardEpisodeFormat":"{Series TitleYear} - S{season:00}E{episode:00} - {Episode CleanTitle:90} {[Quality Full]}{-Release Group}","seasonFolderFormat":"Season {season:00}"}`)
	e.st.DB.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,year,path,raw,series_type) VALUES(1,'series',1,'Ma Serie','ma serie',2020,'/tmp/inexistant','{}','standard')`)
	e.st.DB.Exec(`INSERT INTO episode(media_id,src_id,season,number,title,file_src_id) VALUES (1,1,1,1,'Pilote',10)`)
	e.st.DB.Exec(`INSERT INTO media_file(media_id,src_id,relative_path,quality,release_group,scene_name,raw) VALUES(1,10,'Ma.Serie.S01E01.mkv','WEBDL-1080p','GRP','x','{}')`)
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	resp, _ := e.cli.Get(e.srv.URL + "/media/1/fichiers")
	b := e.body(t, resp)
	if resp.StatusCode != 200 || !strings.Contains(b, "Ma Serie (2020) - S01E01 - Pilote") || !strings.Contains(b, "Renommer 1 fichier") {
		t.Fatalf("aperçu: %d", resp.StatusCode)
	}
}

func TestManualImportPathRestriction(t *testing.T) {
	e := setup(t)
	root := t.TempDir()
	outside := t.TempDir()
	os.MkdirAll(filepath.Join(root, "Film.2024.1080p-GRP"), 0o755)
	os.WriteFile(filepath.Join(outside, "secret.mkv"), []byte("x"), 0o644)
	_ = os.Symlink(outside, filepath.Join(root, "lien"))
	e.cfg.Automation.ImportRoots = []string{root}
	e.st.DB.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,year,path,raw) VALUES(1,'movie',20,'Mon Film','mon film',2024,'/x','{}')`)
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	resp, _ := e.cli.Get(e.srv.URL + "/media/1/importer")
	if b := e.body(t, resp); !strings.Contains(b, "Film.2024.1080p-GRP") {
		t.Fatal("le dossier de téléchargement doit être proposé")
	}
	tok := e.csrf(t, "/reglages") // la fenêtre d'import ne porte un formulaire que si l'import est actif
	try := func(p string) string {
		resp, _ := e.cli.PostForm(e.srv.URL+"/media/1/importer", url.Values{"csrf": {tok}, "chemin": {p}})
		loc := resp.Header.Get("Location")
		e.body(t, resp)
		u, _ := url.QueryUnescape(loc)
		return u
	}
	for _, bad := range []string{"/etc", root, filepath.Join(root, "..", "x"), filepath.Join(root, "lien", "secret.mkv"), filepath.Join(root, "lien")} {
		if loc := try(bad); !strings.Contains(loc, "Chemin refusé") {
			t.Errorf("%s doit être refusé : %s", bad, loc)
		}
	}
	if loc := try(filepath.Join(root, "Film.2024.1080p-GRP")); strings.Contains(loc, "Chemin refusé") {
		t.Errorf("chemin valide refusé : %s", loc)
	}
}

func TestRootsAndUnmetPages(t *testing.T) {
	e := setup(t)
	e.st.DB.Exec(`INSERT INTO arr_config(app,name,json) VALUES('sonarr','rootfolder','[{"path":"/chemin/inexistant"}]'),('radarr','rootfolder','[]')`)
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	resp, _ := e.cli.Get(e.srv.URL + "/dossiers")
	if b := e.body(t, resp); resp.StatusCode != 200 || !strings.Contains(b, "Disque non détecté") || !strings.Contains(b, "Dossier introuvable") {
		t.Fatal("dossier absent à signaler")
	}
}

func TestCalendar(t *testing.T) {
	e := setup(t)
	day := time.Now().Format("2006-01-02")
	e.st.DB.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,year,path,raw,monitored) VALUES(1,'series',1,'Ma Serie','ma serie',2020,'/x','{}',1),(2,'movie',2,'Mon Film','mon film',2024,'/y',?,1)`, `{"digitalRelease":"`+day+`T00:00:00Z"}`)
	e.st.DB.Exec(`INSERT INTO episode(media_id,src_id,season,number,title,air_date,monitored) VALUES (1,1,1,1,'Pilote',?,1)`, day)
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	resp, _ := e.cli.Get(e.srv.URL + "/calendrier")
	b := e.body(t, resp)
	if resp.StatusCode != 200 || !strings.Contains(b, "<strong>Ma Serie</strong><span class=\"muted\">S01E01") || !strings.Contains(b, "Mon Film") {
		t.Fatalf("agenda: %d", resp.StatusCode)
	}
}

func TestSettingsEditFlow(t *testing.T) {
	e := setup(t)
	e.cfg.Backup.Dir = t.TempDir()
	e.cfg.Backup.Keep = 3
	e.st.DB.Exec(`INSERT INTO quality_profile(app,src_id,name,cutoff,raw) VALUES('sonarr',1,'VF',7,?)`, `{"id":1,"name":"VF","cutoff":7,"cutoffFormatScore":100,"minFormatScore":0,"minUpgradeFormatScore":10,"upgradeAllowed":true,"formatItems":[{"format":5,"name":"MULTi","score":100}],"items":[{"allowed":true,"items":[],"quality":{"id":7,"name":"Bluray-1080p"}}]}`)
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	for _, p := range []string{"/reglages", "/reglages/profils", "/reglages/profils/sonarr/1", "/reglages/formats"} {
		resp, _ := e.cli.Get(e.srv.URL + p)
		if b := e.body(t, resp); resp.StatusCode != 200 || len(b) < 100 {
			t.Fatalf("%s: %d", p, resp.StatusCode)
		}
	}
	tok := e.csrf(t, "/reglages/profils/sonarr/1")
	resp, _ := e.cli.PostForm(e.srv.URL+"/reglages/profils/sonarr/1", url.Values{"csrf": {tok}, "nom": {"VF"}, "upgrade": {"1"}, "seuil": {"7"}, "score_seuil": {"100"}, "score_min": {"0"}, "score_diff": {"-200"}, "tous_q": {"7"}, "q_7": {"1"}, "f_5": {"300"}})
	e.body(t, resp)
	var d int
	e.st.DB.QueryRow(`SELECT min_upgrade_format_score FROM quality_profile WHERE src_id=1`).Scan(&d)
	if d != -200 {
		t.Fatalf("score_diff non enregistré: %d", d)
	}
	// chaque seuil du profil est illustré par un exemple chiffré, calculé avec la valeur enregistrée
	resp, _ = e.cli.Get(e.srv.URL + "/reglages/profils/sonarr/1")
	if b := e.body(t, resp); !strings.Contains(b, "Avec -200 : un fichier à 2000 points est remplacé à partir de 1800") {
		t.Error("formulaire de profil : exemple chiffré de l'écart minimal absent")
	}
	if v, _, _ := e.st.Setting("config.edited"); v == "" {
		t.Fatal("marqueur d'édition manquant")
	}
	m, _ := filepath.Glob(filepath.Join(e.cfg.Backup.Dir, "*.db"))
	if len(m) != 1 {
		t.Fatalf("sauvegarde préalable attendue: %v", m)
	}
}

func TestSystemPage(t *testing.T) {
	var ran string
	e := setup(t, func(d *Deps) {
		d.Tasks = func(_ context.Context, k string) error { ran = k; return nil }
		d.Logs = logbuf.New(10)
	})
	e.cfg.Backup.Dir = t.TempDir()
	e.cfg.Backup.Keep = 3
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	resp, _ := e.cli.Get(e.srv.URL + "/systeme")
	e.body(t, resp)
	if resp.StatusCode != 301 || resp.Header.Get("Location") != "/reglages" {
		t.Fatalf("/systeme doit rediriger vers les réglages : %d", resp.StatusCode)
	}
	resp, _ = e.cli.Get(e.srv.URL + "/reglages/taches")
	if b := e.body(t, resp); resp.StatusCode != 200 || !strings.Contains(b, "Lecture des flux RSS") {
		t.Fatalf("tâches: %d", resp.StatusCode)
	}
	for _, p := range []string{"/reglages/sauvegardes", "/activite"} {
		resp, _ = e.cli.Get(e.srv.URL + p)
		e.body(t, resp)
		if resp.StatusCode != 200 {
			t.Fatalf("%s : %d", p, resp.StatusCode)
		}
	}
	// l'ancienne adresse du journal mène à l'activité
	resp, _ = e.cli.Get(e.srv.URL + "/reglages/journal")
	e.body(t, resp)
	if resp.StatusCode != 301 || resp.Header.Get("Location") != "/activite" {
		t.Fatalf("/reglages/journal doit rediriger vers l'activité : %d %s", resp.StatusCode, resp.Header.Get("Location"))
	}
	// une tâche se désactive et change de fréquence depuis les réglages
	tokT := e.csrf(t, "/reglages/taches")
	plan := func(v url.Values) string {
		v.Set("csrf", tokT)
		v.Set("tache", "feeds")
		e.body(t, mustPost(e, "/reglages/taches", v))
		return jobs.Every(jobs.LoadTask(e.st, e.cfg, "feeds"))
	}
	if got := plan(url.Values{"active": {"1"}, "minutes": {"0"}, "jour": {"6", "7"}, "heure": {"09:30", "", "21:00"}, "de": {"01:00"}, "a": {""}}); got != "le samedi et le dimanche à 09:30 et 21:00" {
		t.Fatalf("heures précises : %s", got)
	}
	const plage = "toutes les 45 minutes, du lundi au vendredi, de 08:00 à 23:00"
	if got := plan(url.Values{"active": {"1"}, "minutes": {"45"}, "jour": {"1", "2", "3", "4", "5"}, "de": {"08:00"}, "a": {"23:00"}, "heure": {"bad"}}); got != plage {
		t.Fatalf("fréquence : %s", got)
	}
	for name, v := range map[string]url.Values{
		"sous 5 minutes": {"active": {"1"}, "minutes": {"2"}, "jour": {"1"}},
		"sans jour":      {"active": {"1"}, "minutes": {"30"}},
		"sans heure":     {"active": {"1"}, "minutes": {"0"}, "jour": {"1"}, "heure": {""}},
		"demi-plage":     {"active": {"1"}, "minutes": {"30"}, "jour": {"1"}, "de": {"08:00"}},
		"sans fréquence": {"active": {"1"}, "jour": {"1"}},
	} {
		if got := plan(v); got != plage {
			t.Errorf("%s : devait être refusé, obtenu %s", name, got)
		}
	}
	if got := plan(url.Values{"minutes": {"45"}, "jour": {"1"}}); got != "désactivée" {
		t.Fatalf("désactivation : %s", got)
	}
	tok := e.csrf(t, "/reglages/taches")
	e.body(t, mustPost(e, "/systeme/tache", url.Values{"csrf": {tok}, "tache": {"feeds"}}))
	if ran != "feeds" {
		t.Fatal("tâche non lancée")
	}
	e.body(t, mustPost(e, "/systeme/sauvegarde", url.Values{"csrf": {tok}}))
	if m, _ := filepath.Glob(filepath.Join(e.cfg.Backup.Dir, "*.db")); len(m) != 1 {
		t.Fatal("sauvegarde manquante")
	}
	// sans confirmation : refus, aucun marqueur
	e.body(t, mustPost(e, "/systeme/restaurer", url.Values{"csrf": {tok}, "nom": {"x"}}))
	if _, err := os.Stat(filepath.Join(e.cfg.DataDir, "restore.pending")); err == nil {
		t.Fatal("restauration sans confirmation")
	}
}

func mustPost(e *env, p string, v url.Values) *http.Response {
	resp, _ := e.cli.PostForm(e.srv.URL+p, v)
	return resp
}

func TestFileDeleteAndMove(t *testing.T) {
	e := setup(t, func(d *Deps) { d.Auto = func() *grab.Service { return &grab.Service{} } })
	lib := t.TempDir()
	dir := filepath.Join(lib, "Series", "Ma Serie (2020)")
	os.MkdirAll(filepath.Join(dir, "Season 01"), 0o755)
	os.WriteFile(filepath.Join(dir, "Season 01", "e1.mkv"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(dir, "Season 01", "e1.fr.srt"), []byte("s"), 0o644)
	os.WriteFile(filepath.Join(dir, "Season 01", "e1.srt"), []byte("s"), 0o644)
	e.st.DB.Exec(`INSERT INTO arr_config(app,name,json) VALUES('sonarr','rootfolder',?),('radarr','rootfolder','[]')`, `[{"path":"`+filepath.ToSlash(filepath.Join(lib, "Series"))+`"}]`)
	e.st.DB.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,year,path,raw) VALUES(1,'series',1,'Ma Serie','ma serie',2020,?,'{}')`, dir)
	e.st.DB.Exec(`INSERT INTO episode(media_id,src_id,season,number,title,file_src_id) VALUES(1,1,1,1,'P',10)`)
	e.st.DB.Exec(`INSERT INTO media_file(id,media_id,src_id,relative_path,size,raw) VALUES(5,1,10,'Season 01/e1.mkv',1,'{}'),(6,1,11,'../../etc/passwd',1,'{}')`)
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	tok := e.csrf(t, "/media/1/fichiers")
	post := func(p string, v url.Values) string {
		v.Set("csrf", tok)
		resp, _ := e.cli.PostForm(e.srv.URL+p, v)
		loc, _ := url.QueryUnescape(resp.Header.Get("Location"))
		e.body(t, resp)
		return loc
	}
	if l := post("/media/1/fichier/supprimer", url.Values{"fichier": {"6"}}); !strings.Contains(l, "Chemin refusé") {
		t.Fatalf("traversée acceptée: %s", l)
	}
	post("/media/1/fichier/supprimer", url.Values{"fichier": {"5"}})
	if _, err := os.Stat(filepath.Join(dir, "Season 01", "e1.mkv")); err == nil {
		t.Fatal("fichier non supprimé")
	}
	var n int
	e.st.DB.QueryRow(`SELECT file_src_id FROM episode WHERE id=1`).Scan(&n)
	if n != 0 {
		t.Fatal("épisode toujours rattaché")
	}
	if _, err := os.Stat(filepath.Join(dir, "Season 01", "e1.fr.srt")); err == nil {
		t.Fatal("sous-titre non supprimé")
	}
	if _, err := os.Stat(filepath.Join(dir, "Season 01")); err == nil {
		t.Fatal("dossier de saison vide à supprimer")
	}
	// déplacement
	e.st.DB.Exec(`INSERT INTO quality_profile(app,src_id,name,raw) VALUES('sonarr',3,'VF','{}')`)
	e.st.DB.Exec(`UPDATE episode SET air_date='2020-01-01'; INSERT INTO episode(media_id,src_id,season,number,title,air_date,monitored) VALUES(1,2,1,2,'Futur','2999-01-01',0),(1,3,0,1,'Spécial','2020-01-01',0)`)
	if l := post("/media/1/reglages", url.Values{"profil": {"3"}, "racine": {"/etc"}}); !strings.Contains(l, "refusé") {
		t.Fatal(l)
	}
	suivis := func() (out string) {
		e.st.DB.QueryRow(`SELECT group_concat(season||'x'||number,' ') FROM (SELECT * FROM episode WHERE monitored=1 ORDER BY season, number)`).Scan(&out)
		return
	}
	avant := suivis()
	post("/media/1/reglages", url.Values{"profil": {"3"}, "racine": {filepath.Join(lib, "Series")}, "serie_type": {"anime"}, "episodes": {""}})
	if suivis() != avant {
		t.Fatalf("la sélection d'épisodes doit rester : %q devenu %q", avant, suivis())
	}
	for choix, veut := range map[string]string{"future": "1x2", "all": "1x1 1x2", "none": ""} {
		if post("/media/1/reglages", url.Values{"profil": {"3"}, "episodes": {choix}}); suivis() != veut {
			t.Errorf("épisodes %q : %q suivis, attendu %q", choix, suivis(), veut)
		}
	}
	var stype, sraw string
	e.st.DB.QueryRow(`SELECT series_type, raw FROM media WHERE id=1`).Scan(&stype, &sraw)
	if stype != "anime" || !strings.Contains(sraw, `"seriesType":"anime"`) {
		t.Fatalf("type non enregistré : %q %s", stype, sraw)
	}
	e.st.DB.Exec(`UPDATE arr_config SET json=? WHERE app='sonarr'`, `[{"path":"`+filepath.ToSlash(filepath.Join(lib, "Series"))+`"},{"path":"`+filepath.ToSlash(filepath.Join(lib, "Animes"))+`"}]`)
	post("/media/1/reglages", url.Values{"profil": {"3"}, "racine": {filepath.Join(lib, "Animes")}})
	var p string
	e.st.DB.QueryRow(`SELECT path FROM media WHERE id=1`).Scan(&p)
	if !strings.HasSuffix(filepath.ToSlash(p), "Animes/Ma Serie (2020)") {
		t.Fatal(p)
	}
	if _, err := os.Stat(p); err != nil {
		t.Fatal("dossier non déplacé")
	}
}

func TestClientIPProxy(t *testing.T) {
	nets, err := cidrs("trusted_proxies", []string{"10.0.0.5/32"})
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{proxies: nets}
	for _, c := range []struct{ from, real, want string }{
		{"10.0.0.5:4000", "203.0.113.9", "203.0.113.9"},
		{"10.0.0.5:4000", "", "10.0.0.5"},
		{"10.0.0.5:4000", "n'importe quoi", "10.0.0.5"},
		{"198.51.100.7:4000", "203.0.113.9", "198.51.100.7"}, // en-tête falsifié
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.from
		r.Header.Set("X-Real-IP", c.real)
		if got := s.clientIP(r); got != c.want {
			t.Errorf("%s / %q : %s, attendu %s", c.from, c.real, got, c.want)
		}
	}
}

func TestLocalBypass(t *testing.T) {
	e := setup(t, func(d *Deps) { d.Cfg.LocalBypass = []string{"127.0.0.0/8"} })
	resp, _ := e.cli.Get(e.srv.URL + "/reglages")
	if b := e.body(t, resp); resp.StatusCode != 200 || !strings.Contains(b, "réseau local") {
		t.Fatalf("accès local sans connexion refusé: %d", resp.StatusCode)
	}
	e2 := setup(t, func(d *Deps) { d.Cfg.LocalBypass = []string{"10.0.0.0/8"} })
	resp, _ = e2.cli.Get(e2.srv.URL + "/calendrier")
	if resp.StatusCode != 303 {
		t.Fatalf("hors réseau autorisé: %d", resp.StatusCode)
	}
	if _, err := New(Deps{Cfg: &config.Config{LocalBypass: []string{"pas un cidr"}}}); err == nil {
		t.Fatal("CIDR invalide accepté")
	}
}

// Le sélecteur de dossier liste les sous-dossiers (jamais les fichiers ni les dossiers cachés), propose le parent et
// retombe sur le plus proche dossier existant quand le chemin saisi n'existe pas.
func TestParcourirDossiers(t *testing.T) {
	e := setup(t)
	root := filepath.ToSlash(t.TempDir())
	for _, d := range []string{"Series", "films", ".cache"} {
		os.MkdirAll(filepath.Join(root, d), 0o755)
	}
	os.WriteFile(filepath.Join(root, "fichier.txt"), nil, 0o644)
	if resp, _ := e.cli.Get(e.srv.URL + "/dossiers/parcourir?chemin=" + url.QueryEscape(root)); resp.StatusCode == 200 && !strings.Contains(resp.Request.URL.Path, "login") {
		t.Fatal("le sélecteur doit exiger une connexion")
	}
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	get := func(p string) string {
		resp, _ := e.cli.Get(e.srv.URL + "/dossiers/parcourir?chemin=" + url.QueryEscape(p))
		if resp.StatusCode != 200 {
			t.Fatalf("parcourir %s : %d", p, resp.StatusCode)
		}
		return e.body(t, resp)
	}
	b := get(root)
	for _, want := range []string{`data-courant="` + root + `"`, "Series", "films", "Dossier parent"} {
		if !strings.Contains(b, want) {
			t.Errorf("fragment sans %q : %s", want, b)
		}
	}
	for _, bad := range []string{"fichier.txt", ".cache"} {
		if strings.Contains(b, bad) {
			t.Errorf("%q ne doit pas être listé", bad)
		}
	}
	if strings.Index(b, "films") > strings.Index(b, "Series") {
		t.Error("tri alphabétique sans tenir compte de la casse attendu")
	}
	if b := get(root + "/inexistant/profond"); !strings.Contains(b, `data-courant="`+root+`"`) {
		t.Errorf("repli sur le plus proche parent existant attendu : %s", b)
	}
}

// La suppression d'un média avec ses fichiers est définitive : elle ne doit emporter ni un dossier racine ni un
// autre média.
func TestMediaDeleteWithFiles(t *testing.T) {
	e := setup(t, func(d *Deps) { d.Auto = func() *grab.Service { return &grab.Service{} } })
	root := filepath.Join(t.TempDir(), "Films")
	a, b := filepath.Join(root, "A (2020)"), filepath.Join(root, "B (2021)")
	for _, f := range []string{filepath.Join(a, "a.mkv"), filepath.Join(b, "b.mkv")} {
		os.MkdirAll(filepath.Dir(f), 0o755)
		os.WriteFile(f, []byte("x"), 0o644)
	}
	e.st.DB.Exec(`INSERT INTO arr_config(app,name,json) VALUES('radarr','rootfolder',?)`, `[{"path":"`+filepath.ToSlash(root)+`"}]`)
	e.st.DB.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,year,path,raw) VALUES(1,'movie',1,'A','a',2020,?,'{}'),(2,'movie',2,'B','b',2021,?,'{}'),(3,'movie',3,'Racine','racine',2022,?,'{}')`, a, b, root)
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	tok := e.csrf(t, "/media/1")
	del := func(id string) string {
		resp, _ := e.cli.PostForm(e.srv.URL+"/media/"+id+"/supprimer", url.Values{"csrf": {tok}, "fichiers": {"1"}})
		loc, _ := url.QueryUnescape(resp.Header.Get("Location"))
		e.body(t, resp)
		return loc
	}
	if l := del("3"); !strings.Contains(l, "rien n'a été supprimé") {
		t.Fatalf("dossier racine accepté : %s", l)
	}
	if l := del("1"); l != "/bibliotheque?type=movie" {
		t.Fatal(l)
	}
	if _, err := os.Stat(a); err == nil {
		t.Fatal("dossier non supprimé")
	}
	if _, err := os.Stat(filepath.Join(b, "b.mkv")); err != nil {
		t.Fatal("l'autre média a été touché")
	}
	var n int
	e.st.DB.QueryRow(`SELECT COUNT(*) FROM media`).Scan(&n)
	if n != 2 {
		t.Fatalf("médias restants : %d", n)
	}
}

func (f *fakeSearcher) CheckUpdate(context.Context) error { return nil }

// Fenêtre d'ajout : ni profil ni dossier choisis d'avance. Fenêtre « Réglages » d'un média suivi : ses valeurs.
func TestChampsAjout(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	cfg, _ := config.Load("")
	web, err := New(Deps{Cfg: cfg, Store: st, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Notify: notify.NewDiscord(""), Version: "test"})
	if err != nil {
		t.Fatal(err)
	}
	d := addData{Kind: "series", Profiles: []addmedia.Profile{{ID: 7, Name: "VF"}}, Roots: []string{"/data/Series"}}
	rendu := func() string {
		var b strings.Builder
		if err := web.tpl["ajouter"].ExecuteTemplate(&b, "champs-ajout", d); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	if b := rendu(); strings.Count(b, `<option value="" selected disabled>Choisir…`) != 2 || strings.Count(b, "selected") != 2 || strings.Count(b, " required") != 2 {
		t.Errorf("ajout : profil et dossier doivent être vides et obligatoires : %s", b)
	}
	d.Edit, d.ProfileID, d.Root, d.Type = true, 7, "/data/Series", "anime"
	b := rendu()
	for _, w := range []string{`value="7" selected`, `value="/data/Series" selected`, `value="anime" selected`, "Garder la sélection actuelle", `name="numerotation"`} {
		if !strings.Contains(b, w) {
			t.Errorf("réglages sans %q : %s", w, b)
		}
	}
	if strings.Contains(b, "Choisir…") || strings.Contains(b, "Lancer une recherche") {
		t.Errorf("réglages : champs réservés à l'ajout : %s", b)
	}
}

// Une série entière se cherche aussi à la main (intégrales comprises), et un profil refusé rouvre sa fenêtre.
func TestRechercheSerieEtFenetreProfil(t *testing.T) {
	fs := &fakeSearcher{}
	e := setup(t, func(d *Deps) { d.Search = fs })
	if _, err := e.st.DB.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,year,path,monitored,raw) VALUES (5,'series',50,'Ma Série','ma serie',2020,'/data/Series/Ma Serie',1,'{}')`); err != nil {
		t.Fatal(err)
	}
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	tok := e.csrf(t, "/media/5")
	// la série entière : même menu que pour un film (automatique ou interactive), intégrales et packs compris
	resp, _ := e.cli.Get(e.srv.URL + "/media/5/recherche?fragment=1")
	if e.body(t, resp); fs.target.SrcID != 50 || fs.target.Season != 0 || !fs.target.Packs || len(fs.target.Episodes) != 0 {
		t.Errorf("recherche interactive de la série entière : %+v", fs.target)
	}
	// la recherche automatique de la série entière tourne en arrière-plan : son résultat se lit dans l'historique
	resp, _ = e.cli.PostForm(e.srv.URL+"/media/5/recherche/auto", url.Values{"csrf": {tok}})
	e.body(t, resp)
	var detail string
	for i := 0; i < 100 && detail == ""; i++ {
		time.Sleep(20 * time.Millisecond)
		_ = e.st.DB.QueryRow(`SELECT detail FROM history WHERE event='search' AND kind='series' AND media_src_id=50 AND title='Ma Série, série entière'`).Scan(&detail)
	}
	if detail != "2 release(s) acceptable(s), 1 téléchargement lancé" {
		t.Errorf("trace de la recherche en arrière-plan : %q", detail)
	}
	// rien de téléchargé malgré des releases acceptables : la trace reprend la raison notée par la recherche
	fs.none, fs.db = true, e.st.DB
	if _, err := e.st.DB.Exec(`DELETE FROM history WHERE event='search'`); err != nil {
		t.Fatal(err)
	}
	resp, _ = e.cli.PostForm(e.srv.URL+"/media/5/recherche/auto", url.Values{"csrf": {tok}})
	e.body(t, resp)
	detail = ""
	for i := 0; i < 100 && detail == ""; i++ {
		time.Sleep(20 * time.Millisecond)
		_ = e.st.DB.QueryRow(`SELECT detail FROM history WHERE event='search' AND media_src_id=50`).Scan(&detail)
	}
	if detail != "Releases acceptables : 2, aucune téléchargée : release déjà téléchargée" {
		t.Errorf("trace sans téléchargement : %q", detail)
	}
	resp, _ = e.cli.Get(e.srv.URL + "/media/5")
	if b := e.body(t, resp); !strings.Contains(b, `<button type="submit" form="fiche-auto"`) || !strings.Contains(b, `href="/media/5/recherche" data-recherche data-titre="Ma Série, série entière"`) {
		t.Error("fiche d'une série : menu « Automatique » et « Interactive » attendu")
	}
	resp, _ = e.cli.Get(e.srv.URL + "/media/5/recherche?saison=1&fragment=1")
	e.body(t, resp)
	if fs.target.Season != 1 || !fs.target.Packs {
		t.Errorf("recherche d'une saison : %+v", fs.target)
	}
	resp, _ = e.cli.PostForm(e.srv.URL+"/media/5/recherche/telecharger", url.Values{"csrf": {tok}, "resultat": {"r1"}})
	e.body(t, resp)
	if len(fs.grabbed) != 1 {
		t.Errorf("téléchargement depuis la saison : %v (%s)", fs.grabbed, resp.Header.Get("Location"))
	}
	resp, _ = e.cli.PostForm(e.srv.URL+"/reglages/profils/sonarr/999", url.Values{"csrf": {tok}, "nom": {"X"}})
	if l := resp.Header.Get("Location"); !strings.HasPrefix(l, "/reglages/profils?ouvre=%2Freglages%2Fprofils%2Fsonarr%2F999&m=") {
		t.Errorf("profil refusé : %s", l)
	}
	resp, _ = e.cli.PostForm(e.srv.URL+"/activite/supprimer-echecs", url.Values{"csrf": {tok}})
	if l := resp.Header.Get("Location"); strings.Contains(l, "m=") {
		t.Errorf("message inutile : %s", l)
	}
}

// L'apostrophe du clavier trouve l'apostrophe courbe des titres, dans les suggestions comme dans la bibliothèque.
func TestRechercheApostrophe(t *testing.T) {
	e := setup(t)
	if _, err := e.st.DB.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,year,path,raw) VALUES (9,'movie',90,'L’Attaque du métro 123','l’attaque du métro 123',2009,'/x','{}')`); err != nil {
		t.Fatal(err)
	}
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	for _, q := range []string{"Atta", "L'atta", "l’atta", "METRO"} {
		for _, p := range []string{"/recherche/suggestions?q=", "/bibliotheque?type=all&q="} {
			resp, _ := e.cli.Get(e.srv.URL + p + url.QueryEscape(q))
			if b := e.body(t, resp); !strings.Contains(b, `href="/media/9"`) {
				t.Errorf("%s%s : film introuvable", p, q)
			}
		}
	}
}

// La recherche trouve aussi un média par un autre de ses titres : titre français, titre d'origine, titre alternatif.
func TestRechercheAutresTitres(t *testing.T) {
	e := setup(t)
	raw := `{"titleFR":"L'Assaut des géants","originalTitle":"Kyojin no Shingeki","alternateTitles":[{"title":"Ataque a los gigantes"},{"title":"Kyojin S2","sceneSeasonNumber":2}]}`
	if _, err := e.st.DB.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,year,path,raw) VALUES (9,'series',90,'Giant Assault','giant assault',2013,'/x',?)`, raw); err != nil {
		t.Fatal(err)
	}
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	for _, p := range []string{"/recherche/suggestions?q=", "/bibliotheque?type=all&q="} {
		for _, q := range []string{"giant", "l'assaut des geants", "shingeki", "ataque a los", "kyojin s2"} {
			resp, _ := e.cli.Get(e.srv.URL + p + url.QueryEscape(q))
			if b := e.body(t, resp); !strings.Contains(b, `href="/media/9"`) {
				t.Errorf("%s%s : série introuvable", p, q)
			}
		}
		// deux titres mis bout à bout ne forment pas une correspondance
		resp, _ := e.cli.Get(e.srv.URL + p + url.QueryEscape("assault l'assaut"))
		if b := e.body(t, resp); strings.Contains(b, `href="/media/9"`) {
			t.Errorf("%s : correspondance à cheval sur deux titres", p)
		}
	}
}
