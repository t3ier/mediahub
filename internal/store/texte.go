package store

import (
	"database/sql/driver"
	"strings"
	"unicode"

	"modernc.org/sqlite"
)

var accents = func() map[rune]string {
	m := map[rune]string{'œ': "oe", 'æ': "ae", 'ß': "ss", 'ø': "o", 'ł': "l"}
	for from, to := range map[string]string{"àáâãäåā": "a", "ç": "c", "èéêëē": "e", "ìíîïī": "i", "ñ": "n", "òóôõöō": "o", "ùúûüū": "u", "ýÿ": "y"} {
		for _, r := range from {
			m[r] = to
		}
	}
	return m
}()

// Plie ramène un texte à sa forme de recherche : minuscules, sans accents, chaque suite de signes (apostrophe droite ou
// courbe, tiret, point…) remplacée par une espace. « L'atta » trouve ainsi « L’Attaque du métro 123 ».
func Plie(s string) string {
	var b strings.Builder
	space := false
	for _, r := range strings.ToLower(s) {
		switch {
		case unicode.Is(unicode.Mn, r): // accent écrit à part
		case unicode.IsLetter(r) || unicode.IsNumber(r):
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			space = false
			if t, ok := accents[r]; ok {
				b.WriteString(t)
			} else {
				b.WriteRune(r)
			}
		default:
			space = true
		}
	}
	return b.String()
}

// plie(texte) en SQL : la même règle que Plie.
func init() {
	sqlite.MustRegisterDeterministicScalarFunction("plie", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		switch v := args[0].(type) {
		case string:
			return Plie(v), nil
		case []byte:
			return Plie(string(v)), nil
		}
		return "", nil
	})
}
