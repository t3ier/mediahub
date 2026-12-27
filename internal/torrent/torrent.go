// Package torrent calcule l'infohash d'un fichier .torrent et lit les liens magnet.
//
// L'infohash est calculé par mediahub lui-même : qBittorrent 5.2 répond de façon asynchrone
// (HTTP 202) à l'ajout, et le suivi d'un téléchargement doit pouvoir retrouver son torrent
// sans dépendre de l'ordre des réponses (plan §3, ligne 4).
package torrent

import (
	"crypto/sha1"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// InfoHash renvoie l'infohash (SHA-1, hexadécimal minuscule) d'un fichier .torrent.
// Le hachage porte sur les octets exacts du dictionnaire « info », sans ré-encodage.
func InfoHash(torrent []byte) (string, error) {
	if len(torrent) == 0 || torrent[0] != 'd' {
		return "", errors.New("torrent: pas un dictionnaire bencode")
	}
	i := 1
	for i < len(torrent) && torrent[i] != 'e' {
		key, next, err := readString(torrent, i)
		if err != nil {
			return "", fmt.Errorf("torrent: clé invalide: %w", err)
		}
		end, err := skipValue(torrent, next, 0)
		if err != nil {
			return "", fmt.Errorf("torrent: valeur de %q: %w", key, err)
		}
		if key == "info" {
			if torrent[next] != 'd' {
				return "", errors.New("torrent: « info » n'est pas un dictionnaire")
			}
			sum := sha1.Sum(torrent[next:end])
			return hex.EncodeToString(sum[:]), nil
		}
		i = end
	}
	return "", errors.New("torrent: dictionnaire « info » absent")
}

const maxDepth = 64 // protège contre une imbrication abusive dans un fichier hostile

// readString lit une chaîne bencode « <longueur>:<octets> » à partir de i.
func readString(b []byte, i int) (string, int, error) {
	colon := i
	for colon < len(b) && b[colon] >= '0' && b[colon] <= '9' {
		colon++
	}
	if colon == i || colon >= len(b) || b[colon] != ':' {
		return "", 0, errors.New("longueur de chaîne attendue")
	}
	n, err := strconv.Atoi(string(b[i:colon]))
	if err != nil || n < 0 || colon+1+n > len(b) {
		return "", 0, errors.New("longueur de chaîne hors limites")
	}
	return string(b[colon+1 : colon+1+n]), colon + 1 + n, nil
}

// skipValue renvoie l'index qui suit la valeur bencode commençant à i.
func skipValue(b []byte, i, depth int) (int, error) {
	if depth > maxDepth {
		return 0, errors.New("imbrication trop profonde")
	}
	if i >= len(b) {
		return 0, errors.New("fin de données inattendue")
	}
	switch c := b[i]; {
	case c == 'i':
		j := i + 1
		for j < len(b) && b[j] != 'e' {
			j++
		}
		if j >= len(b) {
			return 0, errors.New("entier non terminé")
		}
		return j + 1, nil
	case c == 'l', c == 'd':
		j := i + 1
		for j < len(b) && b[j] != 'e' {
			var err error
			if c == 'd' {
				if _, j, err = readString(b, j); err != nil {
					return 0, err
				}
			}
			if j, err = skipValue(b, j, depth+1); err != nil {
				return 0, err
			}
		}
		if j >= len(b) {
			return 0, errors.New("liste ou dictionnaire non terminé")
		}
		return j + 1, nil
	case c >= '0' && c <= '9':
		_, j, err := readString(b, i)
		return j, err
	}
	return 0, fmt.Errorf("octet inattendu %q", b[i])
}

// Magnet est le contenu utile d'un lien magnet.
type Magnet struct {
	InfoHash string // hexadécimal minuscule, 40 caractères
	Name     string
	Trackers []string
}

// ParseMagnet lit un lien magnet (infohash hexadécimal sur 40 caractères ou base32 sur 32).
func ParseMagnet(uri string) (Magnet, error) {
	if !strings.HasPrefix(strings.ToLower(uri), "magnet:?") {
		return Magnet{}, errors.New("magnet: préfixe absent")
	}
	q, err := url.ParseQuery(uri[len("magnet:?"):])
	if err != nil {
		return Magnet{}, fmt.Errorf("magnet: %w", err)
	}
	var m Magnet
	for _, xt := range q["xt"] {
		const p = "urn:btih:"
		if !strings.HasPrefix(strings.ToLower(xt), p) {
			continue
		}
		h := xt[len(p):]
		switch len(h) {
		case 40:
			if _, err := hex.DecodeString(h); err != nil {
				return Magnet{}, errors.New("magnet: infohash hexadécimal invalide")
			}
			m.InfoHash = strings.ToLower(h)
		case 32:
			raw, err := base32.StdEncoding.DecodeString(strings.ToUpper(h))
			if err != nil {
				return Magnet{}, errors.New("magnet: infohash base32 invalide")
			}
			m.InfoHash = hex.EncodeToString(raw)
		default:
			return Magnet{}, errors.New("magnet: longueur d'infohash inattendue")
		}
		break
	}
	if m.InfoHash == "" {
		return Magnet{}, errors.New("magnet: infohash absent")
	}
	m.Name = q.Get("dn")
	m.Trackers = q["tr"]
	return m, nil
}
