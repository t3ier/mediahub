// Package grab : envoi des releases approuvées à qBittorrent, suivi, blocklist et nettoyage après seed.
package grab

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// Fetcher récupère le contenu d'un lien d'indexeur : soit un .torrent, soit un lien magnet.
type Fetcher func(ctx context.Context, link string) (torrent []byte, magnet string, err error)

const maxTorrentBytes = 10 << 20

// HTTPFetcher suit lui-même les redirections (au plus 5) : le lien d'un tracker public renvoie souvent
// vers un magnet, que le client HTTP standard ne sait pas suivre. Les erreurs ne reproduisent jamais
// l'URL (elle contient une clé d'API).
func HTTPFetcher(base *http.Client) Fetcher {
	c := *base
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return func(ctx context.Context, link string) ([]byte, string, error) {
		if strings.HasPrefix(strings.ToLower(link), "magnet:") {
			return nil, link, nil
		}
		cur := link
		for hop := 0; hop < 6; hop++ {
			u, err := url.Parse(cur)
			if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
				return nil, "", errors.New("lien de téléchargement invalide")
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, cur, nil)
			if err != nil {
				return nil, "", errors.New("lien de téléchargement invalide")
			}
			resp, err := c.Do(req)
			if err != nil {
				var ue *url.Error
				if errors.As(err, &ue) {
					err = ue.Err
				}
				return nil, "", fmt.Errorf("téléchargement du .torrent: %w", err)
			}
			if resp.StatusCode >= 300 && resp.StatusCode < 400 {
				loc := resp.Header.Get("Location")
				resp.Body.Close()
				if loc == "" {
					return nil, "", errors.New("redirection sans destination")
				}
				if strings.HasPrefix(strings.ToLower(loc), "magnet:") {
					return nil, loc, nil
				}
				next, err := u.Parse(loc)
				if err != nil {
					return nil, "", errors.New("redirection invalide")
				}
				cur = next.String()
				continue
			}
			body, err := io.ReadAll(io.LimitReader(resp.Body, maxTorrentBytes+1))
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				return nil, "", fmt.Errorf("téléchargement du .torrent: HTTP %d", resp.StatusCode)
			}
			if err != nil || len(body) > maxTorrentBytes {
				return nil, "", errors.New("téléchargement du .torrent: réponse illisible ou trop grande")
			}
			if len(body) > 0 && body[0] == 'd' {
				return body, "", nil
			}
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(string(body[:min(len(body), 8)]))), "magnet:") {
				return nil, strings.TrimSpace(string(body)), nil
			}
			return nil, "", errors.New("la réponse n'est ni un .torrent ni un magnet")
		}
		return nil, "", errors.New("trop de redirections")
	}
}
