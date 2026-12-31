package notify

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestCatalogConsistent(t *testing.T) {
	seen := map[string]bool{}
	for _, e := range Catalog {
		if seen[e.ID] {
			t.Errorf("événement en double : %s", e.ID)
		}
		seen[e.ID] = true
		ok := false
		for _, c := range Categories {
			ok = ok || c == e.Category
		}
		if !ok || e.Label == "" || e.Desc == "" {
			t.Errorf("%s : catégorie, libellé ou description invalide", e.ID)
		}
	}
}

func TestAllowed(t *testing.T) {
	p := DefaultPrefs()
	noon := time.Date(2026, 12, 13, 12, 0, 0, 0, time.Local)
	night := time.Date(2026, 12, 13, 2, 0, 0, 0, time.Local)
	imp, _ := Def("import")
	if !Allowed(p, imp, noon) {
		t.Fatal("import actif par défaut")
	}
	p.Quiet = Quiet{Enabled: true, From: 23, To: 7, AllowErrors: true}
	if Allowed(p, imp, night) || !Allowed(p, mustDef("download_failed"), night) || !Allowed(p, imp, noon) {
		t.Fatal("plage silencieuse (qui passe minuit), erreurs autorisées")
	}
	p.Events["import"] = EventPref{Enabled: false}
	if Allowed(p, imp, noon) {
		t.Fatal("événement désactivé")
	}
}

func mustDef(id string) EventDef { d, _ := Def(id); return d }

func TestParsePrefsKeepsNewEvents(t *testing.T) {
	p := ParsePrefs(`{"events":{"grab":{"enabled":false},"inconnu":{"enabled":true}}}`)
	if p.Events["grab"].Enabled || !p.Events["import"].Enabled {
		t.Fatalf("prefs = %+v", p)
	}
	if _, ok := p.Events["inconnu"]; ok {
		t.Fatal("un événement inconnu est ignoré")
	}
	if q := ParsePrefs("pas du json"); !q.Events["import"].Enabled {
		t.Fatal("valeurs par défaut si illisible")
	}
}

// Des réglages enregistrés avec les options retirées (expéditeur, image, pied, mention, champs masqués) se relisent.
func TestParsePrefsIgnoresRemovedFields(t *testing.T) {
	p := ParsePrefs(`{"username":"Bob","avatar_url":"https://img/a.png","footer":"pied","quiet":{"enabled":true,"from":22,"to":6},"events":{"grab":{"enabled":true,"hidden":["size"],"mention":"<@42>"}}}`)
	if !p.Events["grab"].Enabled || !p.Quiet.Enabled || p.Quiet.From != 22 {
		t.Fatalf("prefs = %+v", p)
	}
	ev, _ := Def("grab")
	body := Build(ev, Message{Event: "grab", Title: "x"})
	if body["username"] != "mediahub" || body["avatar_url"] != nil || body["content"] != nil || body["embeds"].([]any)[0].(map[string]any)["footer"] != nil {
		t.Fatalf("charge = %v", body)
	}
}

func TestBuildAndEmit(t *testing.T) {
	var mu sync.Mutex
	var got []map[string]any
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		if calls == 1 { // premier appel limité : le client doit réessayer une fois
			w.Header().Set("Retry-After", "0.01")
			w.WriteHeader(429)
			return
		}
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		got = append(got, m)
		w.WriteHeader(204)
	}))
	defer srv.Close()
	p := DefaultPrefs()
	p.Events["grab"] = EventPref{Enabled: true}
	d := &Dispatcher{D: NewDiscord(srv.URL), Load: func() Prefs { return p }}
	d.Emit(context.Background(), Message{Event: "grab", Title: "Film (2024)", Thumbnail: "https://img/x.jpg", URL: "javascript:alert(1)",
		Fields: []Field{{"quality", "Qualité", "WEBDL-1080p", true}, {"score", "Score", "", true}}})
	d.Emit(context.Background(), Message{Event: "backup_ok", Title: "x"}) // désactivé par défaut
	d.Emit(context.Background(), Message{Event: "inexistant", Title: "x"})
	if len(got) != 1 {
		t.Fatalf("envois = %d", len(got))
	}
	m := got[0]
	if m["content"] != nil || m["username"] != "mediahub" {
		t.Fatalf("charge = %v", m)
	}
	emb := m["embeds"].([]any)[0].(map[string]any)
	if _, has := emb["url"]; has {
		t.Fatal("un lien javascript: ne doit jamais être publié")
	}
	// champ vide (score) absent : une seule pastille
	if emb["description"] != "Téléchargement lancé\nWEBDL\u20111080p" || emb["fields"] != nil {
		t.Fatalf("pastilles : %v", emb)
	}
	if emb["color"].(float64) != float64(0xFFC230) || emb["footer"] != nil || emb["author"] != nil {
		t.Fatalf("embed = %v", emb)
	}
}

func TestPastilles(t *testing.T) {
	ev, _ := Def("import")
	m := Message{Event: ev.ID, Label: "Série · Ajout", Title: "Dune - S01E03", Fields: []Field{
		{Key: "quality", Value: "WEBDL-1080p"}, {Key: "indexer", Value: "INDEXEUR"},
		{Key: "languages", Value: "Français"}, {Key: "subtitles", Value: "Français"}}}
	got := Build(ev, m)["embeds"].([]any)[0].(map[string]any)["description"]
	want := "WEBDL\u20111080p - INDEXEUR\nAudio\u00a0🇫🇷\nSous\u2011titres\u00a0🇫🇷"
	if got != want {
		t.Fatalf("description = %q", got)
	}
	if title := Build(ev, m)["embeds"].([]any)[0].(map[string]any)["title"]; title != "🟢 Dune - S01E03" {
		t.Fatalf("titre = %q", title)
	}
	// raison longue : une phrase raccourcie sous les pastilles ; type identique au titre : écrit une seule fois
	ev, _ = Def("backup_failed")
	d := Build(ev, Message{Event: ev.ID, Title: ev.Label, Fields: []Field{{Key: "reason", Value: strings.Repeat("disque plein ", 30)}}})["embeds"].([]any)[0].(map[string]any)["description"].(string)
	if strings.Contains(d, "`") || len([]rune(d)) > phraseMax {
		t.Fatalf("description = %q", d)
	}
}

// Remplacement : le score avant et après, sur sa propre ligne sous les sous-titres.
func TestScoreAvantApres(t *testing.T) {
	ev, _ := Def("import_upgrade")
	m := Message{Event: ev.ID, Title: "Dune", Fields: []Field{
		{Key: "quality", Value: "WEBDL-1080p"}, {Key: "languages", Value: "Français"}, {Key: "subtitles", Value: "Français"},
		{Key: "score", Value: "50 → 2950"}}}
	got := Build(ev, m)["embeds"].([]any)[0].(map[string]any)["description"]
	if want := "WEBDL\u20111080p\nAudio\u00a0🇫🇷\nSous\u2011titres\u00a0🇫🇷\nScore\u00a050\u00a0→\u00a02950"; got != want {
		t.Fatalf("description = %q", got)
	}
}

func TestClip(t *testing.T) {
	if got := clip(strings.Repeat("é", 300), 256); len([]rune(got)) != 256 {
		t.Fatal("troncature en caractères, pas en octets")
	}
}

func TestPauseEtCouleurs(t *testing.T) {
	d := &Dispatcher{}
	t0 := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	if d.freine("rss_error", t0) {
		t.Fatal("le premier message ne doit pas être retenu")
	}
	if !d.freine("rss_error", t0.Add(time.Hour)) {
		t.Fatal("un second message une heure plus tard doit être retenu")
	}
	if d.freine("rss_error", t0.Add(7*time.Hour)) {
		t.Fatal("après la pause, le message doit repartir")
	}
	if d.freine("import", t0) || d.freine("import", t0) {
		t.Fatal("un événement sans pause n'est jamais freiné")
	}
	for _, id := range []string{"startup", "backup_ok", "download_completed"} {
		ev, _ := Def(id)
		if ev.Level != LevelSuccess {
			t.Errorf("%s doit être vert (succès), niveau %v", id, ev.Level)
		}
	}
}

func TestEscMD(t *testing.T) {
	if g := escMD("One_Piece_1169_[VOSTFR]"); g != `One\_Piece\_1169\_[VOSTFR]` {
		t.Fatal(g)
	}
	if g := escMD("`a_b` c_d"); g != "`a_b` c\\_d" {
		t.Fatal("le code ne doit pas être échappé :", g)
	}
}
