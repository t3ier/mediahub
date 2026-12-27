package fr

import (
	"regexp"
	"strings"
)

// quotedURL : le « Get "http://hôte:port/chemin?requête": » des erreurs réseau de Go.
var quotedURL = regexp.MustCompile(`(Get|Post|Put|Delete|Head) "https?://([^"/?]*)([^"?]*)(\?[^"]*)?"`)

// Explain traduit une erreur technique (réseau, disque, authentification) en une phrase française qui dit ce qui s'est
// passé, la cause probable et ce qui va se passer ensuite ; le texte d'origine suit, raccourci, pour le diagnostic.
// service désigne ce qui a été contacté (« qBittorrent », « l'indexeur », « Prowlarr »…). Une erreur déjà claire en
// français, ou inconnue, est rendue telle quelle.
func Explain(service, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return raw
	}
	if service == "" {
		service = "le service"
	}
	var causes []string
	seen := map[string]bool{}
	var tech []string
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		low := strings.ToLower(line)
		c := ""
		switch {
		case strings.Contains(low, "deadline exceeded") || strings.Contains(low, "client.timeout") || strings.Contains(low, "i/o timeout") || strings.Contains(low, "timeout awaiting"):
			c = "Pas de réponse de " + service + " dans le temps imparti. Le serveur est probablement saturé (disque ou processeur) ou " + service + " est très lent ; l'opération sera retentée automatiquement."
		case strings.Contains(low, "connection refused"):
			c = "Connexion refusée : " + service + " est arrêté, en cours de redémarrage, ou n'écoute pas sur cette adresse."
		case strings.Contains(low, "no such host") || strings.Contains(low, "server misbehaving"):
			c = "Adresse introuvable : le nom du serveur de " + service + " ne se résout pas (DNS ou adresse mal saisie)."
		case strings.Contains(low, "connection reset") || strings.Contains(low, "broken pipe") || strings.HasSuffix(low, ": eof") || low == "eof" || strings.Contains(low, "unexpected eof"):
			c = "La connexion avec " + service + " a été coupée en cours de route (redémarrage ou surcharge). L'opération sera retentée."
		case strings.Contains(low, "401") || strings.Contains(low, "403") || strings.Contains(low, "unauthorized") || strings.Contains(low, "forbidden") || strings.Contains(low, "authentif"):
			c = service + " a refusé l'authentification : vérifie l'identifiant, le mot de passe ou la clé d'API."
		case strings.Contains(low, "x509") || strings.Contains(low, "certificate") || strings.Contains(low, "tls:"):
			c = "Certificat HTTPS de " + service + " invalide ou non reconnu."
		case strings.Contains(low, "no space left"):
			c = "Disque plein : plus de place pour écrire."
		case strings.Contains(low, "read-only file system"):
			c = "Disque en lecture seule : le système a verrouillé l'écriture (erreur disque ou montage en lecture seule)."
		case strings.Contains(low, "permission denied"):
			c = "Droits insuffisants : mediahub n'a pas le droit d'écrire ou de lire à cet endroit."
		case strings.Contains(low, " 429") || strings.Contains(low, "too many requests"):
			c = service + " limite le nombre de requêtes (trop d'appels) ; mediahub réessaiera plus tard."
		case strings.Contains(low, " 500") || strings.Contains(low, " 502") || strings.Contains(low, " 503") || strings.Contains(low, " 504"):
			c = service + " a rencontré une erreur interne (panne ou surcharge de son côté) ; l'opération sera retentée."
		}
		if c != "" && !seen[c] {
			seen[c] = true
			causes = append(causes, c)
		}
		tech = append(tech, shorten(line))
	}
	if len(causes) == 0 {
		return raw
	}
	out := strings.Join(causes, "\n") + "\nDétail technique : " + strings.Join(tech, " ; ")
	if len(out) > 900 {
		out = out[:897] + "…"
	}
	return out
}

// shorten ramène « Get "http://127.0.0.1:9865/api/v2/torrents/info?category=mh-films": … » à « GET 127.0.0.1:9865/api/v2/torrents/info (category=mh-films) : … ».
func shorten(s string) string {
	return quotedURL.ReplaceAllStringFunc(s, func(m string) string {
		p := quotedURL.FindStringSubmatch(m)
		out := strings.ToUpper(p[1]) + " " + p[2] + p[3]
		if p[4] != "" {
			out += " (" + strings.TrimPrefix(p[4], "?") + ")"
		}
		return out
	})
}
