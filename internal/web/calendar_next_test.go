package web

import (
	"strings"
	"testing"
	"time"
)

func TestAgendaHasNoDateLimit(t *testing.T) {
	e := setup(t)
	day := time.Now().AddDate(3, 0, 0)
	if _, err := e.st.DB.Exec(`UPDATE episode SET air_date=''`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.DB.Exec(`UPDATE media SET raw='{}' WHERE kind='movie'`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.DB.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,path,monitored,raw) VALUES(900,'series',900,'Plus tard','plus tard','/x',1,'{}')`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.DB.Exec(`INSERT INTO episode(media_id,src_id,season,number,title,air_date,monitored) VALUES(900,900,1,1,'Un',?,1)`, day.Format("2006-01-02")); err != nil {
		t.Fatal(err)
	}
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	resp, err := e.cli.Get(e.srv.URL + "/calendrier")
	if err != nil {
		t.Fatal(err)
	}
	if b := e.body(t, resp); !strings.Contains(b, "<strong>Plus tard</strong><span class=\"muted\">S01E01") || !strings.Contains(b, day.Format("02/01/2006")) {
		t.Fatal(b)
	}
}
