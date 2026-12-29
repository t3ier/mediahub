package web

import (
	"bytes"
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
