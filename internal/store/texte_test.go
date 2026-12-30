package store

import "testing"

func TestPlie(t *testing.T) {
	for in, want := range map[string]string{
		"L’Attaque du métro 123": "l attaque du metro 123",
		"L'atta":                 "l atta",
		"À la recherche…":        "a la recherche",
		"L.Attaque-du_Metro":     "l attaque du metro",
		"Cœur e\u0301te\u0301":   "coeur ete",
		"  ... ":                 "",
	} {
		if got := Plie(in); got != want {
			t.Errorf("%q : %q, attendu %q", in, got, want)
		}
	}
}
