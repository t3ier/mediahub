package grab

import "testing"

func TestLanguagesEtSousTitres(t *testing.T) {
	if g := languageLabel("movie", "[2,1,8]"); g != "Français, Anglais, Japonais" {
		t.Fatal("plusieurs langues attendues :", g)
	}
	if g := SubtitleLabel("One_Piece_1169_VOSTFR", ""); g != "Français" {
		t.Fatal(g)
	}
	if g := SubtitleLabel("Film.2024.MULTi.1080p", ""); g != "" {
		t.Fatal("aucun sous-titre annoncé :", g)
	}
	if g := SubtitleLabel("x VOSTFR", "eng/fre/eng"); g != "Anglais, Français" {
		t.Fatal("pistes du fichier prioritaires, sans doublon :", g)
	}
}
