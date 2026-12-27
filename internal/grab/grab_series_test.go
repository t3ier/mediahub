package grab

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mediahub/internal/decide"
	"mediahub/internal/observe"
	"mediahub/internal/qbit"
	"mediahub/internal/torrent"
)

const namingJSON = `{"colonReplacementFormat":4,"multiEpisodeStyle":5,"replaceIllegalCharacters":false,
"standardEpisodeFormat":"{Series TitleYear} - S{season:00}E{episode:00} - {Episode CleanTitle:90} {[Quality Full]}{-Release Group}",
"animeEpisodeFormat":"","seasonFolderFormat":"Season {season:00}","specialsFolderFormat":"Specials"}`

func seriesEnv(t *testing.T) (*env, string) {
	e := newEnv(t, 1)
	e.svc.Categories["series"] = "mh-series"
	dir := filepath.Join(e.root, "Series", "Ma Serie (2020) {tmdb-5}")
	db := e.st.DB
	must := func(_ any, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,year,path,monitored,series_type,raw) VALUES(2,'series',20,'Ma Serie','ma serie',2020,?,1,'standard','{}')`, dir))
	for n := 1; n <= 3; n++ {
		must(db.Exec(`INSERT INTO episode(media_id,src_id,season,number,title,monitored) VALUES(2,?,1,?,?,1)`, 100+n, n, "Titre "+string(rune('A'+n-1))))
	}
	must(db.Exec(`INSERT INTO arr_config(app,name,json) VALUES('sonarr','config_naming',?)`, namingJSON))
	return e, dir
}

func (e *env) seriesCand(path, title string, season int, eps []int) observe.Candidate {
	c := e.cand(path, "public", 100, 5, 3, "")
	c.Item.Title = title
	c.Result = &decide.Result{Kind: "series", MediaID: 20, Season: season, Episodes: eps, Quality: "WEBDL-1080p", QualityID: 5, Score: 100}
	return c
}

func TestSeriesPackLifecycle(t *testing.T) {
	e, dir := seriesEnv(t)
	c := e.seriesCand("/a.torrent", "Ma.Serie.S01.1080p.WEB-DL-GRP", 1, []int{1, 2, 3})
	if n, errs := e.svc.Process(context.Background(), []observe.Candidate{c}, e.now); n != 1 || len(errs) != 0 {
		t.Fatalf("grab n=%d %v", n, errs)
	}
	if e.count(`SELECT COUNT(*) FROM download WHERE kind='series' AND season=1 AND episodes='[1,2,3]' AND category='mh-series'`) != 1 {
		t.Fatal("téléchargement de série mal enregistré")
	}
	// un épisode isolé déjà couvert par le pack en cours : écarté
	e2 := e.seriesCand("/b.torrent", "Ma.Serie.S01E02.1080p.WEB-DL-OTHER", 1, []int{2})
	if n, _ := e.svc.Process(context.Background(), []observe.Candidate{e2}, e.now); n != 0 {
		t.Fatal("un épisode couvert par un pack en cours ne doit pas être retéléchargé")
	}

	hash, _ := torrent.InfoHash([]byte(torrentA))
	dl := filepath.Join(e.root, "downloads", "Ma.Serie.S01.1080p.WEB-DL-GRP")
	for _, n := range []string{"01", "02", "03", "04"} {
		os.MkdirAll(dl, 0o755)
		os.WriteFile(filepath.Join(dl, "Ma.Serie.S01E"+n+".1080p.WEB-DL-GRP.mkv"), []byte(strings.Repeat("v", 5000)+n), 0o644)
	}
	e.q.list["mh-series"] = []qbit.Torrent{{Hash: hash, Category: "mh-series", ContentPath: dl, State: "stalledUP", Progress: 1}}
	e.now = e.now.Add(time.Minute)
	if err := e.svc.Track(context.Background(), e.now); err != nil {
		t.Fatal(err)
	}
	var state string
	_ = e.st.DB.QueryRow(`SELECT state FROM download WHERE kind='series'`).Scan(&state)
	if state != "imported" {
		var d string
		_ = e.st.DB.QueryRow(`SELECT detail FROM download WHERE kind='series'`).Scan(&d)
		t.Fatalf("état = %s (%s)", state, d)
	}
	for i, title := range []string{"Titre A", "Titre B", "Titre C"} {
		p := filepath.Join(dir, "Season 01", "Ma Serie (2020) - S01E0"+string(rune('1'+i))+" - "+title+" [WEBDL-1080p]-GRP.mkv")
		if _, err := os.Stat(p); err != nil {
			t.Errorf("fichier attendu absent : %s", filepath.Base(p))
		}
	}
	if n := e.count(`SELECT COUNT(*) FROM media_file WHERE media_id=2`); n != 3 {
		t.Errorf("media_file = %d lignes", n)
	}
	if n := e.count(`SELECT COUNT(*) FROM episode WHERE media_id=2 AND file_src_id<>0`); n != 3 {
		t.Errorf("épisodes rattachés = %d", n)
	}
	if n := e.count(`SELECT COUNT(*) FROM media WHERE id=2 AND size_on_disk>0`); n != 1 {
		t.Error("taille sur disque non mise à jour")
	}
	// l'épisode 4 (inconnu) n'est pas importé
	matches, _ := filepath.Glob(filepath.Join(dir, "Season 01", "*S01E04*"))
	if len(matches) != 0 {
		t.Error("l'épisode hors liste ne doit pas être importé")
	}
}

// Remplacer un seul épisode d'un fichier double garde le fichier pour l'autre ; remplacer le dernier le supprime.
func TestSeriesUpgradeKeepsSharedFile(t *testing.T) {
	e, dir := seriesEnv(t)
	old := filepath.Join(dir, "Season 01", "double.mkv")
	os.MkdirAll(filepath.Dir(old), 0o755)
	os.WriteFile(old, []byte("double"), 0o644)
	upgrade := func(torrentPath, data string, ep int, name string) {
		t.Helper()
		c := e.seriesCand(torrentPath, name, 1, []int{ep})
		if n, errs := e.svc.Process(context.Background(), []observe.Candidate{c}, e.now); n != 1 {
			t.Fatalf("grab n=%d %v", n, errs)
		}
		hash, _ := torrent.InfoHash([]byte(data))
		dl := filepath.Join(e.root, "downloads", name)
		os.MkdirAll(dl, 0o755)
		os.WriteFile(filepath.Join(dl, name+".mkv"), []byte(strings.Repeat("v", 5000)), 0o644)
		e.q.list["mh-series"] = []qbit.Torrent{{Hash: hash, Category: "mh-series", ContentPath: dl, State: "stalledUP", Progress: 1}}
		e.now = e.now.Add(time.Minute)
		if err := e.svc.Track(context.Background(), e.now); err != nil {
			t.Fatal(err)
		}
	}
	e.st.DB.Exec(`INSERT INTO media_file(media_id,src_id,relative_path,size,raw) VALUES(2,10,'Season 01/double.mkv',6,'{}')`)
	e.st.DB.Exec(`UPDATE episode SET file_src_id=10 WHERE media_id=2 AND number IN (1,2)`)

	upgrade("/a.torrent", torrentA, 1, "Ma.Serie.S01E01.1080p.WEB-DL-GRP")
	if _, err := os.Stat(old); err != nil {
		t.Fatal("le fichier porte encore l'épisode 2 : il doit rester")
	}
	if e.count(`SELECT COUNT(*) FROM episode WHERE media_id=2 AND number=2 AND file_src_id=10`) != 1 || e.count(`SELECT COUNT(*) FROM media_file WHERE media_id=2`) != 2 {
		t.Fatal("l'épisode 2 doit rester rattaché à son fichier")
	}
	upgrade("/b.torrent", torrentB, 2, "Ma.Serie.S01E02.1080p.WEB-DL-GRP")
	if _, err := os.Stat(old); err == nil {
		t.Fatal("plus aucun épisode sur ce fichier : il doit être supprimé")
	}
	if e.count(`SELECT COUNT(*) FROM media_file WHERE media_id=2`) != 2 || e.count(`SELECT COUNT(*) FROM media_file WHERE media_id=2 AND src_id=10`) != 0 {
		t.Fatal("lignes de fichier inattendues")
	}
}

func TestSeriesQuarantineLeavesLibraryUntouched(t *testing.T) {
	e, dir := seriesEnv(t)
	c := e.seriesCand("/a.torrent", "Ma.Serie.S01E01.1080p.WEB-DL-GRP", 1, []int{1})
	if n, _ := e.svc.Process(context.Background(), []observe.Candidate{c}, e.now); n != 1 {
		t.Fatal("grab attendu")
	}
	hash, _ := torrent.InfoHash([]byte(torrentA))
	dl := filepath.Join(e.root, "downloads", "x")
	os.MkdirAll(dl, 0o755)
	os.WriteFile(filepath.Join(dl, "video.mkv"), []byte(strings.Repeat("v", 5000)), 0o644)
	e.q.list["mh-series"] = []qbit.Torrent{{Hash: hash, Category: "mh-series", ContentPath: dl, State: "stalledUP", Progress: 1}}
	if err := e.svc.Track(context.Background(), e.now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	var state string
	_ = e.st.DB.QueryRow(`SELECT state FROM download WHERE kind='series'`).Scan(&state)
	if state != "quarantine" {
		t.Fatalf("état = %s", state)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Fatal("la bibliothèque ne doit pas être touchée")
	}
}

func TestManualGrab(t *testing.T) {
	e2 := newEnv(t, 1)
	c2 := e2.cand("/a.torrent", "public", 100, 5, 3, "")
	// release bloquée : l'envoi manuel passe quand même
	e2.st.DB.Exec(`INSERT INTO blocklist(kind,media_src_id,indexer,title,info_hash,reason,created_at) VALUES('movie',10,'public',?, '', 'test','x')`, c2.Item.Title)
	if err := e2.svc.ManualGrab(context.Background(), c2, e2.now); err != nil {
		t.Fatal(err)
	}
	if e2.count(`SELECT COUNT(*) FROM download WHERE state='grabbed'`) != 1 || len(e2.q.added) != 1 {
		t.Fatal("téléchargement attendu")
	}
	if err := e2.svc.ManualGrab(context.Background(), c2, e2.now); err == nil {
		t.Fatal("un doublon doit être signalé")
	}
	e2.svc.Mode = ModeDryRun
	if err := e2.svc.ManualGrab(context.Background(), c2, e2.now); err == nil {
		t.Fatal("hors mode live : refusé")
	}
}

func TestManualImportMovie(t *testing.T) {
	e := newEnv(t, 1)
	dl := filepath.Join(e.root, "downloads", "Film.2024.1080p.WEB-GRP")
	os.MkdirAll(dl, 0o755)
	os.WriteFile(filepath.Join(dl, "Film.2024.1080p.WEB-GRP.mkv"), []byte(strings.Repeat("v", 5000)), 0o644)
	state, detail, err := e.svc.ManualImport(context.Background(), "movie", 10, dl, e.now)
	if err != nil || state != "imported" {
		t.Fatalf("%s %s %v", state, detail, err)
	}
	dest := filepath.Join(e.root, "Films", "Film (2024) {tmdb-1}", "Film.2024.1080p.WEB-GRP.mkv")
	if _, err := os.Stat(dest); err != nil {
		t.Fatal("fichier importé attendu")
	}
	// rejouer : idempotent, pas d'écrasement
	if state, _, _ := e.svc.ManualImport(context.Background(), "movie", 10, dl, e.now); state != "imported" {
		t.Fatalf("rejeu: %s", state)
	}
	e.svc.ImportMode = ModeDryRun
	if _, _, err := e.svc.ManualImport(context.Background(), "movie", 10, dl, e.now); err == nil {
		t.Fatal("hors mode live : refusé")
	}
}

func TestManualImportSeriesAllSeasons(t *testing.T) {
	e, dir := seriesEnv(t)
	dl := filepath.Join(e.root, "downloads", "Ma.Serie.S01.1080p.WEB-DL-GRP")
	os.MkdirAll(dl, 0o755)
	for _, n := range []string{"01", "02"} {
		os.WriteFile(filepath.Join(dl, "Ma.Serie.S01E"+n+".1080p.WEB-DL-GRP.mkv"), []byte(strings.Repeat("v", 5000)+n), 0o644)
	}
	state, detail, err := e.svc.ManualImport(context.Background(), "series", 20, dl, e.now)
	if err != nil || state != "imported" {
		t.Fatalf("%s %s %v", state, detail, err)
	}
	if m, _ := filepath.Glob(filepath.Join(dir, "Season 01", "*.mkv")); len(m) != 2 {
		t.Fatalf("fichiers: %v", m)
	}
}

func TestEpisodeMonitoringRules(t *testing.T) {
	e, _ := seriesEnv(t)
	c1 := e.seriesCand("/a.torrent", "Ma.Serie.S01E01.1080p.WEB-DL-GRP", 1, []int{1})
	pack := e.seriesCand("/b.torrent", "Ma.Serie.S01.1080p.WEB-DL-GRP", 1, nil)
	if w := e.svc.eligible(c1); w != "" {
		t.Fatalf("épisode surveillé refusé: %s", w)
	}
	if w := e.svc.eligible(pack); w != "" {
		t.Fatalf("pack entièrement surveillé refusé: %s", w)
	}
	e.st.DB.Exec(`UPDATE episode SET monitored=0 WHERE number=2`)
	if w := e.svc.eligible(pack); w == "" {
		t.Fatal("pack partiellement surveillé accepté")
	}
	e.st.DB.Exec(`UPDATE episode SET monitored=0 WHERE number=1`)
	if w := e.svc.eligible(c1); w == "" {
		t.Fatal("épisode non surveillé accepté")
	}
}

// Une release relancée après son remplacement ne doit pas rester en quarantaine : le meilleur fichier est déjà là.
func TestSeriesDuplicateClosesCleanly(t *testing.T) {
	e, _ := seriesEnv(t)
	hash, _ := torrent.InfoHash([]byte(torrentA))
	run := func(name, content string) string {
		dl := filepath.Join(e.root, "downloads", name)
		os.MkdirAll(dl, 0o755)
		os.WriteFile(filepath.Join(dl, "Ma.Serie.S01E01.1080p.WEB-DL-GRP.mkv"), []byte(content), 0o644)
		e.q.list["mh-series"] = []qbit.Torrent{{Hash: hash, Category: "mh-series", ContentPath: dl, State: "stalledUP", Progress: 1}}
		if err := e.svc.Track(context.Background(), e.now.Add(time.Minute)); err != nil {
			t.Fatal(err)
		}
		var state string
		_ = e.st.DB.QueryRow(`SELECT state FROM download WHERE kind='series'`).Scan(&state)
		return state
	}
	if n, _ := e.svc.Process(context.Background(), []observe.Candidate{e.seriesCand("/a.torrent", "Ma.Serie.S01E01.1080p.WEB-DL-GRP", 1, []int{1})}, e.now); n != 1 {
		t.Fatal("grab attendu")
	}
	if s := run("un", strings.Repeat("v", 5000)); s != "imported" {
		t.Fatalf("premier import : %s", s)
	}
	e.st.DB.Exec(`UPDATE download SET state='downloading' WHERE kind='series'`)
	if s := run("deux", strings.Repeat("w", 6000)); s != "imported" {
		t.Fatalf("doublon : %s", s)
	}
	if n := e.count(`SELECT COUNT(*) FROM history WHERE event='duplicate_skipped'`); n != 1 {
		t.Fatalf("doublon non journalisé (%d)", n)
	}
	if n := e.count(`SELECT COUNT(*) FROM media_file WHERE media_id=2`); n != 1 {
		t.Fatalf("media_file = %d", n)
	}
}

// Un fichier en trop met le pack en quarantaine ; « Importer les épisodes reconnus » importe les autres.
func TestSeriesQuarantineSkipUnknown(t *testing.T) {
	e, dir := seriesEnv(t)
	c := e.seriesCand("/a.torrent", "Ma.Serie.S01E01.1080p.WEB-DL-GRP", 1, []int{1})
	if n, _ := e.svc.Process(context.Background(), []observe.Candidate{c}, e.now); n != 1 {
		t.Fatal("grab attendu")
	}
	hash, _ := torrent.InfoHash([]byte(torrentA))
	dl := filepath.Join(e.root, "downloads", "x")
	os.MkdirAll(dl, 0o755)
	os.WriteFile(filepath.Join(dl, "Ma.Serie.S01E01.1080p.WEB-DL-GRP.mkv"), []byte(strings.Repeat("v", 5000)), 0o644)
	os.WriteFile(filepath.Join(dl, "Bonus - Hero Too [32178578].mkv"), []byte(strings.Repeat("w", 5000)), 0o644)
	e.q.list["mh-series"] = []qbit.Torrent{{Hash: hash, Category: "mh-series", ContentPath: dl, State: "stalledUP", Progress: 1}}
	if err := e.svc.Track(context.Background(), e.now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if e.count(`SELECT COUNT(*) FROM download WHERE state='quarantine'`) != 1 {
		t.Fatal("quarantaine attendue")
	}
	if _, err := e.st.DB.Exec(`INSERT INTO setting(key,value) SELECT 'skip-unknown:'||id, '1' FROM download; UPDATE download SET state='completed'`); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Track(context.Background(), e.now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if e.count(`SELECT COUNT(*) FROM download WHERE state='imported'`) != 1 {
		t.Fatal("import attendu")
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatal("épisode non importé")
	}
}

// Un échec sans indexeur ni empreinte connus est quand même bloqué avec ceux du téléchargement : il ne repart pas en boucle.
func TestFailedImportIsBlocklistedWithItsHash(t *testing.T) {
	e, _ := seriesEnv(t)
	c := e.seriesCand("/a.torrent", "Ma.Serie.S01E01.1080p.WEB-DL-GRP", 1, []int{1})
	if n, _ := e.svc.Process(context.Background(), []observe.Candidate{c}, e.now); n != 1 {
		t.Fatal("grab attendu")
	}
	var id int
	_ = e.st.DB.QueryRow(`SELECT id FROM download`).Scan(&id)
	e.svc.fail(e.now, id, "series", 20, c.Item.Title, "", "", "aucune vidéo exploitable dans le téléchargement")
	if e.count(`SELECT COUNT(*) FROM blocklist WHERE indexer<>'' AND info_hash<>''`) != 1 {
		t.Fatal("blocage sans indexeur ou sans empreinte")
	}
	if n, _ := e.svc.Process(context.Background(), []observe.Candidate{c}, e.now.Add(time.Minute)); n != 0 {
		t.Fatal("la release bloquée ne doit pas repartir")
	}
}
