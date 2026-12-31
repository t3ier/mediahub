package store

import (
	"context"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// Une requête lancée pendant la lecture d'une autre ne bloque plus l'application.
func TestRequetePendantUneLecture(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for i := 0; i < 3; i++ {
		if err := s.SetSetting(fmt.Sprint("k", i), "v"); err != nil {
			t.Fatal(err)
		}
	}
	rows, err := s.DB.Query(`SELECT key FROM setting`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	n := 0
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k); err != nil {
			t.Fatal(err)
		}
		if err := s.DB.QueryRowContext(ctx, `SELECT value FROM setting WHERE key=?`, k).Scan(&v); err != nil {
			t.Fatalf("lecture pendant une lecture : %v", err)
		}
		if _, err := s.DB.ExecContext(ctx, `UPDATE setting SET value='w' WHERE key=?`, k); err != nil {
			t.Fatalf("écriture pendant une lecture : %v", err)
		}
		n++
	}
	if n != 3 {
		t.Fatalf("lignes lues : %d", n)
	}
}

// Des écritures simultanées (transactions comprises) attendent leur tour : aucune n'échoue, aucune n'est perdue.
func TestEcrituresSimultanees(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.DB.Exec(`CREATE TABLE compteur(id INTEGER PRIMARY KEY, n INTEGER NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO compteur VALUES(1,0)`); err != nil {
		t.Fatal(err)
	}
	const workers, turns = 8, 60
	var wg sync.WaitGroup
	errs := make(chan error, workers*turns)
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < turns; i++ {
				if i%2 == 0 { // lecture puis écriture dans une transaction : le cas qui échouait sans verrou pris dès le début
					tx, err := s.DB.Begin()
					if err != nil {
						errs <- err
						continue
					}
					var n int
					if err := tx.QueryRow(`SELECT n FROM compteur WHERE id=1`).Scan(&n); err != nil {
						errs <- err
					}
					if _, err := tx.Exec(`UPDATE compteur SET n=? WHERE id=1`, n+1); err != nil {
						errs <- err
					}
					if err := tx.Commit(); err != nil {
						errs <- err
					}
				} else if _, err := s.DB.Exec(`UPDATE compteur SET n=n+1 WHERE id=1`); err != nil {
					errs <- err
				}
				var x int
				if err := s.DB.QueryRow(`SELECT COUNT(*) FROM setting`).Scan(&x); err != nil {
					errs <- err
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Fatal("écriture simultanée : ", e)
	}
	var n int
	if err := s.DB.QueryRow(`SELECT n FROM compteur WHERE id=1`).Scan(&n); err != nil || n != workers*turns {
		t.Fatalf("compteur %d, attendu %d (%v)", n, workers*turns, err)
	}
}
