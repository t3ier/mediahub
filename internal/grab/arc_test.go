package grab

import (
	"path/filepath"
	"testing"

	"mediahub/internal/importer"
	"mediahub/internal/store"
)

func TestArcNumberingAtImport(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	raw := `{"id":1,"title":"Bleach","alternateTitles":[{"title":"Bleach: Thousand-Year Blood War","sceneSeasonNumber":17}]}`
	if _, err := st.DB.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,path,monitored,raw) VALUES(1,'series',1,'Bleach','bleach','/x',1,?)`, raw); err != nil {
		t.Fatal(err)
	}
	for i, d := range []string{"2022-10-11", "2022-10-18", "2022-10-25", "2023-07-08", "2023-07-15"} {
		if _, err := st.DB.Exec(`INSERT INTO episode(media_id,src_id,season,number,title,air_date,monitored) VALUES(1,?,17,?,'t',?,1)`, i+1, i+1, d); err != nil {
			t.Fatal(err)
		}
	}
	s := &Service{DB: st.DB}
	var in importer.EpisodeInput
	s.arcNumbering(&in, 1, "Bleach: Thousand-Year Blood War S02E01", 17)
	for _, c := range []struct{ season, num, want int }{{2, 1, 4}, {1, 3, 3}, {17, 5, 5}} {
		season, eps, ok := in.Renumber(c.season, []int{c.num}, nil)
		if !ok || season != 17 || eps[0] != c.want {
			t.Errorf("S%02dE%02d : %d %v %v", c.season, c.num, season, eps, ok)
		}
	}
	var other importer.EpisodeInput
	s.arcNumbering(&other, 1, "Bleach: Thousand-Year Blood War S02E01", 2) // rangé ailleurs : inchangé
	if other.Renumber != nil {
		t.Error("un téléchargement rattaché à une autre saison ne doit pas être retraduit")
	}
}
