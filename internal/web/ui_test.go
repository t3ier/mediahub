package web

import (
	"net/http"
	"strings"
	"testing"
)

func TestStatutAndSizeInFrench(t *testing.T) {
	if statut("continuing") != "En cours de diffusion" || statut("autre") != "autre" || humanSize(3<<29) != "1,5 Go" {
		t.Fatal(statut("continuing"), humanSize(3<<29))
	}
}

func TestUnknownAddressKeepsNavigation(t *testing.T) {
	e := setup(t)
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	resp, err := e.cli.Get(e.srv.URL + "/inexistante")
	if err != nil {
		t.Fatal(err)
	}
	if b := e.body(t, resp); resp.StatusCode != http.StatusNotFound || !containsAll(b, `class="nav"`, "Revenir à l'accueil") {
		t.Fatal(resp.StatusCode)
	}
}

func containsAll(s string, parts ...string) bool {
	for _, p := range parts {
		if !strings.Contains(s, p) {
			return false
		}
	}
	return true
}
