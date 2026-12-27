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
