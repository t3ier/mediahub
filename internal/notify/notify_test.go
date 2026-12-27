package notify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSendPostsJSON(t *testing.T) {
	var got map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &got)
		w.WriteHeader(204)
	}))
	defer srv.Close()
	if err := NewDiscord(srv.URL).Send(context.Background(), "bonjour"); err != nil {
		t.Fatal(err)
	}
	if got["content"] != "bonjour" {
		t.Fatalf("corps: %v", got)
	}
}

func TestSendTruncatesLongMessages(t *testing.T) {
	var got map[string]string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &got)
		w.WriteHeader(204)
	}))
	defer srv.Close()
	NewDiscord(srv.URL).Send(context.Background(), strings.Repeat("x", 5000))
	if len(got["content"]) != 1900 {
		t.Fatalf("longueur %d, attendu 1900", len(got["content"]))
	}
}

func TestErrorsNeverLeakWebhookURL(t *testing.T) {
	secret := "http://127.0.0.1:1/api/webhooks/TOP-SECRET-TOKEN" // port fermé : erreur réseau
	err := NewDiscord(secret).Send(context.Background(), "x")
	if err == nil || strings.Contains(err.Error(), "TOP-SECRET") {
		t.Fatalf("erreur absente ou fuite du secret: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(500) }))
	defer srv.Close()
	if err := NewDiscord(srv.URL+"/TOP-SECRET").Send(context.Background(), "x"); err == nil || strings.Contains(err.Error(), "TOP-SECRET") {
		t.Fatalf("HTTP 500: %v", err)
	}
}

func TestDisabledWithoutURL(t *testing.T) {
	if NewDiscord("").Enabled() || NewDiscord("").Send(context.Background(), "x") == nil {
		t.Fatal("une instance sans URL doit être inactive")
	}
}

func TestRejectsNonHTTPScheme(t *testing.T) {
	if err := NewDiscord("file:///etc/passwd").Send(context.Background(), "x"); err == nil {
		t.Fatal("schéma file:// accepté")
	}
}
