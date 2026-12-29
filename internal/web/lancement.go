package web

import (
	"bytes"
	"fmt"
	"html/template"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"net/http"
	"strings"
	"sync"
)

// Écran de lancement : le logo au centre, tant que l'application n'a rien à montrer.
//   - iOS affiche une image à la taille exacte de l'écran avant même la première requête ; sans elle, un fond uni.
//   - Ensuite « / » répond aussitôt par une page qui ne porte que le logo et demande l'accueil : le navigateur la garde à
//     l'écran jusqu'à la réponse. Android compose son écran de lancement avec le manifeste.

// launchSizes : écrans d'iPhone en points, et densité (source : ios-resolution.com, septembre 2026).
var launchSizes = [][3]int{{375, 667, 2}, {375, 812, 3}, {390, 844, 3}, {393, 852, 3}, {402, 874, 3}, {414, 896, 2}, {414, 896, 3},
	{420, 912, 3}, {428, 926, 3}, {430, 932, 3}, {440, 956, 3}, {466, 678, 3}, {626, 890, 3}}

// Fonds : --p-jour-fond et --p-nuit-fond de tokens.css (une image ne lit pas les variables CSS).
var launchThemes = map[string]color.RGBA{"light": {255, 255, 255, 255}, "dark": {20, 20, 20, 255}}

const launchLogo = 96 // côté du logo en points : --taille-lancement

type launchScreen struct {
	Media, URL string
	w, h, dpr  int
	bg         color.RGBA
}

var launchScreens = sync.OnceValue(func() (out []launchScreen) {
	for _, s := range launchSizes {
		for _, theme := range []string{"light", "dark"} {
			out = append(out, launchScreen{w: s[0] * s[2], h: s[1] * s[2], dpr: s[2], bg: launchThemes[theme],
				Media: fmt.Sprintf("(prefers-color-scheme: %s) and (device-width: %dpx) and (device-height: %dpx) and (-webkit-device-pixel-ratio: %d) and (orientation: portrait)", theme, s[0], s[1], s[2]),
				URL:   fmt.Sprintf("/lancement/%dx%d-%s.png", s[0]*s[2], s[1]*s[2], theme)})
		}
	}
	return out
})

var (
	launchMu    sync.Mutex // une image à la fois : iOS les demande rarement, inutile de les garder toutes en mémoire
	launchCache = map[string][]byte{}
)

func (s *Server) launchImage(w http.ResponseWriter, r *http.Request) {
	for _, l := range launchScreens() {
		if l.URL != r.URL.Path {
			continue
		}
		launchMu.Lock()
		defer launchMu.Unlock()
		b := launchCache[l.URL]
		if b == nil {
			var err error
			if b, err = l.png(); err != nil {
				s.Log.Warn("écran de lancement", "err", err)
				http.Error(w, "image indisponible", http.StatusInternalServerError)
				return
			}
			launchCache[l.URL] = b
		}
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "public, max-age=604800")
		_, _ = w.Write(b)
		return
	}
	http.NotFound(w, r)
}

// png dessine le logo (app-512.png, plein cadre) réduit, aux coins arrondis, au centre du fond.
func (l launchScreen) png() ([]byte, error) {
	f, err := assets.ReadFile("static/img/app-512.png")
	if err != nil {
		return nil, err
	}
	logo, err := png.Decode(bytes.NewReader(f))
	if err != nil {
		return nil, err
	}
	img := image.NewRGBA(image.Rect(0, 0, l.w, l.h))
	draw.Draw(img, img.Bounds(), image.NewUniform(l.bg), image.Point{}, draw.Src)
	side, src := launchLogo*l.dpr, logo.Bounds().Dx()
	x0, y0 := (l.w-side)/2, (l.h-side)/2
	const sub = 4 // échantillons par axe : contours lisses
	radius := float64(side) * 15 / 64
	bg := [3]int{int(l.bg.R), int(l.bg.G), int(l.bg.B)}
	for y := range side {
		for x := range side {
			var sum [3]int
			for k := range sub * sub {
				fx, fy := float64(x)+(float64(k%sub)+.5)/sub, float64(y)+(float64(k/sub)+.5)/sub
				dx := max(radius-fx, fx-(float64(side)-radius), 0)
				dy := max(radius-fy, fy-(float64(side)-radius), 0)
				c := bg
				if dx*dx+dy*dy <= radius*radius {
					r, g, b, _ := logo.At(int(fx*float64(src)/float64(side)), int(fy*float64(src)/float64(side))).RGBA()
					c = [3]int{int(r >> 8), int(g >> 8), int(b >> 8)}
				}
				for i := range sum {
					sum[i] += c[i]
				}
			}
			const n = sub * sub
			img.SetRGBA(x0+x, y0+y, color.RGBA{uint8(sum[0] / n), uint8(sum[1] / n), uint8(sum[2] / n), 255})
		}
	}
	var out bytes.Buffer
	err = (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&out, img)
	return out.Bytes(), err
}

// logoSVG : le logo écrit dans la page. En fichier à part, il arrivait après le fond : un clignotement au lancement.
var logoSVG = sync.OnceValue(func() template.HTML {
	b, _ := assets.ReadFile("static/img/icone.svg")
	return template.HTML(b)
})

// launch répond par l'écran de lancement quand « / » est ouvert depuis l'écran d'accueil d'un téléphone . L'ouverture
// se reconnaît à l'absence de page d'origine : en HTTP simple, les navigateurs n'envoient aucun en-tête Sec-Fetch. La page demande ensuite « /?lancement », qui rend toujours l'accueil : pas de boucle possible.
func (s *Server) launch(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h := r.Header
		site, dest := h.Get("Sec-Fetch-Site"), h.Get("Sec-Fetch-Dest")
		if r.URL.RawQuery != "" || h.Get("Referer") != "" || site != "" && site != "none" || dest != "" && dest != "document" || h.Get("Sec-Purpose") != "" || !strings.Contains(h.Get("User-Agent"), "Mobile") {
			next(w, r)
			return
		}
		u := s.assets.url
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		var links strings.Builder // iOS relit ses écrans de lancement sur la page qui s'ouvre
		for _, l := range launchScreens() {
			fmt.Fprintf(&links, `<link rel="apple-touch-startup-image" media="%s" href="%s">`, l.Media, l.URL)
		}
		fmt.Fprintf(w, `<!doctype html><html lang="fr"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1, viewport-fit=cover">`+
			`<meta name="color-scheme" content="light dark"><meta name="apple-mobile-web-app-capable" content="yes"><meta name="apple-mobile-web-app-status-bar-style" content="default">`+
			`<link rel="manifest" href="/manifest.webmanifest"><link rel="apple-touch-icon" href="%s">%s`+
			`<title>mediahub</title><script src="%s"></script><link rel="stylesheet" href="%s"><script src="%s" defer></script><noscript><meta http-equiv="refresh" content="0;url=/?lancement"></noscript></head>`+
			`<body class="lancement">%s</body></html>`, u["img/app-180.png"], links.String(), u["js/theme.js"], u["css/app.css"], u["js/lancement.js"], logoSVG())
	}
}
