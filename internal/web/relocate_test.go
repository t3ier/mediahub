package web

import (
	"errors"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCopyThenSwitch(t *testing.T) {
	src, dst := filepath.Join(t.TempDir(), "a"), filepath.Join(t.TempDir(), "b")
	os.MkdirAll(filepath.Join(src, "S01"), 0o755)
	os.WriteFile(filepath.Join(src, "S01", "e1.mkv"), []byte("video"), 0o644)
	os.WriteFile(filepath.Join(src, "poster.jpg"), []byte("img"), 0o644)
	n, err := copyThenSwitch(src, dst)
	if err != nil || n != 2 {
		t.Fatalf("copie : %d fichier(s), %v", n, err)
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "S01", "e1.mkv")); string(b) != "video" {
		t.Fatal("contenu copié différent")
	}
	if _, err := os.Stat(filepath.Join(src, "S01", "e1.mkv")); err != nil {
		t.Fatal("copyThenSwitch ne supprime jamais l'original")
	}
	if _, err := os.Stat(dst + ".mh-copie"); err == nil {
		t.Fatal("dossier temporaire resté")
	}
}

// Changement de dossier d'un média : copie quand le renommage est impossible (autre disque), rien quand l'ancien dossier
// est injoignable.
func TestMediaMoveCopyAndUnreachable(t *testing.T) {
	e := setup(t)
	lib := t.TempDir()
	root := filepath.ToSlash(filepath.Join(lib, "Films"))
	old := filepath.Join(lib, "Ancien", "Film (2020)")
	os.MkdirAll(old, 0o755)
	os.WriteFile(filepath.Join(old, "film.mkv"), []byte("x"), 0o644)
	e.st.DB.Exec(`INSERT INTO arr_config(app,name,json) VALUES('sonarr','rootfolder','[]'),('radarr','rootfolder',?)`, `[{"path":"`+root+`"}]`)
	e.st.DB.Exec(`INSERT INTO media(id,kind,src_id,title,sort_title,path,monitored,raw) VALUES (1,'movie',10,'Film','film',?,1,'{}'),(2,'movie',20,'Absent','absent',?,1,'{}')`,
		old, filepath.Join(lib, "Disparu", "Absent (2021)"))
	e.body(t, e.login(t, "admin", "motdepasse-test"))
	tok := e.csrf(t, "/reglages/taches")
	e.st.DB.Exec(`INSERT INTO quality_profile(app,src_id,name,raw) VALUES('radarr',3,'VF','{}')`)
	move := func(id string) {
		e.body(t, mustPost(e, "/media/"+id+"/reglages", url.Values{"csrf": {tok}, "profil": {"3"}, "racine": {root}}))
	}
	pathOf := func(id int) (p string) {
		e.st.DB.QueryRow(`SELECT path FROM media WHERE id=?`, id).Scan(&p)
		return
	}

	// ancien dossier injoignable : base mise à jour, rien créé, rien déplacé
	move("2")
	if p := pathOf(2); !strings.HasSuffix(filepath.ToSlash(p), "Films/Absent (2021)") {
		t.Fatalf("chemin non mis à jour : %s", p)
	}
	if _, err := os.Stat(pathOf(2)); err == nil {
		t.Fatal("aucun dossier ne doit être créé quand l'ancien est injoignable")
	}

	// renommage impossible : copie en arrière-plan, puis suppression de l'original (ici modifiable)
	renameFn = func(string, string) error { return errors.New("cross-device") }
	defer func() { renameFn = os.Rename }()
	move("1")
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && !strings.HasSuffix(filepath.ToSlash(pathOf(1)), "Films/Film (2020)") {
		time.Sleep(20 * time.Millisecond)
	}
	if b, _ := os.ReadFile(filepath.Join(pathOf(1), "film.mkv")); string(b) != "x" {
		t.Fatalf("fichier non copié dans %s", pathOf(1))
	}
	for time.Now().Before(deadline) {
		if _, err := os.Stat(old); err != nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := os.Stat(old); err == nil {
		t.Fatal("original à supprimer après la copie (ancien disque modifiable)")
	}
}

// L'aide « lecture seule » donne les commandes à lancer sur le serveur, avec le chemin protégé par des apostrophes.
func TestAideEcriture(t *testing.T) {
	s := &Server{assets: &assetSet{url: map[string]string{"img/icones.svg": "/i.svg"}}}
	for _, why := range []refus{refusLectureSeule, refusDroits} {
		w := httptest.NewRecorder()
		s.aideEcriture(w, "/mnt/mon disque", why)
		b := w.Body.String()
		for _, want := range []string{`&#39;/mnt/mon disque&#39;`, "sudo ", `data-copie="cmd-1"`} {
			if !strings.Contains(b, want) {
				t.Errorf("aide %d sans %q : %s", why, want, b)
			}
		}
		if why == refusLectureSeule && !strings.Contains(b, `ReadWritePaths=-/mnt/mon\x20disque`) {
			t.Errorf("règle systemd absente : %s", b)
		}
		for i := 1; i <= strings.Count(b, `class="copie"`); i++ {
			id := fmt.Sprintf(`id="cmd-%d"`, i)
			if strings.Count(b, id) != 1 {
				t.Errorf("identifiant %s attendu une fois : %s", id, b)
			}
		}
	}
}
