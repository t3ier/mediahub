package match

import "testing"

// Une release qui ajoute l'année au titre de la série doit la retrouver, et seulement si c'est la bonne année.
func TestSeriesTitleWithYear(t *testing.T) {
	l := &Library{Series: []*Series{{ID: 1, Title: "House of the Dragon", Clean: "housedragon", Year: 2022, Alias: map[string]int{}}}}
	if s, _ := l.MatchSeries("House of the Dragon 2022", "", 0); s == nil {
		t.Fatal("série non reconnue avec son année")
	}
	if s, _ := l.MatchSeries("House of the Dragon 2019", "", 0); s != nil {
		t.Fatal("une autre année ne doit pas correspondre")
	}
}

// Un tracker nomme souvent la série par un titre alternatif suivi de l'année (« Titre.Original.2013.S02 ») : l'année
// se retire aussi devant un titre alternatif, et seulement si c'est celle de la série.
func TestAliasWithYear(t *testing.T) {
	l := &Library{Series: []*Series{
		{ID: 1, Title: "Série Une", Clean: "serieune", Year: 2013, Alias: map[string]int{"titreoriginal": -1}},
		{ID: 2, Title: "Série Deux", Clean: "seriedeux", Year: 2020, Alias: map[string]int{"memealias": -1}},
		{ID: 3, Title: "Série Trois", Clean: "serietrois", Year: 2020, Alias: map[string]int{"memealias": -1}},
	}}
	if s, how := l.MatchSeries("Titre Original 2013", "", 0); s == nil || s.ID != 1 || how != ByAlias {
		t.Fatalf("alias suivi de l'année non reconnu : %+v", s)
	}
	if s, _ := l.MatchSeries("Titre Original 2001", "", 0); s != nil {
		t.Fatal("une autre année ne doit pas correspondre")
	}
	if s, _ := l.MatchSeries("Meme Alias 2020", "", 0); s != nil {
		t.Fatal("alias porté par deux séries de la même année : ambigu")
	}
}

// Une saison porte souvent un nom (« Rising »), connu par un titre alternatif propre à cette saison. Un tracker l'accole
// à n'importe quel titre de la série, suivi de l'année de cette saison : « Titre.Rising.2013.S03 ».
func TestTitreEtNomDeSaison(t *testing.T) {
	var l Library
	for _, raw := range []string{`{"id":1,"title":"Fighting Spirit","cleanTitle":"fightingspirit","year":2000,"alternateTitles":[
		{"title":"Hajime no Ippo","sceneSeasonNumber":-1},{"title":"Hajime no Ippo Rising","sceneSeasonNumber":3},
		{"title":"Hajime no Ippo New Challenger","sceneSeasonNumber":2},{"title":"Hajime no Ippo S2","sceneSeasonNumber":2}]}`,
		`{"id":2,"title":"Autre","cleanTitle":"autre","year":2010}`} {
		if err := l.AddSeries([]byte(raw)); err != nil {
			t.Fatal(err)
		}
	}
	for _, title := range []string{"Fighting Spirit Rising 2013", "Fighting Spirit Rising", "Fighting Spirit New Challenger 2009", "Hajime no Ippo Rising 2013", "Hajime no Ippo 2000"} {
		if s, _ := l.MatchSeries(title, "", 0); s == nil || s.ID != 1 {
			t.Errorf("%q non rattaché : %+v", title, s)
		}
	}
	for _, title := range []string{"Fighting Spirit Returns 2013", "Fighting Spirit 2013", "Autre Rising", "Fighting Spirit S2 2013"} {
		if s, _ := l.MatchSeries(title, "", 0); s != nil {
			t.Errorf("%q rattaché à tort", title)
		}
	}
}

// Un titre alternatif de saison qui, nettoyé, se confond avec le titre de la série (« Titre A ») ne désigne aucune saison.
func TestSceneSeason(t *testing.T) {
	var l Library
	if err := l.AddSeries([]byte(`{"id":1,"title":"Tokyo Ghoul","cleanTitle":"tokyoghoul","year":2014,"alternateTitles":[
		{"title":"Tokyo Ghoul A","sceneSeasonNumber":2},{"title":"Tokyo Ghoul Re","sceneSeasonNumber":3}]}`)); err != nil {
		t.Fatal(err)
	}
	s := l.Series[0]
	for title, want := range map[string]int{"Tokyo Ghoul": 0, "Tokyo Ghoul 2014": 0, "Tokyo Ghoul Re": 3, "Tokyo Ghoul Re 2018": 3} {
		if got := s.SceneSeason(title); got != want {
			t.Errorf("%q : saison %d, attendu %d", title, got, want)
		}
	}
}

// Le titre affiché d'un film sert au rattachement même quand le titre nettoyé de sa fiche est celui d'une autre langue
// (« castleinsky » pour « Le Château dans le ciel ») et qu'aucun titre alternatif ne le reprend.
func TestTitreAfficheDuFilm(t *testing.T) {
	var lib Library
	if err := lib.AddMovie([]byte(`{"id":1,"title":"Le Château dans le ciel","cleanTitle":"castleinsky","year":1986,
		"alternateTitles":[{"title":"Laputa: Castle in the Sky"}]}`)); err != nil {
		t.Fatal(err)
	}
	for _, title := range []string{"Le Chateau dans le Ciel", "Castle in the Sky", "Laputa Castle in the Sky"} {
		if m, _ := lib.MatchMovie([]string{title}, 1986, "", 0); m == nil || m.ID != 1 {
			t.Errorf("%q : film non rattaché", title)
		}
	}
	if m, _ := lib.MatchMovie([]string{"Le Chateau dans le Ciel"}, 2005, "", 0); m != nil {
		t.Error("une autre année ne doit pas être rattachée")
	}
}
