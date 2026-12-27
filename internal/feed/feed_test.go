package feed

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mediahub/internal/store"
)

const torznab = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:torznab="http://torznab.com/schemas/2015/feed"><channel>
<item><title>Show.S01E01.MULTi.1080p.WEB.x264-GRP</title><guid>https://p/dl?apikey=SECRET&amp;id=1</guid>
<link>https://p/dl?apikey=SECRET</link><pubDate>Thu, 04 Dec 2025 10:00:00 +0000</pubDate><size>1500000000</size>
<torznab:attr name="seeders" value="12"/><torznab:attr name="peers" value="15"/><torznab:attr name="infohash" value="ABCDEF"/>
<torznab:attr name="category" value="5000"/><torznab:attr name="category" value="5040"/></item>
<item><title></title><guid>x</guid></item>
</channel></rss>`

const nyaa = `<?xml version="1.0" encoding="utf-8"?>
<rss xmlns:nyaa="https://nyaa.si/xmlns/nyaa" version="2.0"><channel>
<item><title>[Grp] Anime - 05 [1080p]</title><guid isPermaLink="true">https://nyaa.si/view/9</guid>
<pubDate>Thu, 04 Dec 2025 09:00:00 -0000</pubDate><nyaa:seeders>7</nyaa:seeders><nyaa:leechers>2</nyaa:leechers>
<nyaa:infoHash>aabbcc</nyaa:infoHash><nyaa:size>1.5 GiB</nyaa:size></item></channel></rss>`

func TestParseTorznab(t *testing.T) {
	items, err := ParseTorznab("Idx", strings.NewReader(torznab))
	if err != nil || len(items) != 1 {
		t.Fatalf("%v %d", err, len(items))
	}
	it := items[0]
	if it.Size != 1500000000 || *it.Seeders != 12 || *it.Leechers != 3 || it.InfoHash != "abcdef" || len(it.Categories) != 2 {
		t.Errorf("%+v", it)
	}
	if strings.Contains(it.GUIDHash, "SECRET") || len(it.GUIDHash) != 40 {
		t.Errorf("guid: %s", it.GUIDHash)
	}
	if it.PublishDate.Format(time.RFC3339) != "2025-12-04T10:00:00Z" {
		t.Errorf("date: %v", it.PublishDate)
	}
	if _, err := ParseTorznab("Idx", strings.NewReader(`<error code="100" description="Incorrect user credentials"/>`)); err == nil || !strings.Contains(err.Error(), "100") {
		t.Errorf("erreur Torznab attendue: %v", err)
	}
}

func TestParseNyaa(t *testing.T) {
	items, err := ParseNyaa("Nyaa", strings.NewReader(nyaa))
	if err != nil || len(items) != 1 {
		t.Fatalf("%v %d", err, len(items))
	}
	it := items[0]
	if it.Size != int64(1.5*(1<<30)) || *it.Seeders != 7 || *it.Leechers != 2 || it.InfoHash != "aabbcc" {
		t.Errorf("%+v", it)
	}
}

func TestFetchAndStore(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("apikey") != "KEY" {
			http.Error(w, "no", 401)
			return
		}
		w.Write([]byte(torznab))
	}))
	defer srv.Close()
	ctx := context.Background()
	src := Source{Name: "Idx", Kind: "torznab", BaseURL: srv.URL + "/1/", APIPath: "/api", APIKey: "KEY", Categories: []int{5000, 2000}}
	if u := src.URL(); !strings.Contains(u, "cat=5000%2C2000") || !strings.Contains(u, "limit=100") {
		t.Errorf("url: %s", u)
	}
	items, err := Fetch(ctx, srv.Client(), src)
	if err != nil || len(items) != 1 {
		t.Fatalf("%v", err)
	}
	// une clé erronée donne une erreur qui ne révèle pas la clé
	bad := src
	bad.APIKey = "TOPSECRET"
	if _, err := Fetch(ctx, srv.Client(), bad); err == nil || strings.Contains(err.Error(), "TOPSECRET") {
		t.Errorf("erreur sans clé attendue: %v", err)
	}

	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	now := time.Date(2025, 12, 4, 12, 0, 0, 0, time.UTC)
	if err := Record(st.DB, "Idx", now, len(items), nil); err != nil {
		t.Fatal(err)
	}
	if err := Record(st.DB, "Idx", now, 0, context.DeadlineExceeded); err != nil {
		t.Fatal(err)
	}
	var req, errs, n int
	st.DB.QueryRow(`SELECT requests, errors, items FROM indexer_stat WHERE indexer='Idx'`).Scan(&req, &errs, &n)
	if req != 2 || errs != 1 || n != 1 {
		t.Errorf("stat: %d %d %d", req, errs, n)
	}
	added, err := Save(st.DB, items, now)
	if err != nil || added != 1 {
		t.Fatalf("added=%d err=%v", added, err)
	}
	added, _ = Save(st.DB, items, now.Add(30*time.Minute))
	if added != 0 {
		t.Errorf("une release déjà vue ne doit pas être recomptée: %d", added)
	}
	var cnt int
	st.DB.QueryRow(`SELECT COUNT(*) FROM release`).Scan(&cnt)
	if cnt != 1 {
		t.Errorf("releases: %d", cnt)
	}
}
