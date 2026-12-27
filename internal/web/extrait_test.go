package web

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestExtrait(t *testing.T) {
	if extrait(strings.Repeat("é", 250), 250) != "" {
		t.Error("250 caractères tiennent sans coupure")
	}
	got := extrait(strings.Repeat("été ", 100), 250)
	if n := utf8.RuneCountInString(got); n < 200 || n > 251 || !strings.HasSuffix(got, "été…") || !utf8.ValidString(got) {
		t.Errorf("extrait = %d %q", n, got)
	}
}
