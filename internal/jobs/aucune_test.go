package jobs

import (
	"context"
	"testing"
	"time"

	"mediahub/internal/grab"
	"mediahub/internal/search"
)

// Des releases acceptables dont aucune n'est téléchargée : le dernier résultat de recherche dit pourquoi.
func TestRaisonAucunTelechargement(t *testing.T) {
	r := newRunner(t, time.Now(), "")
	if _, err := r.Store.DB.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,path,monitored,raw) VALUES(1,'series',7,'Série','serie','/x',1,'{}')`); err != nil {
		t.Fatal(err)
	}
	tg := search.Target{Kind: "series", SrcID: 7}
	msg := func() (m string) {
		_ = r.Store.DB.QueryRow(`SELECT message FROM search_result WHERE media_id=1 AND season=0 AND episode=0`).Scan(&m)
		return m
	}
	_, vide := grab.WithSkips(context.Background())
	r.noteNone(tg, 1, 0, vide)
	if msg() != "" {
		t.Fatalf("aucune raison connue : rien à écrire, lu %q", msg())
	}
	_, skips := grab.WithSkips(context.Background())
	skips.Note("release déjà téléchargée")
	r.noteNone(tg, 1, 1, skips)
	if msg() != "" {
		t.Fatalf("un téléchargement lancé : rien à écrire, lu %q", msg())
	}
	r.noteNone(tg, 2, 0, skips)
	if want := "Releases acceptables : 2, aucune téléchargée : release déjà téléchargée"; msg() != want {
		t.Fatalf("lu %q, attendu %q", msg(), want)
	}
}
