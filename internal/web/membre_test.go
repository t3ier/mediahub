package web

import (
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"testing"

	"mediahub/internal/auth"
	"mediahub/internal/store"
)

// Un membre connecté reçoit 403 sur chaque route d'écriture hors liste et sur les pages de réglages,
// même depuis un réseau dispensé de connexion.
func TestMembreRefuse(t *testing.T) {
	for _, bypass := range []bool{false, true} {
		e := setup(t, func(d *Deps) {
			if bypass {
				d.Cfg.LocalBypass = []string{"127.0.0.0/8", "::1/128"}
			}
		})
		hash, _ := auth.HashPassword("motdepasse-membre")
		if err := e.st.AddAccount("m", hash, store.RoleMember); err != nil {
			t.Fatal(err)
		}
		if resp := e.login(t, "m", "motdepasse-membre"); resp.StatusCode != http.StatusSeeOther {
			t.Fatalf("connexion : %d", resp.StatusCode)
		}
		src, err := os.ReadFile("web.go")
		if err != nil {
			t.Fatal(err)
		}
		param := strings.NewReplacer("{id}", "1", "{n}", "1", "{app}", "radarr", "{$}", "")
		n := 0
		for _, m := range regexp.MustCompile(`mux\.HandleFunc\("((?:GET|POST) [^"]*)", s\.authed`).FindAllStringSubmatch(string(src), -1) {
			route := m[1]
			method, path, _ := strings.Cut(route, " ")
			refused := method == "POST" || strings.HasPrefix(path, "/reglages/") || strings.HasPrefix(path, "/dossiers") || path == "/notifications"
			if !refused || memberRoutes[route] {
				continue
			}
			var resp *http.Response
			if method == "POST" {
				resp, err = e.cli.PostForm(e.srv.URL+param.Replace(path), url.Values{})
			} else {
				resp, err = e.cli.Get(e.srv.URL + param.Replace(path))
			}
			if err != nil {
				t.Fatal(err)
			}
			e.body(t, resp)
			n++
			if resp.StatusCode != http.StatusForbidden {
				t.Errorf("bypass %v, %s : %d", bypass, route, resp.StatusCode)
			}
		}
		if n < 20 {
			t.Errorf("trop peu de routes vérifiées : %d", n)
		}
	}
}
