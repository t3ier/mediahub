package cfgedit

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mediahub/internal/store"
)

const prof = `{"id":1,"name":"VF","cutoff":7,"cutoffFormatScore":100,"minFormatScore":0,"minUpgradeFormatScore":10,"upgradeAllowed":true,
 "formatItems":[{"format":5,"name":"MULTi","score":100}],
 "items":[{"allowed":true,"items":[],"quality":{"id":3,"name":"WEBDL-1080p"}},{"allowed":true,"items":[],"quality":{"id":7,"name":"Bluray-1080p"}},{"allowed":false,"id":1003,"items":[{"allowed":false,"items":[],"quality":{"id":9,"name":"x"}}]}]}`
const form = `{"id":5,"name":"MULTi","includeCustomFormatWhenRenaming":false,"specifications":[{"name":"m","implementation":"ReleaseTitleSpecification","negate":false,"required":false,"fields":[{"name":"value","type":"textbox","value":"(?i)multi"}]}]}`

func env(t *testing.T) *sql.DB {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	db := st.DB
	db.Exec(`INSERT INTO quality_profile(app,src_id,name,cutoff,raw) VALUES('sonarr',1,'VF',7,?)`, prof)
	db.Exec(`INSERT INTO custom_format(app,src_id,name,raw) VALUES('sonarr',5,'MULTi',?)`, form)
	db.Exec(`INSERT INTO arr_config(app,name,json) VALUES('sonarr','qualitydefinition','[{"quality":{"id":3,"name":"WEBDL-1080p"},"title":"WEBDL-1080p","minSize":2,"maxSize":100,"preferredSize":95}]')`)
	return db
}

func TestProfileEdit(t *testing.T) {
	db := env(t)
	u := ProfileUpdate{Name: "VF 2", UpgradeAllowed: true, Cutoff: 7, CutoffScore: 500, MinScore: 0, MinUpgrade: -200,
		Allowed: map[int]bool{3: false, 7: true, 1003: true}, Scores: map[int]int{5: 250}}
	if err := SaveProfile(db, "sonarr", 1, u); err != nil {
		t.Fatal(err)
	}
	var raw string
	var min int
	db.QueryRow(`SELECT raw, min_upgrade_format_score FROM quality_profile WHERE src_id=1`).Scan(&raw, &min)
	if min != -200 || !strings.Contains(raw, `"score":250`) || !strings.Contains(raw, `"name":"VF 2"`) {
		t.Fatal(raw)
	}
	bad := u
	bad.Cutoff = 3 // qualité désactivée
	if SaveProfile(db, "sonarr", 1, bad) == nil {
		t.Fatal("seuil non autorisé accepté")
	}
	none := u
	none.Allowed = map[int]bool{3: false, 7: false, 1003: false}
	if SaveProfile(db, "sonarr", 1, none) == nil {
		t.Fatal("aucune qualité autorisée acceptée")
	}
	id, err := CloneProfile(db, "sonarr", 1, "Copie")
	if err != nil || id != 2 {
		t.Fatal(id, err)
	}
	if _, err := CloneProfile(db, "sonarr", 1, "Copie"); err == nil {
		t.Fatal("nom dupliqué")
	}
	db.Exec(`INSERT INTO media(kind,src_id,title,sort_title,path,raw,quality_profile_id) VALUES('series',1,'a','a','/x','{}',2)`)
	if DeleteProfile(db, "sonarr", 2) == nil {
		t.Fatal("profil utilisé supprimé")
	}
	db.Exec(`DELETE FROM media`)
	if err := DeleteProfile(db, "sonarr", 2); err != nil {
		t.Fatal(err)
	}
}

func TestFormatEdit(t *testing.T) {
	db := env(t)
	if err := SaveFormat(db, "sonarr", 5, FormatUpdate{Name: "MULTI", Specs: []SpecUpdate{{Value: "(?i)(multi"}}}); err == nil {
		t.Fatal("regex invalide acceptée")
	}
	if err := SaveFormat(db, "sonarr", 5, FormatUpdate{Name: "MULTI", IncludeRename: true, Specs: []SpecUpdate{{Value: "(?i)multi|vff", Negate: false}}, NewRegex: "(?i)truefrench"}); err != nil {
		t.Fatal(err)
	}
	var praw string
	db.QueryRow(`SELECT raw FROM quality_profile WHERE src_id=1`).Scan(&praw)
	if !strings.Contains(praw, `"name":"MULTI"`) {
		t.Fatal("nom non synchronisé dans le profil")
	}
	id, err := CloneFormat(db, "sonarr", 5, "Copie")
	if err != nil {
		t.Fatal(err)
	}
	db.QueryRow(`SELECT raw FROM quality_profile WHERE src_id=1`).Scan(&praw)
	if !strings.Contains(praw, `"name":"Copie"`) {
		t.Fatal("score 0 non ajouté au profil")
	}
	if err := DeleteFormat(db, "sonarr", id); err != nil {
		t.Fatal(err)
	}
	db.QueryRow(`SELECT raw FROM quality_profile WHERE src_id=1`).Scan(&praw)
	if strings.Contains(praw, `"name":"Copie"`) {
		t.Fatal("format supprimé encore dans le profil")
	}
	if SaveFormat(db, "sonarr", 5, FormatUpdate{Name: "MULTI", Specs: []SpecUpdate{{Delete: true}, {Delete: true}}}) == nil {
		t.Fatal("format sans condition accepté")
	}
}

func TestNaming(t *testing.T) {
	db := env(t)
	db.Exec(`INSERT INTO arr_config(app,name,json) VALUES('sonarr','config_naming','{"colonReplacementFormat":4,"multiEpisodeStyle":5,"standardEpisodeFormat":"{Series Title} - S{season:00}E{episode:00}","seasonFolderFormat":"Season {season:00}"}')`)
	if err := SaveNaming(db, map[string]string{"standardEpisodeFormat": "{Series Title} - {season}x{episode:00} - {Episode Title}"}); err != nil {
		t.Fatal(err)
	}
	if err := SaveNaming(db, map[string]string{"standardEpisodeFormat": " "}); err == nil {
		t.Fatal("format vide accepté")
	}
	if p, err := Preview(`{"standardEpisodeFormat":"{Series Title} - S{season:00}E{episode:00}","seasonFolderFormat":"Season {season:00}"}`); err != nil || !strings.Contains(p, "S01E02") {
		t.Fatal(p, err)
	}
}

func TestSaveIndexer(t *testing.T) {
	db := env(t)
	idx := `[{"name":"Nyaa","implementation":"Nyaa","enableRss":true,"enableAutomaticSearch":true,"enableInteractiveSearch":true,"priority":3,"fields":[{"name":"baseUrl","value":"https://nyaa.si/"}]},
	 {"name":"T","implementation":"Torznab","enableRss":true,"priority":2,"fields":[{"name":"baseUrl","value":"http://x/"},{"name":"apiKey","value":"SECRET"},{"name":"categories","value":[2000]}]}]`
	db.Exec(`INSERT INTO arr_config(app,name,json) VALUES('sonarr','indexer',?),('radarr','indexer',?)`, idx, idx)
	if err := SaveIndexer(db, "T", IndexerUpdate{RSS: false, Auto: true, Priority: 1, BaseURL: "http://y/", APIPath: "/api", Categories: "2000, 5000", SeedMinutes: 60, MinSeeders: 2}); err != nil {
		t.Fatal(err)
	}
	for _, app := range []string{"sonarr", "radarr"} {
		var j string
		db.QueryRow(`SELECT json FROM arr_config WHERE app=? AND name='indexer'`, app).Scan(&j)
		if !strings.Contains(j, `"http://y/"`) || !strings.Contains(j, "5000") || !strings.Contains(j, "SECRET") || !strings.Contains(j, `"seedCriteria.seedTime","value":60`) {
			t.Fatal(app, j)
		}
	}
	if SaveIndexer(db, "T", IndexerUpdate{Priority: 1, Categories: "abc"}) == nil || SaveIndexer(db, "T", IndexerUpdate{Priority: 99}) == nil || SaveIndexer(db, "T", IndexerUpdate{Priority: 1, Bonus: 5001}) == nil ||
		SaveIndexer(db, "T", IndexerUpdate{Priority: 1, BaseURL: "ftp://x"}) == nil || SaveIndexer(db, "absent", IndexerUpdate{Priority: 1}) == nil {
		t.Fatal("entrée invalide acceptée")
	}
	// clé propre à un indexeur en direct, catégorie et filtre de Nyaa
	if err := SaveIndexer(db, "T", IndexerUpdate{Priority: 1, APIKey: " NOUVELLE "}); err != nil {
		t.Fatal(err)
	}
	if err := SaveIndexer(db, "Nyaa", IndexerUpdate{Priority: 3, NyaaCat: "1_2", NyaaFilter: "2"}); err != nil {
		t.Fatal(err)
	}
	var cfg string
	db.QueryRow(`SELECT json FROM arr_config WHERE app='sonarr' AND name='indexer'`).Scan(&cfg)
	if !strings.Contains(cfg, `"value":"NOUVELLE"`) || strings.Contains(cfg, "SECRET") || !strings.Contains(cfg, `\u0026cats=1_2\u0026filter=2`) && !strings.Contains(cfg, `&cats=1_2&filter=2`) {
		t.Fatal(cfg)
	}
	if SaveIndexer(db, "Nyaa", IndexerUpdate{Priority: 3, NyaaCat: "1_2&x=1", NyaaFilter: "2"}) == nil || SaveIndexer(db, "Nyaa", IndexerUpdate{Priority: 3, NyaaCat: "1_2", NyaaFilter: "9"}) == nil {
		t.Fatal("paramètres Nyaa invalides acceptés")
	}
	// renommage : refusé si le nom est pris, sinon la configuration et les statistiques suivent
	if _, err := db.Exec(`INSERT INTO indexer_stat(indexer, day, requests, errors, items, last_error) VALUES('T','2026-01-01',1,0,0,'')`); err != nil {
		t.Fatal(err)
	}
	if SaveIndexer(db, "T", IndexerUpdate{NewName: "nyaa", Priority: 1}) == nil {
		t.Fatal("renommage vers un nom déjà pris accepté")
	}
	if _, err := db.Exec(`INSERT INTO download(kind,media_src_id,title,indexer,info_hash,category,state,grabbed_at) VALUES('movie',1,'x','T','h','c','imported','x')`); err != nil {
		t.Fatal(err)
	}
	if err := SaveIndexer(db, "T", IndexerUpdate{NewName: " Torz ", Priority: 1}); err != nil {
		t.Fatal(err)
	}
	if n := 0; db.QueryRow(`SELECT COUNT(*) FROM download WHERE indexer='Torz'`).Scan(&n) != nil || n != 1 {
		t.Fatal("un fichier doit garder son indexeur, donc son bonus, quand celui-ci est renommé")
	}
	var j string
	var n int
	db.QueryRow(`SELECT json FROM arr_config WHERE app='radarr' AND name='indexer'`).Scan(&j)
	db.QueryRow(`SELECT COUNT(*) FROM indexer_stat WHERE indexer='Torz'`).Scan(&n)
	if !strings.Contains(j, `"name":"Torz"`) || strings.Contains(j, `"name":"T"`) || n != 1 {
		t.Fatal("renommage incomplet", j, n)
	}
}

func TestRootFolders(t *testing.T) {
	db := env(t)
	if _, err := AddRoot(db, "/data/Series/"); err != nil {
		t.Fatal(err)
	}
	if _, err := AddRoot(db, "/data/Series"); err == nil {
		t.Fatal("un dossier racine en double doit être refusé")
	}
	for _, bad := range []string{"", "relatif", "/", "/data/../etc"} {
		if _, err := AddRoot(db, bad); err == nil {
			t.Errorf("chemin %q accepté", bad)
		}
	}
	if _, err := db.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,path,root_folder,raw) VALUES(1,'series',1,'Dark','dark','/data/Series/Dark','/data/Series','{}')`); err != nil {
		t.Fatal(err)
	}
	if n := RootUsage(db, "/data/Series"); n != 1 {
		t.Fatalf("usage : %d", n)
	}
	if err := DeleteRoot(db, "/data/Series"); err == nil {
		t.Fatal("un dossier racine utilisé ne doit pas être retiré")
	}
	if _, n, err := UpdateRoot(db, "/data/Series", "/mnt/Series"); err != nil || n != 1 {
		t.Fatalf("modification : %v (%d média)", err, n)
	}
	var p string
	db.QueryRow(`SELECT path FROM media WHERE id=1`).Scan(&p)
	if p != "/mnt/Series/Dark" {
		t.Fatalf("le média doit suivre le nouveau chemin : %s", p)
	}
	if _, err := AddRoot(db, "/data/Vide"); err != nil {
		t.Fatal(err)
	}
	if err := DeleteRoot(db, "/data/Vide"); err != nil {
		t.Fatal(err)
	}
	if err := DeleteRoot(db, "/data/Vide"); err == nil {
		t.Fatal("retirer un dossier inconnu doit échouer")
	}
}

func TestAddIndexerAndMovieNaming(t *testing.T) {
	db := env(t)
	n := IndexerNew{Name: "Nouveau", Impl: "Torznab", IndexerUpdate: IndexerUpdate{RSS: true, Auto: true, Priority: 20, BaseURL: "http://prowlarr:9696/2/", Categories: "5030, 5040", SeedMinutes: 40320, MinSeeders: 2}}
	if err := AddIndexer(db, n); err != nil {
		t.Fatal(err)
	}
	if err := AddIndexer(db, n); err == nil {
		t.Fatal("un indexeur du même nom doit être refusé")
	}
	if err := AddIndexer(db, IndexerNew{Name: "X", Impl: "Inconnu", IndexerUpdate: IndexerUpdate{BaseURL: "http://x"}}); err == nil {
		t.Fatal("type inconnu accepté")
	}
	for _, app := range []string{"sonarr", "radarr"} {
		var raw string
		db.QueryRow(`SELECT json FROM arr_config WHERE app=? AND name='indexer'`, app).Scan(&raw)
		if !strings.Contains(raw, `"Nouveau"`) || !strings.Contains(raw, "40320") {
			t.Fatalf("%s : indexeur absent ou incomplet : %s", app, raw)
		}
	}
	if err := SaveMovieNaming(db, true, "{Movie Title} ({Release Year}) {Quality Full}"); err != nil {
		t.Fatal(err)
	}
	if err := SaveMovieNaming(db, true, "  "); err == nil {
		t.Fatal("un format vide doit être refusé")
	}
	var raw string
	db.QueryRow(`SELECT json FROM arr_config WHERE app='radarr' AND name='config_naming'`).Scan(&raw)
	if !strings.Contains(raw, "{Movie Title} ({Release Year}) {Quality Full}") {
		t.Fatalf("nommage des films non enregistré : %s", raw)
	}
}

// Mise en commun sur une copie de la base réelle (chemin dans MH_BASE) : aucun score de profil ne doit changer.
func TestMergeFormatsOnRealCopy(t *testing.T) {
	src := os.Getenv("MH_BASE")
	if src == "" {
		t.Skip()
	}
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "c.db")
	os.WriteFile(p, b, 0o600)
	st, err := store.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	scores := func() map[string]int {
		out := map[string]int{}
		rows, _ := st.DB.Query(`SELECT app, name, raw FROM quality_profile`)
		defer rows.Close()
		for rows.Next() {
			var app, name, raw string
			var o obj
			rows.Scan(&app, &name, &raw)
			json.Unmarshal([]byte(raw), &o)
			fi, _ := o["formatItems"].([]any)
			for _, x := range fi {
				m := x.(obj)
				if sc := int(num(m["score"])); sc != 0 {
					out[app+"/"+name+"/"+strings.NewReplacer(" (séries)", "", " (films)", "").Replace(fmt.Sprint(m["name"]))] = sc
				}
			}
		}
		return out
	}
	before := scores()
	rep, err := MergeFormats(st.DB)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("identiques %d, copiés %d %v, dédoublés %v", rep.Same, len(rep.Copied), rep.Copied, rep.Renamed)
	after := scores()
	if len(before) != len(after) {
		t.Fatalf("scores non nuls : %d avant, %d après", len(before), len(after))
	}
	for k, v := range before {
		if after[k] != v {
			t.Errorf("%s : %d devenu %d", k, v, after[k])
		}
	}
	var ns, nr int
	st.DB.QueryRow(`SELECT COUNT(*) FROM custom_format WHERE app='sonarr'`).Scan(&ns)
	st.DB.QueryRow(`SELECT COUNT(*) FROM custom_format WHERE app='radarr'`).Scan(&nr)
	t.Logf("formats : %d séries, %d films", ns, nr)
	rep2, err := MergeFormats(st.DB)
	if err != nil || len(rep2.Copied)+len(rep2.Renamed) != 0 || rep2.Same != ns || ns != nr {
		t.Fatalf("la mise en commun doit être stable : %+v %v", rep2, err)
	}
}

func TestCommonFormats(t *testing.T) {
	db := env(t)
	src := func(v int) string {
		return fmt.Sprintf(`{"name":"s","implementation":"SourceSpecification","negate":false,"required":true,"fields":[{"name":"value","type":"select","value":%d}]}`, v)
	}
	re := func(v string) string {
		return fmt.Sprintf(`{"name":"g","implementation":"ReleaseGroupSpecification","negate":false,"required":false,"fields":[{"name":"value","type":"textbox","value":%q}]}`, v)
	}
	ins := func(app string, id int, name string, specs ...string) {
		raw := fmt.Sprintf(`{"id":%d,"name":%q,"includeCustomFormatWhenRenaming":false,"specifications":[%s]}`, id, name, strings.Join(specs, ","))
		if _, err := db.Exec(`INSERT INTO custom_format(app,src_id,name,raw) VALUES(?,?,?,?)`, app, id, name, raw); err != nil {
			t.Fatal(err)
		}
	}
	db.Exec(`INSERT INTO quality_profile(app,src_id,name,cutoff,raw) VALUES('radarr',8,'Films',7,?)`, strings.Replace(prof, `"format":5,"name":"MULTi"`, `"format":20,"name":"WEB"`, 1))
	ins("sonarr", 10, "WEB", src(3), src(7))                                                                            // séries : WEB-DL, remux
	ins("radarr", 20, "WEB", src(7), strings.Replace(src(5), "SourceSpecification", "QualityModifierSpecification", 1)) // films : même chose, codes de Radarr
	ins("sonarr", 11, "Groupes", re("^(A)$"))
	ins("radarr", 21, "Groupes", re("^(A|B)$")) // contenu différent
	ins("radarr", 22, "CAM", src(1))            // sans équivalent pour les séries
	rep, err := MergeFormats(db)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Same != 1 || len(rep.Renamed) != 1 || rep.Renamed[0] != "Groupes" {
		t.Fatalf("rapport inattendu : %+v", rep)
	}
	names := func(app string) string {
		rows, _ := db.Query(`SELECT name FROM custom_format WHERE app=? ORDER BY name`, app)
		defer rows.Close()
		var l []string
		for rows.Next() {
			var n string
			rows.Scan(&n)
			l = append(l, n)
		}
		return strings.Join(l, "|")
	}
	if s, r := names("sonarr"), names("radarr"); s != r || s != "CAM|Groupes (films)|Groupes (séries)|MULTi|WEB" {
		t.Fatalf("listes non alignées :\n%s\n%s", s, r)
	}
	// le score existant suit le format renommé ; les copies arrivent à 0
	var praw string
	db.QueryRow(`SELECT raw FROM quality_profile WHERE app='radarr'`).Scan(&praw)
	if !strings.Contains(praw, `"name":"WEB","score":100`) || !strings.Contains(praw, `"name":"Groupes (séries)","score":0`) {
		t.Fatalf("scores du profil films : %s", praw)
	}
	// une condition sans équivalent ne correspond jamais côté séries et revient intacte côté films
	var cam string
	db.QueryRow(`SELECT raw FROM custom_format WHERE app='sonarr' AND name='CAM'`).Scan(&cam)
	if !strings.Contains(cam, `(?!)`) {
		t.Fatalf("copie séries de CAM : %s", cam)
	}
	var sid int
	db.QueryRow(`SELECT src_id FROM custom_format WHERE app='sonarr' AND name='CAM'`).Scan(&sid)
	if err := SaveFormat(db, "sonarr", sid, FormatUpdate{Name: "CAM bis", Specs: []SpecUpdate{{Required: true}}}); err != nil {
		t.Fatal(err)
	}
	db.QueryRow(`SELECT raw FROM custom_format WHERE app='radarr' AND name='CAM bis'`).Scan(&cam)
	if !strings.Contains(cam, `"SourceSpecification"`) || strings.Contains(cam, "(?!)") || !strings.Contains(cam, `"value":1`) {
		t.Fatalf("la copie films doit garder sa condition d'origine : %s", cam)
	}
	// une modification faite d'un côté est traduite de l'autre
	var wid int
	db.QueryRow(`SELECT src_id FROM custom_format WHERE app='sonarr' AND name='WEB'`).Scan(&wid)
	if err := SaveFormat(db, "sonarr", wid, FormatUpdate{Name: "WEB", IncludeRename: true, Specs: []SpecUpdate{{Required: true}, {Delete: true}}, NewRegex: `\bMULTi\b`}); err != nil {
		t.Fatal(err)
	}
	var web string
	db.QueryRow(`SELECT raw FROM custom_format WHERE app='radarr' AND name='WEB'`).Scan(&web)
	if !strings.Contains(web, `"value":7`) || strings.Contains(web, "QualityModifierSpecification") || !strings.Contains(web, "MULTi") || !strings.Contains(web, `"includeCustomFormatWhenRenaming":true`) {
		t.Fatalf("copie films de WEB : %s", web)
	}
	// créer vaut pour les deux, avec un nom libre et une condition
	if _, err := CreateFormat(db, "Neuf", `\bNEUF\b`); err != nil || names("sonarr") != names("radarr") || !strings.Contains(names("radarr"), "Neuf") {
		t.Fatalf("création : %v", err)
	}
	for _, x := range [][2]string{{"Neuf", "a"}, {" ", "a"}, {"Vide", " "}, {"Faux", "("}} {
		if _, err := CreateFormat(db, x[0], x[1]); err == nil {
			t.Errorf("format %q accepté", x)
		}
	}
	if names("sonarr") != names("radarr") || strings.Contains(names("sonarr"), "Faux") {
		t.Fatal("un format refusé ne doit exister nulle part")
	}
	// dupliquer et supprimer valent pour les deux
	nid, err := CloneFormat(db, "sonarr", wid, "WEB 2")
	if err != nil {
		t.Fatal(err)
	}
	if names("sonarr") != names("radarr") || !strings.Contains(names("radarr"), "WEB 2") {
		t.Fatal("la copie doit exister des deux côtés")
	}
	if err := DeleteFormat(db, "sonarr", nid); err != nil {
		t.Fatal(err)
	}
	if names("sonarr") != names("radarr") || strings.Contains(names("radarr"), "WEB 2") {
		t.Fatal("la suppression doit valoir des deux côtés")
	}
	if rep, _ := MergeFormats(db); len(rep.Copied)+len(rep.Renamed) != 0 {
		t.Fatalf("la mise en commun doit rester stable après des modifications : %+v", rep)
	}
}

// « Renommer les épisodes » s'enregistre.
func TestRenameEpisodes(t *testing.T) {
	db := env(t)
	db.Exec(`INSERT INTO arr_config(app,name,json) VALUES('sonarr','config_naming','{"colonReplacementFormat":4,"multiEpisodeStyle":5,"standardEpisodeFormat":"{Series Title} - S{season:00}E{episode:00}","seasonFolderFormat":"Season {season:00}"}')`)
	for _, v := range []string{"0", "1"} {
		if err := SaveNaming(db, map[string]string{"renameEpisodes": v}); err != nil {
			t.Fatal(err)
		}
		var raw string
		db.QueryRow(`SELECT json FROM arr_config WHERE app='sonarr' AND name='config_naming'`).Scan(&raw)
		if want := `"renameEpisodes":` + map[string]string{"0": "false", "1": "true"}[v]; !strings.Contains(raw, want) {
			t.Fatalf("attendu %s dans %s", want, raw)
		}
	}
}

const qualitesSeries = `[{"quality":{"id":3,"name":"WEBDL-1080p","source":"web","resolution":1080}},{"quality":{"id":7,"name":"Bluray-1080p","source":"bluray","resolution":1080}},{"quality":{"id":13,"name":"Bluray-480p","source":"bluray","resolution":480}},{"quality":{"id":20,"name":"Bluray-1080p Remux","source":"blurayRaw","resolution":1080}}]`
const qualitesFilms = `[{"quality":{"id":25,"name":"CAM","source":"cam","resolution":0}},{"quality":{"id":20,"name":"Bluray-480p","source":"bluray","resolution":480}},{"quality":{"id":3,"name":"WEBDL-1080p","source":"webdl","resolution":1080}},{"quality":{"id":7,"name":"Bluray-1080p","source":"bluray","resolution":1080}},{"quality":{"id":30,"name":"Remux-1080p","source":"bluray","resolution":1080}}]`

// qualites : « nom » ou « nom+ » (acceptée), dans l'ordre, puis le seuil et les points non nuls.
func resume(t *testing.T, db *sql.DB, app, name string) string {
	t.Helper()
	var raw string
	var o obj
	if err := db.QueryRow(`SELECT raw FROM quality_profile WHERE app=? AND name=?`, app, name).Scan(&raw); err != nil {
		t.Fatalf("%s/%s : %v", app, name, err)
	}
	json.Unmarshal([]byte(raw), &o)
	var out []string
	for _, x := range o["items"].([]any) {
		it := x.(obj)
		n := "groupe"
		if q, ok := it["quality"].(obj); ok {
			n = commonQuality(fmt.Sprint(q["name"]))
		}
		if it["allowed"] == true {
			out = append(out, n)
		}
		if ItemID(it) == int(num(o["cutoff"])) {
			out = append(out, "<seuil "+n+">")
		}
	}
	for _, x := range o["formatItems"].([]any) {
		if m := x.(obj); num(m["score"]) != 0 {
			out = append(out, fmt.Sprint(m["name"], "=", m["score"]))
		}
	}
	return strings.Join(out, " ")
}

func TestCommonProfiles(t *testing.T) {
	db := env(t)
	const series = `{"id":1,"name":"VF","cutoff":20,"upgradeAllowed":true,"mhFloor":5,"formatItems":[{"format":5,"name":"MULTi","score":100}],"items":[{"allowed":false,"items":[],"quality":{"id":13,"name":"Bluray-480p"}},{"allowed":true,"items":[],"quality":{"id":3,"name":"WEBDL-1080p"}},{"allowed":true,"items":[],"quality":{"id":20,"name":"Bluray-1080p Remux"}}]}`
	db.Exec(`UPDATE quality_profile SET cutoff=20, raw=?`, series)
	if c, r, err := MergeProfiles(db); err != nil || len(c)+len(r) != 0 {
		t.Fatalf("qualités des films inconnues : rien à faire, obtenu %v %v %v", c, r, err)
	}
	db.Exec(`UPDATE arr_config SET json=? WHERE app='sonarr' AND name='qualitydefinition'`, qualitesSeries)
	db.Exec(`INSERT INTO arr_config(app,name,json) VALUES('radarr','qualitydefinition',?)`, qualitesFilms)
	db.Exec(`INSERT INTO quality_profile(app,src_id,name,cutoff,raw) VALUES('radarr',8,'Films',25,'{"id":8,"name":"Films","cutoff":25,"upgradeAllowed":true,"items":[{"allowed":true,"items":[],"quality":{"id":7,"name":"Bluray-1080p"}},{"allowed":true,"items":[],"quality":{"id":25,"name":"CAM"}}],"formatItems":[]}')`)
	if _, err := MergeFormats(db); err != nil {
		t.Fatal(err)
	}
	avant := resume(t, db, "sonarr", "VF")
	copied, renamed, err := MergeProfiles(db)
	if err != nil || len(copied) != 2 || len(renamed) != 0 {
		t.Fatalf("%v %v %v", copied, renamed, err)
	}
	if got := resume(t, db, "sonarr", "VF"); got != avant {
		t.Fatalf("le profil d'origine a changé :\n%s\n%s", avant, got)
	}
	if got := resume(t, db, "radarr", "VF"); got != "webdl-1080p remux-1080p <seuil remux-1080p> MULTi=100" {
		t.Fatalf("copie films : %s", got)
	}
	if got := resume(t, db, "sonarr", "Films"); got != "bluray-1080p <seuil bluray-1080p>" {
		t.Fatalf("copie séries, seuil sans équivalent : %s", got)
	}
	if c, r, err := MergeProfiles(db); err != nil || len(c)+len(r) != 0 {
		t.Fatalf("relance : %v %v %v", c, r, err)
	}

	// modifier la copie films change aussi celle des séries
	id := ProfileTwin(db, "sonarr", 1)
	u := ProfileUpdate{Name: "VF bis", UpgradeAllowed: true, Cutoff: 30, Allowed: map[int]bool{25: true, 20: true, 3: false, 7: false, 30: true}, Scores: map[int]int{}}
	var fid int
	db.QueryRow(`SELECT src_id FROM custom_format WHERE app='radarr' AND name='MULTi'`).Scan(&fid)
	u.Scores[fid] = 40
	if err := SaveProfile(db, "radarr", id, u); err != nil {
		t.Fatal(err)
	}
	if got := resume(t, db, "sonarr", "VF bis"); got != "bluray-480p remux-1080p <seuil remux-1080p> MULTi=40" {
		t.Fatalf("report côté séries : %s", got)
	}
	u.Name = "Films"
	if SaveProfile(db, "radarr", id, u) == nil {
		t.Fatal("nom déjà pris accepté")
	}
	// dupliquer et supprimer valent des deux côtés ; un profil utilisé par l'autre type ne se supprime pas
	nid, err := CloneProfile(db, "radarr", id, "Copie")
	if err != nil {
		t.Fatal(err)
	}
	twin := ProfileTwin(db, "radarr", nid)
	if twin == 0 {
		t.Fatal("copie absente côté séries")
	}
	db.Exec(`INSERT INTO media(kind,src_id,title,sort_title,path,raw,quality_profile_id) VALUES('series',1,'a','a','/x','{}',?)`, twin)
	if n := ProfileUsers(db, "radarr", nid); n != 1 || DeleteProfile(db, "radarr", nid) == nil {
		t.Fatalf("profil utilisé par une série supprimé (%d)", n)
	}
	db.Exec(`DELETE FROM media`)
	if err := DeleteProfile(db, "radarr", nid); err != nil {
		t.Fatal(err)
	}
	var n int
	db.QueryRow(`SELECT COUNT(*) FROM quality_profile WHERE name='Copie'`).Scan(&n)
	if n != 0 {
		t.Fatal("copie restante")
	}
	// même nom, sans lien : les deux sont gardés
	db.Exec(`INSERT INTO quality_profile(app,src_id,name,raw) VALUES('sonarr',50,'X',?),('radarr',51,'X',?)`, strings.Replace(series, `"VF"`, `"X"`, 1), strings.Replace(series, `"VF"`, `"X"`, 1))
	if _, r, err := MergeProfiles(db); err != nil || len(r) != 1 {
		t.Fatalf("homonymes : %v %v", r, err)
	}
	for _, app := range apps {
		resume(t, db, app, "X (séries)")
		resume(t, db, app, "X (films)")
	}
}

// Sur une copie de la vraie base (MH_BASE) : les profils en place ne changent pas, chaque copie accepte les mêmes qualités.
func TestMergeProfilesOnRealCopy(t *testing.T) {
	src := os.Getenv("MH_BASE")
	if src == "" {
		t.Skip()
	}
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "c.db")
	os.WriteFile(p, b, 0o600)
	st, err := store.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := MergeFormats(st.DB); err != nil {
		t.Fatal(err)
	}
	avant := map[string]string{}
	for _, app := range apps {
		l, _ := loadProfiles(st.DB, app)
		for n := range l {
			avant[app+"/"+n] = resume(t, st.DB, app, n)
		}
	}
	copied, renamed, err := MergeProfiles(st.DB)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("copiés %v, dédoublés %v", copied, renamed)
	for k, v := range avant {
		app, n, _ := strings.Cut(k, "/")
		if got := resume(t, st.DB, app, n); got != v {
			t.Errorf("%s a changé", k)
		}
		if got := resume(t, st.DB, otherApp(app), n); got != v {
			t.Logf("%s, copie différente :\n%s\n%s", k, v, got)
		}
	}
	if c, r, err := MergeProfiles(st.DB); err != nil || len(c)+len(r) != 0 {
		t.Fatalf("relance : %v %v %v", c, r, err)
	}
}
