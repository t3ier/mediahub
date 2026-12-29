package web

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Fichiers statiques à nom empreinté (/static/css/app.3f2a9c1b.css) : le navigateur les garde un an (immutable),
// un changement de contenu change l'URL. Les feuilles de style sont assemblées en un seul fichier au démarrage.
type asset struct {
	body, gz []byte
	ctype    string
	etag     string
}

type assetSet struct {
	byName map[string]*asset // nom empreinté → contenu
	url    map[string]string // chemin logique → URL empreintée
}

var (
	jsComment = regexp.MustCompile(`(?m)^[ \t]*//.*\n`)
	jsFin     = regexp.MustCompile(`(?m)([;{},)])[ \t]+// .*$`)
	jsIndent  = regexp.MustCompile(`(?m)^[ \t]+`)
)

var cssOrder = []string{"css/tokens.css", "css/base.css", "css/layout.css", "css/components.css"}

func gz(b []byte) []byte {
	var buf bytes.Buffer
	w, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	w.Write(b)
	w.Close()
	return buf.Bytes()
}

func fingerprint(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:])[:10] }

func hashedName(p string, b []byte) string {
	ext := path.Ext(p)
	return strings.TrimSuffix(p, ext) + "." + fingerprint(b) + ext
}

func newAssets() (*assetSet, error) {
	sub, err := fs.Sub(assets, "static")
	if err != nil {
		return nil, err
	}
	as := &assetSet{byName: map[string]*asset{}, url: map[string]string{}}
	add := func(logical string, body []byte) {
		name := hashedName(logical, body)
		ct := mime.TypeByExtension(path.Ext(logical))
		a := &asset{body: body, ctype: ct, etag: `"` + fingerprint(body) + `"`}
		if strings.HasPrefix(ct, "text/") || strings.Contains(ct, "svg") || strings.Contains(ct, "javascript") {
			a.gz = gz(body)
		}
		as.byName[name] = a
		as.url[logical] = "/static/" + name
	}
	// 1. fichiers binaires et scripts d'abord (les polices sont référencées par le CSS)
	var files []string
	_ = fs.WalkDir(sub, ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && !strings.HasSuffix(p, ".css") {
			files = append(files, p)
		}
		return nil
	})
	sort.Strings(files)
	for _, p := range files {
		b, err := fs.ReadFile(sub, p)
		if err != nil {
			return nil, err
		}
		if strings.HasSuffix(p, ".js") { // les lignes de commentaire et l'indentation restent dans les sources, pas sur le réseau
			b = jsIndent.ReplaceAll(jsFin.ReplaceAll(jsComment.ReplaceAll(b, nil), []byte("$1")), nil)
		}
		add(p, b)
	}
	// 2. feuilles de style assemblées, URL des polices remplacées par leur version empreintée
	var css bytes.Buffer
	for _, p := range cssOrder {
		b, err := fs.ReadFile(sub, p)
		if err != nil {
			return nil, err
		}
		css.Write(b)
		css.WriteByte('\n')
	}
	out := regexp.MustCompile(`url\("/static/([^"]+)"\)`).ReplaceAllStringFunc(css.String(), func(m string) string {
		logical := m[len(`url("/static/`) : len(m)-2]
		if u, ok := as.url[logical]; ok {
			return `url("` + u + `")`
		}
		return m
	})
	out = regexp.MustCompile(`/\*[\s\S]*?\*/`).ReplaceAllString(out, "")
	out = regexp.MustCompile(`\n\s*\n+`).ReplaceAllString(out, "\n")
	add("css/app.css", []byte(out))
	return as, nil
}

func (as *assetSet) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/static/")
		a, ok := as.byName[name]
		if !ok {
			http.NotFound(w, r)
			return
		}
		h := w.Header()
		h.Set("Content-Type", a.ctype)
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
		h.Set("ETag", a.etag)
		h.Set("Vary", "Accept-Encoding")
		if r.Header.Get("If-None-Match") == a.etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		body := a.body
		if a.gz != nil && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			h.Set("Content-Encoding", "gzip")
			body = a.gz
		}
		h.Set("Content-Length", itoa(len(body)))
		if r.Method != http.MethodHead {
			w.Write(body)
		}
	})
}

// --- compression des pages dynamiques ---------------------------------------------------------

var gzPool = sync.Pool{New: func() any { w, _ := gzip.NewWriterLevel(nil, gzip.BestSpeed); return w }}

type gzipWriter struct {
	http.ResponseWriter
	zw    *gzip.Writer
	start time.Time
	decid bool
}

func compressible(ct string) bool {
	return strings.HasPrefix(ct, "text/html") || strings.HasPrefix(ct, "application/json") || strings.HasPrefix(ct, "text/plain") || strings.HasPrefix(ct, "text/calendar")
}

func (g *gzipWriter) decide() {
	if g.decid {
		return
	}
	g.decid = true
	h := g.Header()
	h.Set("Server-Timing", "app;dur="+itoa(int(time.Since(g.start).Milliseconds())))
	if compressible(h.Get("Content-Type")) && h.Get("Content-Encoding") == "" {
		h.Set("Content-Encoding", "gzip")
		h.Add("Vary", "Accept-Encoding")
		h.Del("Content-Length")
		g.zw = gzPool.Get().(*gzip.Writer)
		g.zw.Reset(g.ResponseWriter)
	}
}

func (g *gzipWriter) WriteHeader(c int) { g.decide(); g.ResponseWriter.WriteHeader(c) }
func (g *gzipWriter) Write(b []byte) (int, error) {
	if !g.decid {
		if g.Header().Get("Content-Type") == "" {
			g.Header().Set("Content-Type", http.DetectContentType(b))
		}
		g.decide()
	}
	if g.zw != nil {
		return g.zw.Write(b)
	}
	return g.ResponseWriter.Write(b)
}

// Flush envoie tout de suite ce qui est écrit (réponses diffusées au fur et à mesure, comme la recherche interactive).
func (g *gzipWriter) Flush() {
	if g.zw != nil {
		_ = g.zw.Flush()
	}
	if f, ok := g.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (g *gzipWriter) close() {
	if g.zw != nil {
		g.zw.Close()
		gzPool.Put(g.zw)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
