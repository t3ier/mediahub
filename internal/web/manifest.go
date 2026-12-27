package web

import "net/http"

// Les couleurs du manifeste reprennent --p-nuit-fond et --p-iris-600 de tokens.css (le format JSON ne lit pas les variables CSS).
// manifest : application installable (écran d'accueil du smartphone, fenêtre autonome sur ordinateur).
// Les icônes PNG sont exigées par iOS (apple-touch-icon, dans base.html) et par Android ; elles sont rendues depuis
// img/icone.svg, plein cadre (le système applique son propre masque arrondi).
func (s *Server) manifest(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/manifest+json")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	u := s.assets.url
	w.Write([]byte(`{"id":"/","name":"mediahub","short_name":"mediahub","lang":"fr","start_url":"/","scope":"/","display":"standalone",` +
		`"background_color":"#141414","theme_color":"#141414","icons":[` +
		`{"src":"` + u["img/icone.svg"] + `","sizes":"any","type":"image/svg+xml","purpose":"any"},` +
		`{"src":"` + u["img/app-192.png"] + `","sizes":"192x192","type":"image/png","purpose":"any"},` +
		`{"src":"` + u["img/app-512.png"] + `","sizes":"512x512","type":"image/png","purpose":"any"},` +
		`{"src":"` + u["img/app-masque-512.png"] + `","sizes":"512x512","type":"image/png","purpose":"maskable"}]}`))
}
