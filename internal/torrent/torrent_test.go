package torrent

import (
	"crypto/sha1"
	"encoding/hex"
	"strings"
	"testing"
)

func TestInfoHash(t *testing.T) {
	info := "d6:lengthi5e4:name1:a12:piece lengthi16384e6:pieces20:01234567890123456789e"
	tor := "d8:announce20:http://tracker/a?x=14:infod" + info[1:] + "7:comment2:hie"
	// « info » est au milieu : l'ordre des clés ne doit pas compter.
	sum := sha1.Sum([]byte(info))
	want := hex.EncodeToString(sum[:])
	got, err := InfoHash([]byte(tor))
	if err != nil || got != want {
		t.Fatalf("InfoHash = %q, %v ; attendu %q", got, err, want)
	}
	// info en dernier et listes/entiers imbriqués avant
	tor2 := "d4:listl1:ai7ee4:" + "info" + info + "e"
	if got, err := InfoHash([]byte(tor2)); err != nil || got != want {
		t.Fatalf("InfoHash (info en dernier) = %q, %v", got, err)
	}
}

func TestInfoHashErrors(t *testing.T) {
	for name, in := range map[string]string{
		"vide":          "",
		"pas de dict":   "l4:infoe",
		"sans info":     "d3:fooi1ee",
		"info scalaire": "d4:infoi3ee",
		"tronqué":       "d4:infod6:lengthi5e",
		"longueur":      "d99:xe",
		"profondeur":    "d1:a" + strings.Repeat("l", 200) + strings.Repeat("e", 200) + "e",
	} {
		if _, err := InfoHash([]byte(in)); err == nil {
			t.Errorf("%s : une erreur est attendue", name)
		}
	}
}

func TestParseMagnet(t *testing.T) {
	h := "0123456789abcdef0123456789abcdef01234567"
	m, err := ParseMagnet("magnet:?xt=urn:btih:" + strings.ToUpper(h) + "&dn=Big+Buck+Bunny&tr=udp%3A%2F%2Ft%3A1%2Fa&tr=http%3A%2F%2Fx")
	if err != nil || m.InfoHash != h || m.Name != "Big Buck Bunny" || len(m.Trackers) != 2 {
		t.Fatalf("magnet = %+v, %v", m, err)
	}
	// base32 : 20 octets 0x00..0x13 → 32 caractères
	raw := make([]byte, 20)
	for i := range raw {
		raw[i] = byte(i)
	}
	b32 := "AAAQEAYEAUDAOCAJBIFQYDIOB4IBCEQT"
	m, err = ParseMagnet("magnet:?xt=urn:btih:" + b32)
	if err != nil || m.InfoHash != hex.EncodeToString(raw) {
		t.Fatalf("base32 = %+v, %v", m, err)
	}
	for _, bad := range []string{"http://x", "magnet:?dn=x", "magnet:?xt=urn:btih:zz", "magnet:?xt=urn:btih:" + strings.Repeat("g", 40)} {
		if _, err := ParseMagnet(bad); err == nil {
			t.Errorf("%q devrait échouer", bad)
		}
	}
}
