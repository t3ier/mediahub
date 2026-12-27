package qbit

import (
	"context"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fake simule qBittorrent : session par cookie, ajout multipart, liste, suppression.
type fake struct {
	mu       sync.Mutex
	sessions map[string]bool
	logins   int
	added    []map[string]string
	deleted  []string
	expire   bool // fait expirer la session une fois
}

func (f *fake) handler() http.Handler {
	mux := http.NewServeMux()
	auth := func(h http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			f.mu.Lock()
			c, err := r.Cookie("SID")
			ok := err == nil && f.sessions[c.Value]
			if f.expire {
				ok, f.expire = false, false
			}
			f.mu.Unlock()
			if !ok {
				http.Error(w, "Forbidden", 403)
				return
			}
			h(w, r)
		}
	}
	mux.HandleFunc("/api/v2/auth/login", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Referer() == "" || r.PostForm.Get("username") != "mh" || r.PostForm.Get("password") != "secret" {
			w.WriteHeader(http.StatusUnauthorized) // qBittorrent 5.x
			return
		}
		f.mu.Lock()
		f.logins++
		sid := "sid" + strings.Repeat("x", f.logins)
		f.sessions[sid] = true
		f.mu.Unlock()
		http.SetCookie(w, &http.Cookie{Name: "SID", Value: sid, Path: "/"})
		w.WriteHeader(http.StatusNoContent) // qBittorrent 5.x : 204 sans corps
	})
	mux.HandleFunc("/api/v2/app/version", auth(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "v5.2.4") }))
	mux.HandleFunc("/api/v2/torrents/add", auth(func(w http.ResponseWriter, r *http.Request) {
		_, params, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		mr := multipart.NewReader(r.Body, params["boundary"])
		got := map[string]string{}
		for {
			p, err := mr.NextPart()
			if err != nil {
				break
			}
			b, _ := io.ReadAll(p)
			got[p.FormName()] = string(b)
		}
		f.mu.Lock()
		f.added = append(f.added, got)
		f.mu.Unlock()
		io.WriteString(w, "Ok.")
	}))
	mux.HandleFunc("/api/v2/torrents/info", auth(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("category") != "mh-films" {
			io.WriteString(w, "[]")
			return
		}
		io.WriteString(w, `[{"hash":"`+strings.Repeat("a", 40)+`","state":"stalledUP","progress":1,"amount_left":0,"seeding_time":120,"category":"mh-films","content_path":"/data/downloads/x"}]`)
	}))
	mux.HandleFunc("/api/v2/torrents/delete", auth(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		f.mu.Lock()
		f.deleted = append(f.deleted, r.PostForm.Get("hashes")+"/"+r.PostForm.Get("deleteFiles"))
		f.mu.Unlock()
	}))
	return mux
}

func TestClient(t *testing.T) {
	f := &fake{sessions: map[string]bool{}}
	srv := httptest.NewServer(f.handler())
	defer srv.Close()
	ctx := context.Background()

	bad := New(srv.URL, "mh", "nope")
	if _, err := bad.Version(ctx); err == nil {
		t.Fatal("un mauvais mot de passe doit échouer")
	}
	c := New(srv.URL, "mh", "secret")
	if v, err := c.Version(ctx); err != nil || v != "v5.2.4" {
		t.Fatalf("version = %q, %v", v, err)
	}
	// la session expire : une reconnexion automatique, puis la requête réussit
	f.expire = true
	if _, err := c.Version(ctx); err != nil || f.logins != 2 {
		t.Fatalf("reconnexion : err=%v logins=%d", err, f.logins)
	}
	if err := c.Add(ctx, AddOptions{Torrent: []byte("d4:infodee"), Category: "mh-films", Tag: "mh-7"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Add(ctx, AddOptions{Magnet: "magnet:?xt=urn:btih:" + strings.Repeat("b", 40), Category: "mh-films", Tag: "mh-8", SavePath: "/data/downloads/mh"}); err != nil {
		t.Fatal(err)
	}
	if a := f.added[0]; a["category"] != "mh-films" || a["tags"] != "mh-7" || a["torrents"] != "d4:infodee" || a["urls"] != "" {
		t.Fatalf("ajout .torrent = %v", a)
	}
	if a := f.added[1]; a["urls"] == "" || a["savepath"] != "/data/downloads/mh" || a["torrents"] != "" {
		t.Fatalf("ajout magnet = %v", a)
	}
	if err := c.Add(ctx, AddOptions{}); err == nil {
		t.Fatal("ajout sans contenu")
	}
	l, err := c.List(ctx, "mh-films")
	if err != nil || len(l) != 1 || !l[0].Stable() || l[0].SeedingTime != 120 {
		t.Fatalf("liste = %+v, %v", l, err)
	}
	if _, err := c.List(ctx, ""); err == nil {
		t.Fatal("la catégorie est obligatoire : mediahub ne lit jamais les torrents des autres catégories")
	}
	if err := c.Delete(ctx, strings.Repeat("a", 40), true); err != nil || f.deleted[0] != strings.Repeat("a", 40)+"/true" {
		t.Fatalf("suppression = %v, %v", f.deleted, err)
	}
	if err := c.Delete(ctx, "abc", true); err == nil {
		t.Fatal("infohash invalide")
	}
}

func TestStable(t *testing.T) {
	for state, want := range map[string]bool{"stalledUP": true, "uploading": true, "pausedUP": true, "moving": false, "checkingUP": false, "error": false, "missingFiles": false} {
		if got := (Torrent{Progress: 1, State: state}).Stable(); got != want {
			t.Errorf("%s : %v, attendu %v", state, got, want)
		}
	}
	if (Torrent{Progress: 0.99, State: "stalledUP"}).Stable() || (Torrent{Progress: 1, AmountLeft: 5, State: "uploading"}).Stable() {
		t.Error("incomplet ne doit pas être stable")
	}
}
