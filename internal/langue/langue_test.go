package langue

import (
	"os"
	"strings"
	"testing"
)

// Chaque langue nommée a son dessin dans drapeaux.svg.
func TestDrapeaux(t *testing.T) {
	b, err := os.ReadFile("../web/static/img/drapeaux.svg")
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range table {
		if !strings.Contains(string(b), `<symbol id="`+l.pays+`"`) {
			t.Errorf("%s : drapeau « %s » absent", l.nom, l.pays)
		}
	}
	for _, m := range []map[int]string{communs, series, films} {
		for id, n := range m {
			if n != "Originale" && Pays(n) == "" {
				t.Errorf("identifiant %d (%s) sans drapeau", id, n)
			}
		}
	}
	if Emoji("Arabe") != "🇸🇦" || Emoji("Catalan") != "" || Nom("pt-BR") != "Portugais" || Nom("ind") != "Indonésien" {
		t.Error(Emoji("Arabe"), Emoji("Catalan"), Nom("pt-BR"), Nom("ind"))
	}
	if ParID("movie", 26) != "Hindi" || ParID("series", 26) != "Arabe" {
		t.Error("identifiants des films et des séries confondus")
	}
}
