package web

import (
	"io/fs"
	"math"
	"path"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Test de charte : fait échouer la suite si l'interface s'écarte de docs/CHARTE-GRAPHIQUE.md.

func read(t *testing.T, p string) string {
	t.Helper()
	b, err := fs.ReadFile(assets, p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func files(t *testing.T, dir, ext string) []string {
	var out []string
	_ = fs.WalkDir(assets, dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ext) {
			out = append(out, p)
		}
		return nil
	})
	return out
}

var couleur = regexp.MustCompile(`(?i)#[0-9a-f]{3,8}\b|\brgba?\(|\bhsla?\(`)

func TestChartePasDeStyleEnLigne(t *testing.T) {
	for _, p := range files(t, "templates", ".html") {
		s := read(t, p)
		for _, bad := range []string{` style="`, "<style", " onclick=", " onsubmit=", " onchange=", " oninput=", " onload="} {
			if strings.Contains(s, bad) {
				t.Errorf("%s : %q interdit (la CSP le bloque et la charte l'interdit)", p, bad)
			}
		}
		if couleur.MatchString(s) {
			t.Errorf("%s : couleur écrite en dur", p)
		}
	}
	for _, p := range files(t, "static/js", ".js") {
		// une ligne portant « exception : raison » est tolérée (seule la position d'une infobulle ne peut pas être une classe)
		var lignes []string
		for _, l := range strings.Split(read(t, p), "\n") {
			if !strings.Contains(l, "exception :") {
				lignes = append(lignes, l)
			}
		}
		if regexp.MustCompile(`\.style\.|style\.cssText|setAttribute\("style"`).MatchString(strings.Join(lignes, "\n")) {
			t.Errorf("%s : style écrit depuis le JavaScript (utiliser des classes)", p)
		}
	}
}

func TestChartePasDeValeurBrute(t *testing.T) {
	prop := regexp.MustCompile(`(?m)^\s*[^/{}\n]*?\b(font-size|font-family|box-shadow|border-radius|transition|animation)\s*:\s*([^;]+);`)
	for _, p := range files(t, "static/css", ".css") {
		s := read(t, p)
		if path.Base(p) == "tokens.css" {
			continue
		}
		if couleur.MatchString(s) {
			t.Errorf("%s : couleur en dur (réserver tokens.css)", p)
		}
		for _, m := range prop.FindAllStringSubmatch(s, -1) {
			v := m[2]
			if strings.Contains(v, "var(") || strings.TrimSpace(v) == "inherit" || strings.TrimSpace(v) == "none" || strings.TrimSpace(v) == "0" {
				continue
			}
			t.Errorf("%s : %s: %s — utiliser un jeton", p, m[1], strings.TrimSpace(v))
		}
		if m := regexp.MustCompile(`font-family:\s*"([^"]+)"`).FindAllStringSubmatch(s, -1); len(m) > 0 {
			t.Errorf("%s : font-family en dur", p)
		}
	}
}

func TestCharteDeuxPolicesMax(t *testing.T) {
	s := read(t, "static/css/tokens.css")
	fam := map[string]bool{}
	for _, m := range regexp.MustCompile(`@font-face\s*\{\s*font-family:\s*"([^"]+)"`).FindAllStringSubmatch(s, -1) {
		fam[m[1]] = true
	}
	if len(fam) > 2 {
		t.Errorf("%d polices déclarées, 2 au maximum", len(fam))
	}
}

func TestCharteImages(t *testing.T) {
	for _, p := range files(t, "static", "") {
		l := strings.ToLower(p)
		if strings.HasPrefix(l[strings.LastIndexAny(l, `/\`)+1:], "app-") && strings.HasSuffix(l, ".png") {
			continue // seule exception : icônes d'application (iOS et Android n'acceptent pas le SVG sur l'écran d'accueil)
		}
		if strings.HasSuffix(l, ".png") || strings.HasSuffix(l, ".jpg") || strings.HasSuffix(l, ".jpeg") || strings.HasSuffix(l, ".gif") {
			t.Errorf("%s : image raster interdite (utiliser SVG ou WebP)", p)
		}
	}
	img := regexp.MustCompile(`<img\b[^>]*>`)
	for _, p := range files(t, "templates", ".html") {
		for _, tag := range img.FindAllString(read(t, p), -1) {
			for _, attr := range []string{"width=", "height=", "alt=", "loading="} {
				if !strings.Contains(tag, attr) {
					t.Errorf("%s : <img> sans %s : %s", p, attr, tag)
				}
			}
		}
	}
}

// La roue d'attente occupe le ::after du bouton : une règle plus précise (tableaux sur téléphone) ne doit pas l'effacer.
func TestRoueDAttenteVisible(t *testing.T) {
	b, err := assets.ReadFile("static/css/components.css")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range regexp.MustCompile(`[^{},]*\.btn-icone[^{},]*::after[^{]*\{`).FindAllString(string(b), -1) {
		if !strings.Contains(r, ":not(.est-charge)") {
			t.Errorf("règle qui efface la roue d'attente : %s", strings.TrimSpace(r))
		}
	}
}

func TestCharteBudgets(t *testing.T) {
	as, err := newAssets()
	if err != nil {
		t.Fatal(err)
	}
	budget := map[string]int{"css/app.css": 30 << 10, "js/app.js": 21 << 10}
	for logical, max := range budget {
		a := as.byName[strings.TrimPrefix(as.url[logical], "/static/")]
		if a == nil {
			t.Fatalf("%s absent", logical)
		}
		if len(a.gz) > max {
			t.Errorf("%s : %d octets compressés (budget %d)", logical, len(a.gz), max)
		}
	}
	fonts := 0
	for _, p := range files(t, "static/fonts", ".woff2") {
		fonts += len(read(t, p))
	}
	if fonts > 80<<10*2 {
		t.Errorf("polices : %d octets (budget %d)", fonts, 80<<10*2)
	}
}

func TestCharteAttributsAccessibles(t *testing.T) {
	for _, p := range files(t, "templates", ".html") {
		s := read(t, p)
		if regexp.MustCompile(`<button\b[^>]*\bstyle=`).MatchString(s) {
			t.Errorf("%s : bouton avec style", p)
		}
	}
}

// Règles de gabarit (audit du 13/12/2026) : valent pour tout élément futur.
func TestCharteGabarits(t *testing.T) {
	champ := regexp.MustCompile(`<input\b[^>]*>`)
	retour := regexp.MustCompile(`<p><a [^>]*>←`)
	destructif := regexp.MustCompile(`<button\b([^>]*)>\s*(Supprimer|Retirer|Bloquer)\s*</button>`)
	for _, p := range files(t, "templates", ".html") {
		s := read(t, p)
		if retour.MatchString(s) {
			t.Errorf("%s : lien de retour en texte brut, utiliser <a class=\"retour\">{{icon \"retour\"}}…</a>", p)
		}
		for _, m := range destructif.FindAllStringSubmatch(s, -1) {
			if !strings.Contains(m[1], "btn-danger") {
				t.Errorf("%s : bouton %q sans classe btn-danger", p, m[2])
			}
		}
		for _, i := range champ.FindAllString(s, -1) {
			if strings.Contains(i, `type="hidden"`) || strings.Contains(i, `type="checkbox"`) || strings.Contains(i, `type="radio"`) || strings.Contains(i, `type="submit"`) {
				continue
			}
			if !strings.Contains(i, "autocomplete=") {
				t.Errorf("%s : champ sans autocomplete : %s", p, i)
			}
		}
		if strings.Contains(s, "...") && !strings.Contains(s, "{{/*") {
			t.Errorf("%s : utiliser « … » plutôt que trois points", p)
		}
	}
}

// Focus visible, champs lisibles, texte sans séparateurs décoratifs (revue de design du 14/12/2026).
func TestCharteFocusEtLisibilite(t *testing.T) {
	outlineNone := regexp.MustCompile(`outline\s*:\s*(none|0)\b`)
	for _, p := range files(t, "static/css", ".css") {
		if outlineNone.MatchString(read(t, p)) {
			t.Errorf("%s : outline supprimé (le contour de focus doit rester visible)", p)
		}
	}
	tok := read(t, "static/css/tokens.css")
	rem := func(name string) float64 {
		m := regexp.MustCompile(`--` + name + `:\s*([0-9.]+)rem`).FindStringSubmatch(tok)
		if m == nil {
			t.Fatalf("jeton --%s absent ou pas en rem", name)
		}
		v, err := strconv.ParseFloat(m[1], 64)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if rem("texte-xs") < 0.75 {
		t.Error("--texte-xs sous 12 px")
	}
	if rem("texte-champ") < 1 {
		t.Error("--texte-champ sous 16 px : iOS zoomerait la page au focus d'un champ")
	}
	if !strings.Contains(read(t, "static/css/components.css"), "var(--texte-champ)") {
		t.Error("les champs de saisie doivent utiliser --texte-champ")
	}
}

// « → » est permis : il relie une valeur à celle qui la remplace (« 2550 → 2850 »).
func TestCharteTexteSansSeparateurDecoratif(t *testing.T) {
	for _, p := range files(t, "templates", ".html") {
		s := read(t, p)
		for _, bad := range []string{" · ", "←"} {
			if strings.Contains(s, bad) {
				t.Errorf("%s : %q interdit (une information par ligne ou par cellule : liste de définitions, virgule ou colonne)", p, bad)
			}
		}
	}
}

// Aucune longueur, durée ou taille écrite en dur hors de tokens.css : tout passe par un jeton (var(--…)).
// Seules les conditions de média (@media) et les valeurs sans unité ou relatives (0, 100 %, fr, deg, nombres) sont libres.
func TestCharteAucuneLongueurEnDur(t *testing.T) {
	brute := regexp.MustCompile(`(?:^|[\s(,:])-?\d*\.?\d+(?:rem|px|em|ch|vh|vw|dvh|svh|lh|ms)\b`)
	media := regexp.MustCompile(`@media[^{]*\{?`)
	for _, p := range files(t, "static/css", ".css") {
		if path.Base(p) == "tokens.css" {
			continue
		}
		for i, l := range strings.Split(read(t, p), "\n") {
			l = media.ReplaceAllString(l, "")
			l = regexp.MustCompile(`/\*.*?\*/`).ReplaceAllString(l, "")
			if m := brute.FindString(l); m != "" {
				t.Errorf("%s:%d : valeur en dur %q — créer un jeton dans tokens.css", p, i+1, strings.TrimSpace(m))
			}
		}
	}
}

// Les gabarits n'utilisent que des classes de la charte : pas de style, pas de couleur, pas de taille en attribut.
func TestCharteGabaritsSansDimensionEnDur(t *testing.T) {
	attr := regexp.MustCompile(`(?:^|[\s;"'{])(?:font-size|margin|padding|width|height|color|background)\s*:`)
	for _, p := range files(t, "templates", ".html") {
		if attr.MatchString(read(t, p)) {
			t.Errorf("%s : propriété CSS écrite dans un gabarit", p)
		}
	}
}

// ---- Révision du 16/12/2026 : espacements, alignements, infobulles, contrastes ----

// Espacement : l'écart entre deux éléments vient du conteneur (gap), jamais d'une marge posée sur un élément.
// Seules passent : la marge nulle (var(--e0)), « auto » (pousser un élément au bout d'une ligne) et une marge portant
// le commentaire « exception : raison » sur sa ligne. Pas de !important non plus (hors [hidden] et mouvement réduit) :
// il sert presque toujours à défaire une règle d'espacement trop large.
func TestCharteEspacementParLeConteneur(t *testing.T) {
	decl := regexp.MustCompile(`(?:^|[^a-z-])margin(?:-[a-z-]+)?\s*:\s*([^;}]+)`) // pas scroll-margin
	for _, p := range files(t, "static/css", ".css") {
		for i, l := range strings.Split(read(t, p), "\n") {
			if strings.Contains(l, "!important") && !strings.Contains(l, "[hidden]") && !strings.Contains(l, "prefers-reduced-motion") {
				t.Errorf("%s:%d : !important interdit (corriger la règle d'origine)", p, i+1)
			}
			if strings.Contains(l, "exception :") {
				continue
			}
			for _, m := range decl.FindAllStringSubmatch(l, -1) {
				for _, v := range strings.Fields(m[1]) {
					if v != "var(--e0)" && v != "auto" {
						t.Errorf("%s:%d : marge %q — utiliser le gap du conteneur, ou justifier par /* exception : … */", p, i+1, strings.TrimSpace(m[1]))
						break
					}
				}
			}
			if regexp.MustCompile(`>\s*\*\s*\+\s*\*`).MatchString(l) {
				t.Errorf("%s:%d : sélecteur « * + * » interdit (il décale les enfants des conteneurs en ligne)", p, i+1)
			}
		}
	}
	css := read(t, "static/css/components.css")
	for _, want := range []string{".card { display: flex; flex-direction: column; gap:", "button, .btn {\n  display: inline-flex; flex-direction: row; flex-wrap: nowrap; align-items: center; justify-content: center; gap:"} {
		if !strings.Contains(css, want) {
			t.Errorf("components.css : règle de structure absente : %q", want)
		}
	}
}

// Symboles : un bouton sans texte porte une infobulle (title) et un nom accessible ; un libellé enveloppe son champ.
func TestCharteSymbolesEtLibelles(t *testing.T) {
	tag := regexp.MustCompile(`<(?:button|a)\b[^>]*class="[^"]*\bbtn-icone\b[^"]*"[^>]*>`)
	seul := regexp.MustCompile(`<(span|th|td)\b([^>]*)>\s*\{\{icon[l]? "[^"]+"\}\}\s*(?:<span class="sr-only">[^<]*</span>\s*)?</(?:span|th|td)>`)
	for _, p := range files(t, "templates", ".html") {
		s := read(t, p)
		for _, b := range tag.FindAllString(s, -1) {
			if !strings.Contains(b, "title=") || !strings.Contains(b, "aria-label=") {
				t.Errorf("%s : bouton icône sans title ou aria-label : %s", p, b)
			}
		}
		for _, m := range seul.FindAllStringSubmatch(s, -1) {
			if !strings.Contains(m[2], "title=") && !strings.Contains(m[2], "puce") && !strings.Contains(m[2], "vignette") && !strings.Contains(m[2], "noimg") {
				t.Errorf("%s : symbole seul sans infobulle (title) : %s", p, m[0])
			}
		}
		if strings.Contains(s, "<label for=") {
			t.Errorf("%s : le libellé doit envelopper son champ (<label>Texte <input></label>), pas le précéder", p)
		}
		if strings.Contains(s, `class="court"`) || strings.Contains(s, "fil-retour") {
			t.Errorf("%s : pas de libellé abrégé à la main (le CSS rogne avec …) ni de bouton de retour dans le fil d'Ariane", p)
		}
	}
}

// Couleurs : chaque jeton sémantique est défini une seule fois (light-dark) et les contrastes sont calculés ici.
func TestCharteContrastes(t *testing.T) {
	tok := read(t, "static/css/tokens.css")
	hex := map[string]string{}
	for _, m := range regexp.MustCompile(`--(p-[a-z0-9-]+):\s*#([0-9a-fA-F]{6})`).FindAllStringSubmatch(tok, -1) {
		hex[m[1]] = m[2]
	}
	sem := map[string][2]string{}
	for _, m := range regexp.MustCompile(`--([a-z0-9-]+):\s*light-dark\(var\(--(p-[a-z0-9-]+)\),\s*var\(--(p-[a-z0-9-]+)\)\)`).FindAllStringSubmatch(tok, -1) {
		if _, dup := sem[m[1]]; dup {
			t.Errorf("--%s défini deux fois", m[1])
		}
		sem[m[1]] = [2]string{hex[m[2]], hex[m[3]]}
	}
	lum := func(h string) float64 {
		var l float64
		for i, k := range []float64{0.2126, 0.7152, 0.0722} {
			n, _ := strconv.ParseInt(h[i*2:i*2+2], 16, 64)
			c := float64(n) / 255
			if c <= 0.03928 {
				c /= 12.92
			} else {
				c = math.Pow((c+0.055)/1.055, 2.4)
			}
			l += k * c
		}
		return l
	}
	ratio := func(a, b string) float64 {
		x, y := lum(a), lum(b)
		if x < y {
			x, y = y, x
		}
		return (x + 0.05) / (y + 0.05)
	}
	check := func(fg, bg string, min float64) {
		f, okF := sem[fg]
		b, okB := sem[bg]
		if !okF || !okB || f[0] == "" || b[0] == "" {
			t.Fatalf("jeton --%s ou --%s absent (attendu : light-dark(var(--p-…), var(--p-…)))", fg, bg)
		}
		for i, th := range []string{"clair", "sombre"} {
			if r := ratio(f[i], b[i]); r < min {
				t.Errorf("contraste --%s sur --%s (%s) : %.2f, minimum %.1f", fg, bg, th, r, min)
			}
		}
	}
	for _, fg := range []string{"texte", "stockage-jaune", "stockage-orange", "stockage-rouge"} { // barres du stockage
		check(fg, "surface-2", 3)
	}
	for _, fg := range []string{"texte", "texte-discret", "accent", "succes", "attention", "danger", "info"} {
		check(fg, "surface", 4.5)
		check(fg, "fond", 4.5)
	}
	check("texte", "surface-2", 4.5)
	check("texte-discret", "surface-2", 4.5)
	check("sur-accent", "fond-accent", 4.5)
	check("sur-accent", "fond-accent-survol", 4.5)
	check("sur-danger", "fond-danger", 4.5)
	check("bordure-champ", "surface", 3)
}

// ---- Révision du 16/12/2026 (2) : tuiles, marque, tableaux alignés, fenêtres ----
func TestCharteTuilesTableauxFenetres(t *testing.T) {
	tuile := regexp.MustCompile(`class="card tuile[ "]`)
	for _, p := range files(t, "templates", ".html") {
		s := read(t, p)
		if n, m := len(tuile.FindAllString(s, -1)), strings.Count(s, `class="tuile-tete"`); n != m {
			t.Errorf("%s : %d tuile(s) pour %d en-tête(s) tuile-tete (icône et titre sur une ligne)", p, n, m)
		}
		for _, bad := range []string{"puce-l", "icone-stat", `<a class="nav-marque"`, `<a class="marque-mobile"`} {
			if strings.Contains(s, bad) {
				t.Errorf("%s : %q interdit (icône de tuile à la hauteur du titre ; la marque n'est pas un lien)", p, bad)
			}
		}
		if strings.Contains(s, "<details class=\"card\"") && strings.Count(s, "<table") > strings.Count(s, "table-alignee") {
			t.Errorf("%s : les tableaux des blocs dépliables doivent porter table-alignee", p)
		}
	}
	for _, p := range []string{"templates/profils.html", "templates/formats.html", "templates/saison.html", "templates/dossiers.html"} {
		if !strings.Contains(read(t, p), "table-alignee") {
			t.Errorf("%s : tableaux de même nature sans table-alignee (colonnes alignées d'un tableau à l'autre)", p)
		}
	}
	css := read(t, "static/css/components.css")
	for _, want := range []string{
		".tuile-tete { display: flex; align-items: center; justify-content: flex-start;",
		".tuile-tete > .icone { width: var(--taille-icone-titre); height: var(--taille-icone-titre);",
		".table-alignee { table-layout: fixed; }",
		"details.card[open] summary::before { rotate: 45deg; }",
		".tri.actif { color: var(--texte); }",
		"max-height: calc(var(--haut-ligne-fil) * var(--lignes-visibles))",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("components.css : règle de la charte absente : %q", want)
		}
	}
	if strings.Contains(css, `content: "+"`) {
		t.Error("components.css : un bloc dépliable se signale par une flèche, pas par un « + »")
	}
	js := read(t, "static/js/app.js")
	for _, want := range []string{"data-fenetre", "data-etapes", "data-partiel", "shiftKey", "data-defile"} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js : comportement de la charte absent : %s", want)
		}
	}
}

// Colonnes alignées d'un tableau à l'autre (charte, 9 ter) : dans un gabarit qui montre plusieurs tableaux, tous portent
// table-alignee et la même suite de largeurs de colonne. data-seule : tableau jamais affiché avec un autre (onglet).
func TestCharteTableauxAlignes(t *testing.T) {
	table := regexp.MustCompile(`(?s)<table([^>]*)>.*?</thead>`)
	th := regexp.MustCompile(`<th([^>]*)>`)
	larg := regexp.MustCompile(`\b(l-etroit|l-court|l-moyen|l-large|l-moitie|col-actions|col-coche)\b`)
	boucle := map[string]bool{"templates/notifications.html": true, "templates/media.html": true, "templates/profils.html": true}
	for _, p := range files(t, "templates", ".html") {
		s := read(t, p)
		var sigs []string
		for _, m := range table.FindAllStringSubmatch(s, -1) {
			if strings.Contains(m[1], "data-seule") {
				continue
			}
			sig := ""
			if strings.Contains(m[1], "table-alignee") {
				for _, c := range th.FindAllStringSubmatch(m[0], -1) {
					sig += "|" + larg.FindString(c[1])
				}
			}
			sigs = append(sigs, sig)
		}
		if len(sigs) < 2 && !boucle[p] {
			continue
		}
		for i, sig := range sigs {
			if sig == "" {
				t.Errorf("%s : tableau %d sans table-alignee alors que la page montre plusieurs tableaux", p, i+1)
			} else if sig != sigs[0] {
				t.Errorf("%s : tableau %d, colonnes %q différentes du premier %q (elles ne seraient pas alignées)", p, i+1, sig, sigs[0])
			}
		}
	}
	css := read(t, "static/css/components.css") + read(t, "static/css/layout.css")
	for _, want := range []string{".table-compacte th, .table-compacte td {", ".grille-points {", ".coupe { overflow-wrap: anywhere;", ".grille-2 { grid-template-columns: repeat(2, minmax(0, 1fr)); align-items: stretch; }"} {
		if !strings.Contains(css, want) {
			t.Errorf("règle de charte absente des feuilles de style : %s", want)
		}
	}
}

// Règles ajoutées en m16d : texte d'aide sur toute la largeur, cartes du téléphone, fenêtres, flèche des listes.
func TestCharteAidePleineLargeurEtCartesTelephone(t *testing.T) {
	css := read(t, "static/css/components.css")
	for _, sel := range []string{".aide {", ".bloc-tete p {"} {
		i := strings.Index(css, "\n"+sel)
		if i < 0 {
			t.Fatalf("règle %q absente", sel)
		}
		if rule := css[i : i+strings.Index(css[i:], "}")]; strings.Contains(rule, "max-width") {
			t.Errorf("%s : pas de largeur maximale sur un texte d'aide (retours à la ligne inutiles dans un conteneur large)", sel)
		}
	}
	for _, want := range []string{
		"table.stack td.col-actions { width: auto; flex: 1 0 100%; display: flex; flex-wrap: nowrap; justify-content: flex-start;",
		"table.stack td.col-actions .btn-icone[title]:not(.est-charge)::after { content: attr(title);",
		".fenetre-corps.fondu-haut.fondu-bas { mask-image:",
		"@media (max-width: 639px) { dialog, dialog.fenetre { max-height: var(--haut-dialogue-tel); } }",
		"background: var(--img-chevron) center / contain no-repeat;",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("règle attendue absente : %s", want)
		}
	}
	if i, j := strings.Index(css, "dialog.fenetre { padding"), strings.Index(css, "dialog, dialog.fenetre { max-height"); i < 0 || j < i {
		t.Error("la hauteur des fenêtres sur téléphone doit être déclarée après la hauteur générale, sinon elle est ignorée")
	}
}

// Une accolade perdue dans une feuille de style enferme toute la suite dans un @media : le téléphone reste beau, l'ordinateur non.
func TestCharteAccoladesEquilibrees(t *testing.T) {
	com := regexp.MustCompile(`(?s)/\*.*?\*/`)
	for _, p := range files(t, "static/css", ".css") {
		n := 0
		for i, l := range strings.Split(com.ReplaceAllStringFunc(read(t, p), func(c string) string { return strings.Repeat("\n", strings.Count(c, "\n")) }), "\n") {
			if n > 0 && path.Base(p) != "tokens.css" && strings.HasPrefix(l, "@media") {
				t.Errorf("%s:%d : @media ouvert dans un bloc resté ouvert", p, i+1)
				break
			}
			n += strings.Count(l, "{") - strings.Count(l, "}")
		}
		if n != 0 {
			t.Errorf("%s : %d accolade(s) non refermée(s)", p, n)
		}
	}
}

// Une fenêtre vient du bas : le glissement latéral d'une page ne doit jamais s'appliquer aux fenêtres qu'elle contient.
func TestCharteFenetresViennentDuBas(t *testing.T) {
	n := 0
	for i, l := range strings.Split(read(t, "static/css/components.css"), "\n") {
		if strings.HasPrefix(l, ".contenu") && strings.Contains(l, " > *") && strings.Contains(l, "animation:") {
			if n++; !strings.Contains(l, "dialog)") {
				t.Errorf("ligne %d : exclure dialog de l'animation de page", i+1)
			}
		}
	}
	if n < 5 {
		t.Errorf("%d animations de page trouvées, 5 attendues", n)
	}
}
