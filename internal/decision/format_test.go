package decision

import (
	"testing"
	"time"
)

// Tests synthétiques (aucune donnée privée) : exécutés aussi en intégration continue.

func cfSpec(impl string, negate, required bool, value string) string {
	b := "false"
	if negate {
		b = "true"
	}
	r := "false"
	if required {
		r = "true"
	}
	return `{"implementation":"` + impl + `","negate":` + b + `,"required":` + r + `,"fields":[{"name":"value","value":` + value + `}]}`
}

func cfFormat(t *testing.T, specs ...string) *Format {
	t.Helper()
	body := `{"id":1,"name":"t","specifications":[`
	for i, s := range specs {
		if i > 0 {
			body += ","
		}
		body += s
	}
	f, err := ParseFormat([]byte(body + `]}`))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestFormatGroupingRules(t *testing.T) {
	title := func(re string, neg, req bool) string {
		return cfSpec("ReleaseTitleSpecification", neg, req, `"`+re+`"`)
	}
	rel := Release{Title: "Show.S01E01.MULTi.1080p.WEB-DL-GRP", Group: "GRP", Source: 3, Resolution: 1080, Languages: []int{2}}
	cases := []struct {
		name  string
		specs []string
		want  bool
	}{
		{"une spécification qui correspond", []string{title("multi", false, false)}, true},
		{"aucune ne correspond", []string{title("remux", false, false)}, false},
		{"au moins une du groupe suffit", []string{title("remux", false, false), title("multi", false, false)}, true},
		{"required qui échoue invalide le groupe même si une autre correspond", []string{title("remux", false, true), title("multi", false, false)}, false},
		{"required qui réussit", []string{title("multi", false, true), title("remux", false, false)}, true},
		{"negate inverse", []string{title("remux", true, false)}, true},
		{"negate inverse aussi un succès", []string{title("multi", true, false)}, false},
		{"les groupes de types différents sont tous exigés (titre ok, résolution ko)",
			[]string{title("multi", false, false), cfSpec("ResolutionSpecification", false, false, "2160")}, false},
		{"types différents tous satisfaits",
			[]string{title("multi", false, false), cfSpec("ResolutionSpecification", false, false, "1080"), cfSpec("SourceSpecification", false, false, "3")}, true},
		{"regex avec lookahead (non supporté par RE2)", []string{title(`^(?=.*multi)(?=.*1080p).+`, false, false)}, true},
		{"insensible à la casse", []string{title("MULTI", false, false)}, true},
		{"groupe de release", []string{cfSpec("ReleaseGroupSpecification", false, false, `"^(GRP)$"`)}, true},
		{"groupe inconnu ne correspond jamais", []string{cfSpec("ReleaseGroupSpecification", false, false, `".*"`)}, true},
		{"langue présente", []string{cfSpec("LanguageSpecification", false, false, "2")}, true},
		{"langue absente", []string{cfSpec("LanguageSpecification", false, false, "8")}, false},
	}
	for _, c := range cases {
		if got := cfFormat(t, c.specs...).Matches(rel, nil); got != c.want {
			t.Errorf("%s: %v, attendu %v", c.name, got, c.want)
		}
	}
	// groupe de release vide : une regex n'est pas évaluée (jamais de correspondance)
	noGroup := rel
	noGroup.Group = ""
	if cfFormat(t, cfSpec("ReleaseGroupSpecification", false, false, `".*"`)).Matches(noGroup, nil) {
		t.Error("un groupe inconnu ne doit correspondre à aucune regex")
	}
}

func TestFormatOriginalLanguageAndFilename(t *testing.T) {
	orig := cfFormat(t, cfSpec("LanguageSpecification", false, false, "-2"))
	if !orig.Matches(Release{Languages: []int{8}, OriginalLanguage: 8}, nil) {
		t.Error("« Original » doit correspondre à la langue originale du média")
	}
	if orig.Matches(Release{Languages: []int{2}, OriginalLanguage: 8}, nil) {
		t.Error("« Original » ne doit pas correspondre à une autre langue")
	}
	// un format « titre » teste aussi le nom du fichier
	f := cfFormat(t, cfSpec("ReleaseTitleSpecification", false, false, `"tiny"`))
	if !f.Matches(Release{Title: "Show.S01E01", Filename: "Show - A Tiny Line.mkv"}, nil) {
		t.Error("le nom de fichier doit être testé par les formats de titre")
	}
	if f.Matches(Release{Title: "Show.S01E01"}, nil) {
		t.Error("sans nom de fichier ni mot, pas de correspondance")
	}
}

func TestFormatRegexTimeout(t *testing.T) {
	f := cfFormat(t, cfSpec("ReleaseTitleSpecification", false, false, `"^(a+)+$"`))
	var st Stats
	start := time.Now()
	got := f.Matches(Release{Title: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa!"}, &st)
	if got || st.Timeouts == 0 {
		t.Errorf("retour arrière catastrophique : correspondance %v, timeouts %d", got, st.Timeouts)
	}
	if time.Since(start) > 5*time.Second {
		t.Errorf("le timeout n'a pas borné la durée: %v", time.Since(start))
	}
}

func TestParseFormatErrors(t *testing.T) {
	if _, err := ParseFormat([]byte(`{"name":"x","specifications":[{"implementation":"AlienSpecification","fields":[{"name":"value","value":1}]}]}`)); err == nil {
		t.Error("une spécification inconnue doit être refusée plutôt qu'ignorée")
	}
	if _, err := ParseFormat([]byte(`{"name":"x","specifications":[` + cfSpec("ReleaseTitleSpecification", false, false, `"("`) + `]}`)); err == nil {
		t.Error("une regex invalide doit être signalée")
	}
}

func TestAggregateLanguagesBranches(t *testing.T) {
	fn := LanguageFuncs{
		Parse: func(s string) []int {
			if s == "Le Titre Francais" {
				return []int{2}
			}
			return []int{0}
		},
		Normalize:   func(s string) string { return s },
		HasMultiple: func(s string) bool { return s == "multi" },
	}
	base := LanguageInput{Parsed: []int{0}, MediaKnown: true, OriginalLanguage: 8, ReleaseTokens: "x", ReleaseTitle: "x"}
	cases := []struct {
		name string
		in   func(LanguageInput) LanguageInput
		want []int
	}{
		{"inconnue : langue originale", func(i LanguageInput) LanguageInput { return i }, []int{8}},
		{"langue du titre conservée", func(i LanguageInput) LanguageInput { i.Parsed = []int{2}; return i }, []int{2}},
		{"média inconnu : langues du titre telles quelles", func(i LanguageInput) LanguageInput { i.MediaKnown = false; return i }, []int{0}},
		{"langues de l'indexeur prioritaires", func(i LanguageInput) LanguageInput { i.ReleaseLanguages = []int{1}; return i }, []int{1}},
		{"multiLanguages remplace Unknown", func(i LanguageInput) LanguageInput {
			i.ReleaseTitle = "multi"
			i.IndexerMultiLanguages = []int{2, 1}
			return i
		}, []int{2, 1}},
		{"multiLanguages complète les langues trouvées", func(i LanguageInput) LanguageInput {
			i.Parsed = []int{1}
			i.ReleaseTitle = "multi"
			i.IndexerMultiLanguages = []int{2, 1}
			return i
		}, []int{1, 2}},
		{"multiLanguages ignoré sans « multi » dans le titre", func(i LanguageInput) LanguageInput {
			i.IndexerMultiLanguages = []int{2}
			return i
		}, []int{8}},
		{"« Original » remplacé par la langue originale", func(i LanguageInput) LanguageInput { i.Parsed = []int{LangOriginal}; return i }, []int{8}},
		{"« Original » déjà présent : ajoute Unknown", func(i LanguageInput) LanguageInput { i.Parsed = []int{LangOriginal, 8}; return i }, []int{8, 0}},
		{"langue du titre du média retirée du titre de release", func(i LanguageInput) LanguageInput {
			i.Parsed = []int{2}
			i.MediaTitles = []string{"Le Titre Francais"}
			i.ReleaseTokens = "Le Titre Francais"
			return i
		}, []int{8}},
	}
	for _, c := range cases {
		got := AggregateLanguages(c.in(base), fn)
		if !equalInts(got, c.want) {
			t.Errorf("%s: %v, attendu %v", c.name, got, c.want)
		}
	}
}
