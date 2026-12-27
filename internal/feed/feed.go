// Package feed lit les flux RSS des indexeurs : Torznab (via Prowlarr) et Nyaa (flux direct).
//
// Les liens de téléchargement et les guid contiennent des clés ou passkeys : ils ne sont jamais conservés.
// On garde l'empreinte SHA-1 du guid comme identifiant stable.
package feed

import (
	"crypto/sha1"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

// Item est une release lue dans un flux.
type Item struct {
	Indexer     string
	GUIDHash    string
	Title       string
	Size        int64
	Seeders     *int
	Leechers    *int
	InfoHash    string
	PublishDate time.Time
	Categories  []int
	Protocol    string
	// Link est le lien de téléchargement fourni par l'indexeur. Il contient une clé d'API : il reste en mémoire,
	// n'est jamais écrit en base ni dans les journaux.
	Link string
	// InfoURL est la page de la release chez l'indexeur (jamais le lien de téléchargement) ; vide si l'indexeur n'en donne pas.
	InfoURL string
}

// infoURL garde la première adresse web qui n'est ni le lien de téléchargement ni porteuse d'une clé.
func infoURL(link string, candidates ...string) string {
	for _, c := range candidates {
		c = strings.TrimSpace(c)
		low := strings.ToLower(c)
		if c == "" || c == link || !(strings.HasPrefix(low, "https://") || strings.HasPrefix(low, "http://")) {
			continue
		}
		if strings.Contains(low, "apikey") || strings.Contains(low, "passkey") || strings.Contains(low, "token=") || strings.Contains(low, "/download") {
			continue
		}
		return c
	}
	return ""
}

type attr struct {
	Name  string `xml:"name,attr"`
	Value string `xml:"value,attr"`
}

type rssItem struct {
	Title   string `xml:"title"`
	GUID    string `xml:"guid"`
	Link    string `xml:"link"`
	Comment string `xml:"comments"`
	PubDate string `xml:"pubDate"`
	Size    string `xml:"size"`
	Enclos  struct {
		Length string `xml:"length,attr"`
	} `xml:"enclosure"`
	// Les préfixes d'espaces de noms varient (torznab:attr, newznab:attr) : encoding/xml ne compare que le nom local.
	Attrs []attr `xml:"attr"`
	// Nyaa
	NSeeders  string `xml:"https://nyaa.si/xmlns/nyaa seeders"`
	NLeechers string `xml:"https://nyaa.si/xmlns/nyaa leechers"`
	NSize     string `xml:"https://nyaa.si/xmlns/nyaa size"`
	NHash     string `xml:"https://nyaa.si/xmlns/nyaa infoHash"`
}

type rssDoc struct {
	Channel struct {
		Items []rssItem `xml:"item"`
	} `xml:"channel"`
	// Torznab signale une erreur ainsi : <error code="100" description="..."/>
	ErrCode string `xml:"code,attr"`
	ErrDesc string `xml:"description,attr"`
}

func hashGUID(g string) string {
	h := sha1.Sum([]byte(g))
	return hex.EncodeToString(h[:])
}

func parseDate(s string) time.Time {
	s = strings.TrimSpace(s)
	for _, layout := range []string{time.RFC1123Z, time.RFC1123, "Mon, 02 Jan 2006 15:04:05 -0700", time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

func atoiPtr(s string) *int {
	if s == "" {
		return nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil {
		return nil
	}
	return &n
}

func atoi64(s string) int64 {
	n, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
	return n
}

// ParseTorznab lit un flux Torznab. Une réponse d'erreur Torznab devient une erreur Go.
func ParseTorznab(indexer string, r io.Reader) ([]Item, error) {
	var doc rssDoc
	if err := xml.NewDecoder(r).Decode(&doc); err != nil {
		return nil, fmt.Errorf("flux illisible: %w", err)
	}
	if doc.ErrCode != "" {
		return nil, fmt.Errorf("erreur de l'indexeur %s: %s", doc.ErrCode, doc.ErrDesc)
	}
	var out []Item
	for _, it := range doc.Channel.Items {
		item := Item{Indexer: indexer, Title: strings.TrimSpace(it.Title), Protocol: "torrent", PublishDate: parseDate(it.PubDate), Link: strings.TrimSpace(it.Link)}
		item.InfoURL = infoURL(item.Link, it.Comment, it.GUID)
		guid := it.GUID
		if guid == "" {
			guid = it.Link
		}
		item.GUIDHash = hashGUID(guid)
		item.Size = atoi64(it.Size)
		if item.Size == 0 {
			item.Size = atoi64(it.Enclos.Length)
		}
		var peers *int
		for _, a := range it.Attrs {
			switch a.Name {
			case "size":
				if n := atoi64(a.Value); n > 0 {
					item.Size = n
				}
			case "seeders":
				item.Seeders = atoiPtr(a.Value)
			case "peers":
				peers = atoiPtr(a.Value)
			case "leechers":
				item.Leechers = atoiPtr(a.Value)
			case "infohash":
				item.InfoHash = strings.ToLower(a.Value)
			case "category":
				if n, err := strconv.Atoi(a.Value); err == nil {
					item.Categories = append(item.Categories, n)
				}
			}
		}
		// Torznab donne « peers » (seeders + leechers) : les leechers s'en déduisent, comme le fait Sonarr.
		if item.Leechers == nil && peers != nil && item.Seeders != nil {
			l := *peers - *item.Seeders
			if l < 0 {
				l = 0
			}
			item.Leechers = &l
		}
		if item.Title == "" {
			continue
		}
		out = append(out, item)
	}
	return out, nil
}

// ParseNyaa lit le flux RSS de nyaa.si (espace de noms nyaa:).
func ParseNyaa(indexer string, r io.Reader) ([]Item, error) {
	var doc rssDoc
	if err := xml.NewDecoder(r).Decode(&doc); err != nil {
		return nil, fmt.Errorf("flux illisible: %w", err)
	}
	var out []Item
	for _, it := range doc.Channel.Items {
		if strings.TrimSpace(it.Title) == "" {
			continue
		}
		out = append(out, Item{
			Indexer:     indexer,
			GUIDHash:    hashGUID(it.GUID),
			Title:       strings.TrimSpace(it.Title),
			Size:        nyaaSize(it),
			Seeders:     atoiPtr(it.NSeeders),
			Leechers:    atoiPtr(it.NLeechers),
			InfoHash:    strings.ToLower(strings.TrimSpace(it.NHash)),
			PublishDate: parseDate(it.PubDate),
			Protocol:    "torrent",
			Link:        strings.TrimSpace(it.Link),
			InfoURL:     infoURL(strings.TrimSpace(it.Link), it.GUID),
		})
	}
	return out, nil
}

// parseHumanSize lit « 1.2 GiB » (unités binaires, comme Nyaa).
func parseHumanSize(s string) int64 {
	f := strings.Fields(s)
	if len(f) != 2 {
		return 0
	}
	v, err := strconv.ParseFloat(f[0], 64)
	if err != nil {
		return 0
	}
	mult := map[string]float64{"Bytes": 1, "KiB": 1 << 10, "MiB": 1 << 20, "GiB": 1 << 30, "TiB": 1 << 40}[f[1]]
	return int64(v * mult)
}

// nyaaSize : encoding/xml range <nyaa:size> dans le champ sans espace de noms (tag « size » commun avec Torznab).
func nyaaSize(it rssItem) int64 {
	if it.NSize != "" {
		return parseHumanSize(it.NSize)
	}
	return parseHumanSize(it.Size)
}
