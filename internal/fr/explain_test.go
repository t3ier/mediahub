package fr

import (
	"strings"
	"testing"
)

func TestExplain(t *testing.T) {
	raw := "Get \"http://127.0.0.1:9865/api/v2/torrents/info?category=mh-films\": context deadline exceeded (Client.Timeout exceeded while awaiting headers)\nGet \"http://127.0.0.1:9865/api/v2/torrents/info?category=mh-series\": context deadline exceeded (Client.Timeout exceeded while awaiting headers)"
	got := Explain("qBittorrent", raw)
	if strings.Count(got, "Pas de réponse de qBittorrent") != 1 || !strings.Contains(got, "GET 127.0.0.1:9865/api/v2/torrents/info (category=mh-films)") || !strings.Contains(got, "Détail technique") {
		t.Errorf("explication inattendue : %s", got)
	}
	if g := Explain("qBittorrent", "dial tcp 127.0.0.1:9865: connect: connection refused"); !strings.HasPrefix(g, "Connexion refusée") {
		t.Errorf("connexion refusée : %s", g)
	}
	if g := Explain("x", "le disque de la bibliothèque (/data) n'est pas monté"); g != "le disque de la bibliothèque (/data) n'est pas monté" {
		t.Errorf("une erreur déjà française doit rester telle quelle : %s", g)
	}
}
