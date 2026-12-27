package observe

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"mediahub/internal/arrfixture"
	"mediahub/internal/feed"
	"mediahub/internal/store"
)

const exportDir = "../../testdata/private/export"

const rss = `<?xml version="1.0"?><rss version="2.0" xmlns:torznab="http://torznab.com/schemas/2015/feed"><channel>
<item><title>A.Knight.of.The.Seven.Kingdoms.S01E01.MULTi.1080p.BluRay.x264-SODAPOP</title><guid>g1</guid><size>3000000000</size>
<torznab:attr name="seeders" value="5"/></item>
<item><title>Totally.Unknown.Show.S01E01.1080p.WEB.x264-GRP</title><guid>g2</guid><size>1000000000</size></item>
<item><title>Les.Choristes.2004.VOF.1080p.BluRay.DD5.1.x264-ROMKENT</title><guid>g3</guid><size>9000000000</size></item>
</channel></rss>`

// Cycle complet sur la vraie bibliothèque importée (données privées) : lecture, enregistrement, décision, compteurs.
func TestRunOnce(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := arrfixture.Import(st, exportDir); err != nil {
		t.Skipf("export privé absent (%v)", err)
	}
	env, err := LoadEnv(st.DB)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(rss)) }))
	defer srv.Close()
	src := []feed.Source{{Name: "Indexeur (Prowlarr)", Kind: "torznab", BaseURL: srv.URL, APIPath: "/api", APIKey: "k", Categories: []int{5000}}}
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)

	n, _, errs := RunOnceCandidates(context.Background(), st.DB, env, src, srv.Client(), now)
	if len(errs) > 0 || n != 3 {
		t.Fatalf("nouvelles=%d erreurs=%v", n, errs)
	}
	// seconde passe : rien de nouveau, aucune décision dupliquée
	n, _, errs = RunOnceCandidates(context.Background(), st.DB, env, src, srv.Client(), now.Add(30*time.Minute))
	if len(errs) > 0 || n != 0 {
		t.Fatalf("2e passe: nouvelles=%d erreurs=%v", n, errs)
	}
	var decisions, requests int
	st.DB.QueryRow(`SELECT COUNT(*) FROM decision WHERE source='mediahub'`).Scan(&decisions)
	st.DB.QueryRow(`SELECT requests FROM indexer_stat`).Scan(&requests)
	if decisions != 3 || requests != 2 {
		t.Errorf("décisions=%d requêtes=%d", decisions, requests)
	}
	var rej string
	st.DB.QueryRow(`SELECT d.rejections FROM decision d JOIN release r ON r.id=d.release_id WHERE r.title LIKE 'Totally%'`).Scan(&rej)
	if !strings.Contains(rej, "UnknownMedia") {
		t.Errorf("série inconnue attendue: %s", rej)
	}
}

func TestSourcesNeedKey(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := arrfixture.Import(st, exportDir); err != nil {
		t.Skipf("export privé absent (%v)", err)
	}
	src, skipped, err := Sources(st.DB, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(src) != 1 || src[0].Kind != "nyaa" || len(skipped) != 3 {
		t.Errorf("sans clé, seul Nyaa est interrogeable: %d sources, %v", len(src), skipped)
	}
	src, _, _ = Sources(st.DB, "KEY")
	if len(src) != 4 {
		t.Errorf("avec clé: %d sources", len(src))
	}
	// un indexeur en direct porte sa propre clé : il n'a pas besoin de celle de Prowlarr
	if _, err := st.DB.Exec(`UPDATE arr_config SET json=replace(json, '"name":"apiKey","value":"********"', '"name":"apiKey","value":"PROPRE"') WHERE app='sonarr' AND name='indexer'`); err != nil {
		t.Fatal(err)
	}
	if src, _, _ = Sources(st.DB, ""); len(src) > 1 && src[0].Kind == "torznab" && src[0].APIKey != "PROPRE" {
		t.Errorf("clé propre ignorée")
	}
}

// Un pack de saison est jugé sur la durée de tous les épisodes de la saison, pas sur celle d'un seul épisode.
func TestSeasonPackSizeUsesEveryEpisode(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := arrfixture.Import(st, exportDir); err != nil {
		t.Skipf("export privé absent (%v)", err)
	}
	var title string
	var season, n int
	err = st.DB.QueryRow(`SELECT m.title, e.season, COUNT(*) FROM episode e JOIN media m ON m.id=e.media_id
		WHERE e.season>0 AND e.air_date<>'' AND e.air_date < '2026-01-01' AND m.title NOT GLOB '*[^A-Za-z ]*'
		GROUP BY m.id, e.season HAVING COUNT(*) >= 8 ORDER BY m.id LIMIT 1`).Scan(&title, &season, &n)
	if err != nil {
		t.Skipf("aucune saison utilisable dans l'export (%v)", err)
	}
	env, err := LoadEnv(st.DB)
	if err != nil {
		t.Fatal(err)
	}
	name := strings.ReplaceAll(title, " ", ".") + ".S0" + string(rune('0'+season%10)) + ".MULTi.1080p.WEB.x264-GRP"
	res := env.Decide(feed.Item{Title: name, Indexer: "x", Size: 900 << 40})
	if res == nil {
		t.Skipf("%s : série non reconnue", name)
	}
	found := false
	for _, r := range res.Rejections {
		if r.Code == "AboveMaximumSize" {
			found = true
			if !strings.Contains(r.Message, "for "+strconv.Itoa(n)+"x ") {
				t.Errorf("taille jugée sur un seul épisode au lieu de %d : %s", n, r.Message)
			}
		}
	}
	if !found {
		t.Skipf("pas de taille maximale pour cette qualité : %+v", res.Rejections)
	}
}
