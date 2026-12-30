package web

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"mediahub/internal/search"
)

// refusingSearcher : une recherche automatique sans release acceptable, qui note son résultat comme la vraie.
type refusingSearcher struct {
	fakeSearcher
	note func()
}

func (f *refusingSearcher) AutoSearch(context.Context, search.Target) (int, int, []error) {
	f.note()
	return 0, 0, nil
}

// « Dernier résultat » : le téléchargement lancé s'il est en file, sinon la recherche la plus récente (pas la plus
// précise), sinon « Pas encore cherché », sans rien deviner.
func TestDernierResultat(t *testing.T) {
	fs := &refusingSearcher{}
	e := setup(t, func(d *Deps) { d.Search = fs })
	fs.note = func() {
		if _, err := e.st.DB.Exec(`INSERT INTO search_result VALUES(2,0,0,'Releases refusées : 6. Motif principal : langue','2099-01-01T10:00:00Z')`); err != nil {
			t.Error(err)
		}
	}
	if _, err := e.st.DB.Exec(`
		INSERT INTO media(id,kind,src_id,title,sort_title,path,monitored,raw) VALUES
		 (1,'movie',10,'En File','en file','/a',1,'{}'),
		 (2,'movie',20,'Pas Sorti','pas sorti','/b',1,'{"minimumAvailability":"released","digitalRelease":"2099-01-01"}'),
		 (3,'series',30,'Serie','serie','/c',1,'{}');
		INSERT INTO episode(media_id,src_id,season,number,title,air_date,monitored) VALUES (3,1,1,1,'Un','2020-01-01',1);
		INSERT INTO download(kind,media_src_id,title,indexer,info_hash,category,state,grabbed_at) VALUES ('movie',10,'En.File','Idx','aa','c','downloading','2026-12-30T10:00:00Z');
		INSERT INTO search_result VALUES (1,0,0,'ECHEC','2026-12-30T09:00:00Z'),(3,1,1,'ANCIEN','2026-12-01T09:00:00Z'),(3,1,0,'RECENT','2026-12-30T09:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	page := func() string {
		resp, err := e.cli.Get(e.srv.URL + "/activite?onglet=manquants")
		if err != nil {
			t.Fatal(err)
		}
		return e.body(t, resp)
	}
	b := page()
	for _, w := range []string{"Téléchargement lancé", "Pas encore cherché", "RECENT"} {
		if !strings.Contains(b, w) {
			t.Errorf("absent : %s", w)
		}
	}
	for _, w := range []string{"ECHEC", "ANCIEN"} {
		if strings.Contains(b, w) {
			t.Errorf("ne doit pas apparaître : %s", w)
		}
	}
	// le message de la recherche automatique dit la même chose que « Dernier résultat »
	resp, err := e.cli.PostForm(e.srv.URL+"/media/2/recherche/auto", url.Values{"csrf": {e.csrf(t, "/activite?onglet=manquants")}})
	if err != nil {
		t.Fatal(err)
	}
	e.body(t, resp)
	if loc, _ := url.QueryUnescape(resp.Header.Get("Location")); !strings.Contains(loc, "Releases refusées : 6. Motif principal : langue") {
		t.Errorf("message : %s", loc)
	}
	if !strings.Contains(page(), "Releases refusées : 6") {
		t.Error("dernier résultat non mis à jour")
	}
}
