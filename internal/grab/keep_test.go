package grab

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mediahub/internal/mediainfo"
	"mediahub/internal/notify"
	"mediahub/internal/observe"
	"mediahub/internal/qbit"
	"mediahub/internal/torrent"
)

// keepEnv : une saison de trois épisodes dont les fichiers en place ont ces scores (0 : pas de fichier).
func keepEnv(t *testing.T, scores ...int) (*env, func(n int) string) {
	e, dir := seriesEnv(t)
	os.MkdirAll(filepath.Join(dir, "Season 01"), 0o755)
	file := func(n int) string { return filepath.Join(dir, "Season 01", fmt.Sprintf("ancien S01E%02d.mkv", n)) }
	for i, sc := range scores {
		n := i + 1
		if sc == 0 {
			continue
		}
		os.WriteFile(file(n), []byte("ancien"), 0o644)
		if _, err := e.st.DB.Exec(`INSERT INTO media_file(media_id,src_id,relative_path,size,quality,custom_format_score,raw) VALUES(2,?,?,10,'WEBDL-1080p',?,'{"quality":{"quality":{"id":5}},"customFormats":[]}')`,
			9000+n, fmt.Sprintf("Season 01/ancien S01E%02d.mkv", n), sc); err != nil {
			t.Fatal(err)
		}
		if _, err := e.st.DB.Exec(`UPDATE episode SET file_src_id=? WHERE media_id=2 AND number=?`, 9000+n, n); err != nil {
			t.Fatal(err)
		}
	}
	return e, file
}

// arrive termine le téléchargement avec ces fichiers et passe l'import ; rend l'état et le détail.
func (e *env) arrive(title string, names ...string) (state, detail string) {
	e.t.Helper()
	dl := filepath.Join(e.root, "downloads", title)
	os.MkdirAll(dl, 0o755)
	for _, n := range names {
		os.WriteFile(filepath.Join(dl, n), []byte(strings.Repeat("v", 5000)+n), 0o644)
	}
	hash, _ := torrent.InfoHash([]byte(torrentA))
	e.q.list["mh-series"] = []qbit.Torrent{{Hash: hash, Category: "mh-series", ContentPath: dl, State: "stalledUP", Progress: 1}}
	e.now = e.now.Add(time.Minute)
	if err := e.svc.Track(context.Background(), e.now); err != nil {
		e.t.Fatal(err)
	}
	_ = e.st.DB.QueryRow(`SELECT state, detail FROM download ORDER BY id DESC LIMIT 1`).Scan(&state, &detail)
	return
}

func there(p string) bool { _, err := os.Stat(p); return err == nil }

const packTitle = "Ma.Serie.S01.1080p.WEB-DL-PACK"

func names(eps ...string) (out []string) {
	for _, e := range eps {
		out = append(out, "Ma.Serie.S01"+e+".1080p.WEB-DL-PACK.mkv")
	}
	return
}

// Pack choisi à la main pour un épisode manquant, ou release qui énumère ses épisodes : seuls le manquant et le moins
// bon sont importés.
func TestImportEpisodeParEpisode(t *testing.T) {
	for _, eps := range [][]int{nil, {1, 2, 3}} {
		e, file := keepEnv(t, 500, 100, 0)
		if err := e.svc.ManualGrab(context.Background(), scored(e.seriesCand("/a.torrent", packTitle, 1, eps), 300), e.now); err != nil {
			t.Fatal(err)
		}
		state, detail := e.arrive(packTitle, names("E01", "E02", "E03")...)
		if state != "imported" || !strings.Contains(detail, "2 fichier(s)") || !strings.Contains(detail, "1 épisode(s) laissé(s)") {
			t.Errorf("%v : %s (%s)", eps, state, detail)
		}
		if !there(file(1)) || there(file(2)) {
			t.Errorf("%v : l'épisode mieux noté doit rester, l'autre être remplacé", eps)
		}
	}
}

// Pack importé en partie : l'épisode laissé de côté (fichier en place mieux noté) se force ensuite depuis « Résoudre ».
func TestImportPartielPuisForce(t *testing.T) {
	e, file := keepEnv(t, 500, 100, 0)
	if err := e.svc.ManualGrab(context.Background(), scored(e.seriesCand("/a.torrent", packTitle, 1, nil), 300), e.now); err != nil {
		t.Fatal(err)
	}
	if state, detail := e.arrive(packTitle, names("E01", "E02", "E03")...); state != "imported" || !strings.Contains(detail, "1 épisode(s) laissé(s)") || !there(file(1)) {
		t.Fatalf("%s (%s)", state, detail)
	}
	var id int
	_ = e.st.DB.QueryRow(`SELECT id FROM download`).Scan(&id)
	if err := e.svc.SetManual(id, map[string]string{names("E01")[0]: "S01E01"}); err != nil {
		t.Fatal(err)
	}
	e.st.DB.Exec(`UPDATE download SET state='completed', detail=''`)
	state, detail := e.arrive(packTitle)
	if state != "imported" || there(file(1)) {
		t.Fatalf("épisode forcé : %s (%s), ancien fichier encore là : %v", state, detail, there(file(1)))
	}
	// les deux épisodes importés au premier passage sont toujours rattachés à un fichier
	if n := e.count(`SELECT COUNT(*) FROM episode WHERE media_id=2 AND season=1 AND number IN (1,2,3) AND file_src_id<>0`); n != 3 {
		t.Fatalf("épisodes avec fichier : %d sur 3", n)
	}
}

// Rien de meilleur : un choix manuel attend une décision, puis « Résoudre » l'impose ; un pack automatique sort seul.
func TestImportScorePlusBas(t *testing.T) {
	e, file := keepEnv(t, 500, 500, 500)
	// profil qui tolère une baisse : elle ne vaut pas pour un choix manuel
	e.svc.Prefer = func(a, b observe.Candidate) (bool, bool) { return true, true }
	if err := e.svc.ManualGrab(context.Background(), scored(e.seriesCand("/a.torrent", packTitle, 1, nil), 300), e.now); err != nil {
		t.Fatal(err)
	}
	if state, detail := e.arrive(packTitle, names("E01", "E02", "E03")...); state != "quarantine" || !there(file(1)) {
		t.Fatalf("%s (%s)", state, detail)
	}
	var id int
	_ = e.st.DB.QueryRow(`SELECT id FROM download`).Scan(&id)
	if err := e.svc.SetManual(id, map[string]string{names("E02")[0]: "S01E02"}); err != nil {
		t.Fatal(err)
	}
	e.st.DB.Exec(`UPDATE download SET state='completed'`)
	if state, detail := e.arrive(packTitle); state != "imported" || !there(file(1)) || there(file(2)) || !there(file(3)) {
		t.Fatalf("choix imposé : %s (%s)", state, detail)
	}

	e, file = keepEnv(t, 500, 500, 0)
	e.st.DB.Exec(`UPDATE episode SET air_date='2020-01-01'`)
	if n, errs := e.svc.Process(context.Background(), []observe.Candidate{scored(e.seriesCand("/a.torrent", packTitle, 1, nil), 300)}, e.now); n != 1 {
		t.Fatal(n, errs)
	}
	e.st.DB.Exec(`UPDATE episode SET file_src_id=9002 WHERE number=3`)
	if state, _ := e.arrive(packTitle, names("E01", "E02", "E03")...); state != "imported" || !there(file(1)) || e.count(`SELECT COUNT(*) FROM media_file WHERE media_id=2 AND src_id<0`) != 0 {
		t.Fatalf("pack automatique : %s", state)
	}
}

// Saison plus longue chez TMDB que dans la release (Solo Leveling : 25 épisodes, pack « S01 » de 12) : les épisodes du pack
// sont déjà en place, ceux qui manquent n'y sont pas. Il n'y a rien à résoudre, donc ni quarantaine ni notification.
func TestPackSaisonPlusCourteDejaEnPlace(t *testing.T) {
	e, file := keepEnv(t, 500, 500, 0)
	var recus []notify.Message
	e.svc.Emit = func(m notify.Message) { recus = append(recus, m) }
	e.st.DB.Exec(`UPDATE episode SET air_date='2020-01-01'`)
	if n, errs := e.svc.Process(context.Background(), []observe.Candidate{scored(e.seriesCand("/a.torrent", packTitle, 1, nil), 300)}, e.now); n != 1 {
		t.Fatal(n, errs)
	}
	recus = nil
	state, detail := e.arrive(packTitle, names("E01", "E02")...)
	if state != "imported" || !strings.Contains(detail, "déjà en place") || !there(file(1)) || !there(file(2)) {
		t.Fatalf("%s (%s)", state, detail)
	}
	for _, m := range recus {
		if m.Event == "manual_interaction" {
			t.Errorf("intervention demandée pour rien : %+v", m)
		}
	}

	// un pack qui ne contient vraiment aucun épisode visé attend toujours une décision
	e, _ = keepEnv(t, 500, 500, 0)
	e.st.DB.Exec(`UPDATE episode SET air_date='2020-01-01'`)
	e.svc.Process(context.Background(), []observe.Candidate{scored(e.seriesCand("/a.torrent", packTitle, 1, nil), 300)}, e.now)
	if state, detail := e.arrive(packTitle, "Ma.Serie.S04E01.1080p.WEB-DL-PACK.mkv"); state != "quarantine" {
		t.Errorf("pack étranger : %s (%s)", state, detail)
	}
}

// Un fichier double ne prend pas la place d'un épisode mieux noté.
func TestImportFichierDouble(t *testing.T) {
	e, file := keepEnv(t, 100, 500, 0)
	if err := e.svc.ManualGrab(context.Background(), scored(e.seriesCand("/a.torrent", packTitle, 1, nil), 300), e.now); err != nil {
		t.Fatal(err)
	}
	e.arrive(packTitle, names("E01E02", "E03")...)
	if !there(file(1)) || !there(file(2)) || e.count(`SELECT COUNT(*) FROM episode WHERE file_src_id<0`) != 1 {
		t.Error("seul l'épisode 3 doit être importé")
	}
}

// Faux MULTi : ses pistes réelles valent moins que le fichier en place, qui n'est pas touché.
func TestImportPistesReelles(t *testing.T) {
	e, file := keepEnv(t, 200, 200, 200)
	e.st.DB.Exec(`INSERT INTO custom_format(app,src_id,name,raw) VALUES('sonarr',7,'MULTi','{}'),('sonarr',9,'VF seule (sans VO)','{}')`)
	if _, err := e.st.DB.Exec(`INSERT INTO quality_profile(app,src_id,name,raw) VALUES('sonarr',1,'P','{"id":1,"items":[{"allowed":true,"quality":{"id":5}}],"formatItems":[{"format":7,"score":300},{"format":9,"score":50}]}')`); err != nil {
		t.Fatal(err)
	}
	e.st.DB.Exec(`UPDATE media SET quality_profile_id=1 WHERE id=2`)
	e.svc.Probe = func(string, string) (*mediainfo.Info, error) { return &mediainfo.Info{AudioLanguages: "fre"}, nil }
	c := scored(e.seriesCand("/a.torrent", packTitle, 1, nil), 300)
	c.Result.Formats = []int{7}
	if err := e.svc.ManualGrab(context.Background(), c, e.now); err != nil {
		t.Fatal(err)
	}
	if state, detail := e.arrive(packTitle, names("E01", "E02", "E03")...); state != "quarantine" || !there(file(1)) {
		t.Fatalf("%s (%s)", state, detail)
	}
	if e.count(`SELECT score FROM download`) != 50 {
		t.Error("« Résoudre » doit montrer le score réel")
	}
}

// REPACK de même score pour un épisode visé : il passe.
func TestImportRepack(t *testing.T) {
	e, file := keepEnv(t, 300)
	c := scored(e.seriesCand("/a.torrent", "Ma.Serie.S01E01.REPACK.1080p.WEB-DL-PACK", 1, []int{1}), 300)
	if n, errs := e.svc.Process(context.Background(), []observe.Candidate{c}, e.now); n != 1 {
		t.Fatal(n, errs)
	}
	if state, detail := e.arrive(c.Item.Title, c.Item.Title+".mkv"); state != "imported" || there(file(1)) {
		t.Errorf("%s (%s)", state, detail)
	}
}

// Choix manuel mieux noté dans une définition inférieure : importé, comme « Recommandé » l'indique ; un pack automatique non.
func TestImportScoreAvantDefinition(t *testing.T) {
	e, _ := keepEnv(t, 200)
	e.svc.QualityIndex = func(c observe.Candidate) int { return c.Result.QualityID }
	next, cur := e.svc.ranked("series", 20, 3, 300, ""), e.svc.ranked("series", 20, 5, 200, "")
	if e.svc.yields(arrival{as: next, pack: true, manual: true}, cur) || !e.svc.yields(arrival{as: next, pack: true}, cur) {
		t.Error("le score décide pour un choix manuel, le profil pour un pack automatique")
	}
}

// Notification d'un remplacement : le score du fichier remplacé et celui du nouveau, bonus d'indexeur compris des deux
// côtés ; rien pour un simple ajout.
func TestNotificationScoreAvantApres(t *testing.T) {
	e, _ := keepEnv(t, 100, 0, 0)
	var msgs []notify.Message
	e.svc.Emit = func(m notify.Message) { msgs = append(msgs, m) }
	score := func(ev string) string {
		for _, m := range msgs {
			if m.Event == ev {
				for _, f := range m.Fields {
					if f.Key == "score" {
						return f.Value
					}
				}
				return "(aucun)"
			}
		}
		return "(pas de notification)"
	}
	if err := e.svc.ManualGrab(context.Background(), scored(e.seriesCand("/a.torrent", "Ma.Serie.S01E01.1080p.WEB-DL-GRP", 1, []int{1}), 300), e.now); err != nil {
		t.Fatal(err)
	}
	if state, detail := e.arrive("Ma.Serie.S01E01.1080p.WEB-DL-GRP", "Ma.Serie.S01E01.1080p.WEB-DL-GRP.mkv"); state != "imported" {
		t.Fatal(state, detail)
	}
	if got := score("import_upgrade"); got != "100 → 300" {
		t.Errorf("remplacement : %q", got)
	}
	e, _ = keepEnv(t, 0, 0, 0)
	msgs = nil
	e.svc.Emit = func(m notify.Message) { msgs = append(msgs, m) }
	if err := e.svc.ManualGrab(context.Background(), scored(e.seriesCand("/a.torrent", "Ma.Serie.S01E01.1080p.WEB-DL-GRP", 1, []int{1}), 300), e.now); err != nil {
		t.Fatal(err)
	}
	e.arrive("Ma.Serie.S01E01.1080p.WEB-DL-GRP", "Ma.Serie.S01E01.1080p.WEB-DL-GRP.mkv")
	if got := score("import"); got != "(aucun)" {
		t.Errorf("ajout : %q", got)
	}
}
