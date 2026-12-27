package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Field est un champ d'un message ; Key dit comment le présenter.
type Field struct {
	Key, Name, Value string
	Inline           bool
}

// Message est une notification à publier.
type Message struct {
	Event     string
	Label     string // remplace le libellé de l'événement en haut du message (ex. « Film · Ajout »)
	Title     string
	URL       string // lien du titre
	Thumbnail string // affiche (URL publique)
	Fields    []Field
}

// Couleurs des embeds : vert pour tout ce qui est positif (démarrage, import, fin de tâche), jaune pour un simple envoi,
// orange pour un avertissement, rouge pour une erreur.
var levelColor = map[Level]int{
	LevelInfo: 0xFFC230, LevelSuccess: 0x2ECC71, LevelWarning: 0xE67E22, LevelError: 0xE74C3C,
}

var eventColor = map[string]int{"import": 0x7CFC00, "import_upgrade": 0x7CFC00, "grab": 0xFFC230, "manual_interaction": 0xE67E22}

// Dispatcher filtre selon les réglages puis publie sur Discord.
type Dispatcher struct {
	D    *Discord
	Load func() Prefs // lit les réglages à chaque envoi : une modification est prise en compte tout de suite
	Log  *slog.Logger
	Now  func() time.Time

	mu   sync.Mutex
	last map[string]time.Time // dernier envoi par événement soumis à une pause
}

// Pause minimale entre deux messages d'un même événement : une panne qui dure (indexeur muet, tâche en erreur à chaque tour)
// ne doit produire qu'un message, pas un toutes les 30 minutes. Les événements absents d'ici ne sont jamais freinés.
var pause = map[string]time.Duration{
	"rss_error":  6 * time.Hour,
	"qbit_error": 2 * time.Hour,
}

// freine dit si le message doit être retenu (un message du même événement est parti il y a moins longtemps que la pause).
func (d *Dispatcher) freine(id string, now time.Time) bool {
	p := pause[id]
	if p == 0 {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if t, ok := d.last[id]; ok && now.Sub(t) < p {
		return true
	}
	if d.last == nil {
		d.last = map[string]time.Time{}
	}
	d.last[id] = now
	return false
}

func (d *Dispatcher) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

// Allowed dit si l'événement doit être publié avec les réglages donnés.
func Allowed(p Prefs, ev EventDef, now time.Time) bool {
	ep, ok := p.Events[ev.ID]
	if !ok {
		ep = EventPref{Enabled: ev.DefaultOn}
	}
	if !ep.Enabled {
		return false
	}
	if q := p.Quiet; q.Enabled && inQuiet(now.Hour(), q.From, q.To) && !(q.AllowErrors && ev.Level == LevelError) {
		return false
	}
	return true
}

func inQuiet(h, from, to int) bool {
	if from == to {
		return false
	}
	if from < to {
		return h >= from && h < to
	}
	return h >= from || h < to // plage qui passe minuit
}

// Intitulé des informations dont la valeur seule serait ambiguë (« Français » : audio ou sous-titres ?).
var pillMark = map[string]string{"languages": "Audio ", "subtitles": "Sous-titres ", "seed": "Seed "}

// Les langues s'affichent en drapeaux, nommés (« Audio », « Sous-titres ») sur leur propre ligne.
// Une langue sans drapeau n'est pas citée ; « Originale » et « Multiples », qui ne sont pas des langues, restent écrites.
var drapeaux = map[string]string{"Français": "🇫🇷", "Anglais": "🇬🇧", "Japonais": "🇯🇵", "Allemand": "🇩🇪", "Espagnol": "🇪🇸", "Italien": "🇮🇹",
	"Portugais": "🇵🇹", "Portugais (Brésil)": "🇧🇷", "Espagnol (Amérique latine)": "🇲🇽", "Néerlandais": "🇳🇱", "Flamand": "🇧🇪", "Russe": "🇷🇺", "Chinois": "🇨🇳",
	"Coréen": "🇰🇷", "Arabe": "🇸🇦", "Polonais": "🇵🇱", "Suédois": "🇸🇪", "Norvégien": "🇳🇴", "Danois": "🇩🇰", "Finnois": "🇫🇮", "Islandais": "🇮🇸",
	"Turc": "🇹🇷", "Hindi": "🇮🇳", "Thaï": "🇹🇭", "Vietnamien": "🇻🇳", "Grec": "🇬🇷", "Hébreu": "🇮🇱", "Tchèque": "🇨🇿", "Hongrois": "🇭🇺",
	"Roumain": "🇷🇴", "Ukrainien": "🇺🇦", "Indonésien": "🇮🇩"}

// insecable empêche Discord de couper une information en fin de ligne (espaces et traits d'union insécables).
var insecable = strings.NewReplacer(" ", "\u00a0", "-", "\u2011")

func langues(v string) string {
	var out []string
	for _, n := range strings.Split(v, ", ") {
		if f, ok := drapeaux[n]; ok {
			out = append(out, f)
		} else if n == "Originale" || n == "Multiples" {
			out = append(out, n)
		}
	}
	return strings.Join(out, " ")
}

// Une raison d'échec ou un détail est une phrase : une seule ligne sous les informations, raccourcie au besoin.
const phraseMax = 140

// description : le type de la notification, une ligne d'informations séparées par « - », une ligne pour l'audio, une pour les sous-titres, puis
// la phrase d'explication s'il y en a une. Même présentation pour toutes les notifications, avec l'essentiel seulement,
// et aucun caractère de mise en forme : l'aperçu du téléphone les montrerait tels quels.
func description(m Message) string {
	var infos, voix, phrases []string
	item := func(v string) string { return insecable.Replace(escMD(v)) } // jamais coupé en fin de ligne
	for _, f := range m.Fields {
		if f.Value == "" {
			continue
		}
		v := strings.Join(strings.Fields(f.Value), " ")
		switch f.Key {
		case "reason":
			phrases = append(phrases, escMD(clip(v, phraseMax)))
		case "languages", "subtitles":
			voix = append(voix, item(pillMark[f.Key]+langues(v)))
		default:
			infos = append(infos, item(pillMark[f.Key]+v))
		}
	}
	var lines []string
	if m.Label != "" && !strings.EqualFold(m.Label, m.Title) { // pas deux fois le même texte
		lines = append(lines, escMD(m.Label))
	}
	if len(infos) > 0 {
		lines = append(lines, strings.Join(infos, " - "))
	}
	lines = append(lines, voix...) // audio et sous-titres : chacun sa ligne
	return clip(strings.Join(append(lines, phrases...), "\n"), 2000)
}

// Chaque titre commence par un seul emoji de couleur : ce qui entre et ce qui sort d'abord, sinon la gravité.
var marques = map[string]string{"import": "🟢 ", "import_upgrade": "⬆️ ", "seed_done": "🔴 ", "grab": "⬇️ ", "update_available": "🔄 "}

var marquesNiveau = map[Level]string{LevelInfo: "ℹ️ ", LevelSuccess: "✅ ", LevelWarning: "⚠️ ", LevelError: "❌ "}

// Build produit la charge utile du webhook (un seul embed, au nom de « mediahub »). Ni pied ni heure : Discord date déjà chaque message.
func Build(ev EventDef, m Message) map[string]any {
	marque, ok := marques[ev.ID]
	if !ok {
		marque = marquesNiveau[ev.Level]
	}
	switch {
	case ev.ID == "import" || ev.ID == "import_upgrade":
		m.Label = "" // le symbole le dit
	case m.Label == "": // le type de la notification ouvre le message
		m.Label = ev.Label
	}
	color, ok := eventColor[ev.ID]
	if !ok {
		color = levelColor[ev.Level]
	}
	embed := map[string]any{"title": clip(marque+escMD(m.Title), 256), "color": color}
	if d := description(m); d != "" {
		embed["description"] = d
	}
	if safeURL(m.URL) {
		embed["url"] = m.URL
	}
	if safeURL(m.Thumbnail) {
		embed["thumbnail"] = map[string]string{"url": m.Thumbnail}
	}
	return map[string]any{"username": "mediahub", "embeds": []any{embed}}
}

func safeURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != ""
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// Emit publie un message si les réglages l'autorisent. Ne bloque pas l'appelant plus de quelques secondes
// et ne renvoie jamais d'erreur : une notification ratée ne doit pas casser un import.
func (d *Dispatcher) Emit(ctx context.Context, m Message) {
	if d == nil || !d.D.Enabled() {
		return
	}
	ev, ok := Def(m.Event)
	if !ok {
		return
	}
	p := d.Load()
	now := d.now()
	if !Allowed(p, ev, now) || d.freine(m.Event, now) {
		return
	}
	if err := d.post(ctx, Build(ev, m)); err != nil && d.Log != nil {
		d.Log.Warn("notification Discord", "événement", m.Event, "err", err)
	}
}

// SendNow publie sans tenir compte des réglages (bouton « tester »).
func (d *Dispatcher) SendNow(ctx context.Context, m Message) error {
	ev, ok := Def(m.Event)
	if !ok {
		return fmt.Errorf("événement inconnu")
	}
	if !d.D.Enabled() {
		return fmt.Errorf("webhook Discord non configuré")
	}
	return d.post(ctx, Build(ev, m))
}

func (d *Dispatcher) post(ctx context.Context, body map[string]any) error {
	b, _ := json.Marshal(body)
	for attempt := 0; attempt < 2; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.D.URL, bytes.NewReader(b))
		if err != nil {
			return fmt.Errorf("requête webhook invalide")
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := d.D.Client.Do(req)
		if err != nil {
			return fmt.Errorf("envoi Discord impossible (réseau)")
		}
		code, retry := resp.StatusCode, resp.Header.Get("Retry-After")
		resp.Body.Close()
		switch {
		case code/100 == 2:
			return nil
		case code == http.StatusTooManyRequests && attempt == 0:
			wait := 2.0
			if f, err := strconv.ParseFloat(strings.TrimSpace(retry), 64); err == nil && f > 0 && f <= 10 {
				wait = f
			}
			select {
			case <-time.After(time.Duration(wait * float64(time.Second))):
			case <-ctx.Done():
				return ctx.Err()
			}
		default:
			return fmt.Errorf("Discord a répondu HTTP %d", code)
		}
	}
	return fmt.Errorf("Discord limite le débit (HTTP 429)")
}

// escMD neutralise la mise en forme Markdown de Discord (« _ » met en italique, « * » en gras, « ~ » barre, « | » masque)
// dans les noms de releases et de chemins, sauf entre apostrophes inversées (code), où rien n'est interprété.
func escMD(s string) string {
	if !strings.ContainsAny(s, "_*~|\\") {
		return s
	}
	var b strings.Builder
	code := false
	for _, r := range s {
		switch {
		case r == '`':
			code = !code
		case !code && (r == '_' || r == '*' || r == '~' || r == '|' || r == '\\'):
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}
