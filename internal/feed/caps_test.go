package feed

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCaps(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/1/api" || r.URL.Query().Get("t") != "caps" || r.URL.Query().Get("apikey") != "cle" {
			http.Error(w, "non", http.StatusBadRequest)
			return
		}
		w.Write([]byte(`<?xml version="1.0"?><caps><server title="x"/><categories>
			<category id="2000" name="Movies"><subcat id="2040" name="Movies/HD"/></category>
			<category id="5000" name="TV"><subcat id="5030" name="TV/SD"/><subcat id="5040" name="TV/HD"/></category>
			<category id="100001" name="Perso"/></categories></caps>`))
	}))
	defer srv.Close()
	got, err := Caps(context.Background(), srv.Client(), Source{Kind: "torznab", BaseURL: srv.URL + "/1/", APIPath: "/api", APIKey: "cle"})
	if err != nil || len(got) != 6 || got[0] != (Category{2000, "Movies"}) || got[4] != (Category{5040, "TV/HD"}) || got[5].ID != 100001 {
		t.Fatal(got, err)
	}
	if _, err := Caps(context.Background(), srv.Client(), Source{Kind: "torznab", BaseURL: srv.URL, APIPath: "/api", APIKey: "autre"}); err == nil {
		t.Fatal("un statut d'erreur doit remonter")
	}
	if _, err := Caps(context.Background(), srv.Client(), Source{Kind: "nyaa"}); err == nil {
		t.Fatal("Nyaa n'a pas de catégories Torznab")
	}
}
