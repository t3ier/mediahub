package feed

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// OwnKey rend la clé d'API propre à un indexeur, ou "" si elle est absente ou masquée : l'API de Sonarr et de Radarr
// remplace les clés par des astérisques dans ce qu'elle exporte.
func OwnKey(v string) string {
	v = strings.TrimSpace(v)
	if strings.Trim(v, "*") == "" {
		return ""
	}
	return v
}

// Category : une catégorie annoncée par un indexeur Torznab (« 5030 », « TV/SD »).
type Category struct {
	ID   int
	Name string
}

// Caps lit les catégories réellement proposées par un indexeur Torznab (requête t=caps, comme Sonarr et Radarr),
// catégories principales puis sous-catégories, dans l'ordre de l'indexeur.
func Caps(ctx context.Context, client *http.Client, s Source) ([]Category, error) {
	if s.Kind != "torznab" {
		return nil, fmt.Errorf("catégories : indexeur non Torznab")
	}
	q := url.Values{}
	q.Set("t", "caps")
	q.Set("apikey", s.APIKey)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(s.BaseURL, "/")+s.APIPath+"?"+q.Encode(), nil)
	if err != nil {
		return nil, fmt.Errorf("catégories : adresse invalide")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("catégories : indexeur injoignable") // l'erreur d'origine contient la clé d'API
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("catégories : statut %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return nil, err
	}
	return parseCaps(b)
}

func parseCaps(b []byte) ([]Category, error) {
	type cat struct {
		ID   int    `xml:"id,attr"`
		Name string `xml:"name,attr"`
		Sub  []struct {
			ID   int    `xml:"id,attr"`
			Name string `xml:"name,attr"`
		} `xml:"subcat"`
	}
	var doc struct {
		Cats []cat `xml:"categories>category"`
	}
	if err := xml.Unmarshal(b, &doc); err != nil {
		return nil, fmt.Errorf("catégories : réponse illisible")
	}
	var out []Category
	seen := map[int]bool{}
	add := func(id int, name string) {
		if id > 0 && !seen[id] {
			seen[id] = true
			out = append(out, Category{id, name})
		}
	}
	for _, c := range doc.Cats {
		add(c.ID, c.Name)
		for _, s := range c.Sub {
			add(s.ID, s.Name)
		}
	}
	return out, nil
}
