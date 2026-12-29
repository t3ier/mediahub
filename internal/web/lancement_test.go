package web

import (
	"bytes"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestLancement(t *testing.T) {
	e := setup(t)
	get := func(url string, h map[string]string) string {
		req, _ := http.NewRequest("GET", e.srv.URL+url, nil)
		for k, v := range h {
			req.Header.Set(k, v)
		}
		resp, err := e.cli.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return string(b)
	}
	tel := map[string]string{"Sec-Fetch-Site": "none", "Sec-Fetch-Dest": "document", "User-Agent": "iPhone Mobile/15E148"}
	if !strings.Contains(get("/", tel), `class="lancement"`) {
		t.Error("ouverture sur téléphone : écran de lancement attendu")
	}
	if strings.Contains(get("/?lancement", tel), `class="lancement"`) || strings.Contains(get("/", nil), `class="lancement"`) {
		t.Error("la vraie page est attendue ensuite, et sur ordinateur")
	}
	// HTTP simple : aucun en-tête Sec-Fetch ; une page d'origine signale une navigation dans l'application
	http1 := map[string]string{"User-Agent": "iPhone Mobile/15E148"}
	if p := get("/", http1); !strings.Contains(p, `class="lancement"`) || !strings.Contains(p, "apple-touch-startup-image") {
		t.Error("en HTTP simple, l'écran de lancement est attendu aussi, avec ses images")
	}
	http1["Referer"] = e.srv.URL + "/bibliotheque"
	if strings.Contains(get("/", http1), `class="lancement"`) {
		t.Error("navigation interne : pas d'écran de lancement")
	}
	tokens := read(t, "static/css/tokens.css")
	for _, s := range launchSizes { // sans sa règle, le logo descendrait entre l'image d'iOS et la page
		if !strings.Contains(tokens, fmt.Sprintf("(device-height: %dpx) { :root { --recentrage: calc((100dvh - %dpx) / 2); }", s[1], s[1])) {
			t.Errorf("tokens.css : --recentrage absent pour un écran de %d points", s[1])
		}
	}
	l := launchScreens()[4]
	img, err := png.Decode(bytes.NewReader([]byte(get(l.URL, nil))))
	if err != nil || img.Bounds().Dx() != 1170 || img.Bounds().Dy() != 2532 {
		t.Fatalf("image de lancement : %v", err)
	}
	if r, g, _, _ := img.At(585, 1140).RGBA(); r>>8 < 200 || g>>8 > 60 {
		t.Errorf("logo rouge attendu au centre : %d %d", r>>8, g>>8)
	}
	if !strings.Contains(get("/login", nil), "apple-touch-startup-image") {
		t.Error("liens des écrans de lancement absents")
	}
}
