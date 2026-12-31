// Package store gère la base SQLite (pur Go, sans CGO) et ses migrations.
package store

import (
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed migrations/*.sql
var migrationsFS embed.FS

// Store enveloppe la base. Une seule connexion est ouverte : les écritures sont donc
// sérialisées (pas de SQLITE_BUSY entre le scheduler, l'UI et les imports).
type Store struct {
	DB   *sql.DB
	Path string
}

type User struct {
	ID           int64
	Name         string
	PasswordHash string
}

type Session struct {
	ID        string
	UserID    int64
	UserName  string
	CSRF      string
	Role      string // vide ou « admin » : tous les droits (accès local sans connexion compris)
	ExpiresAt time.Time
}

// Rôles des comptes.
const (
	RoleAdmin  = "admin"
	RoleMember = "membre"
)

type JobRun struct {
	Name   string
	At     time.Time
	OK     bool
	Detail string
}

var ErrNotFound = errors.New("introuvable")

// maxConns : connexions ouvertes à la fois (lectures en parallèle ; les écritures passent une par une).
const maxConns = 6

func Open(path string) (*Store, error) {
	// Plusieurs connexions : en WAL, les lectures ne se gênent pas et ne gênent pas l'écriture. Une seule écriture à la
	// fois ; les autres attendent leur tour (busy_timeout) au lieu d'échouer, et une transaction prend le verrou
	// d'écriture dès son début (_txlock=immediate) : sinon une lecture suivie d'une écriture échouait sans attendre.
	dsn := path + "?_txlock=immediate&_pragma=busy_timeout(120000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)" +
		// tris et tables temporaires en mémoire, 8 Mo de pages gardées (la base entière tient presque dedans)
		"&_pragma=temp_store(MEMORY)&_pragma=cache_size(-8000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(maxConns)
	db.SetMaxIdleConns(maxConns)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("ouverture de la base %s: %w", path, err)
	}
	s := &Store{DB: db, Path: path}
	if err := s.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	s.Analyze()
	return s, nil
}

func (s *Store) Close() error { return s.DB.Close() }

// Analyze refait les statistiques du planificateur de requêtes (un dixième de seconde pour une base de 30 Mo).
// « PRAGMA optimize » ne suffisait pas : il laissait des statistiques prises sur une table presque vide, et la lecture
// des épisodes d'une saison parcourait alors toute la table des fichiers pour chacun.
func (s *Store) Analyze() {
	_, _ = s.DB.Exec(`ANALYZE`)
}

func (s *Store) migrate() error {
	if _, err := s.DB.Exec(`CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at TEXT NOT NULL)`); err != nil {
		return err
	}
	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		return err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".sql") {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		v, err := strconv.Atoi(strings.SplitN(name, "_", 2)[0])
		if err != nil {
			return fmt.Errorf("migration %s: préfixe numérique attendu", name)
		}
		var n int
		if err := s.DB.QueryRow(`SELECT COUNT(*) FROM schema_migrations WHERE version = ?`, v).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			continue
		}
		body, err := migrationsFS.ReadFile("migrations/" + name)
		if err != nil {
			return err
		}
		tx, err := s.DB.Begin()
		if err != nil {
			return err
		}
		if _, err := tx.Exec(string(body)); err != nil {
			tx.Rollback()
			return fmt.Errorf("migration %s: %w", name, err)
		}
		if _, err := tx.Exec(`INSERT INTO schema_migrations(version, name, applied_at) VALUES (?, ?, ?)`,
			v, name, now()); err != nil {
			tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}
	return nil
}

// SchemaVersion renvoie la dernière migration appliquée.
func (s *Store) SchemaVersion() (int, error) {
	var v sql.NullInt64
	if err := s.DB.QueryRow(`SELECT MAX(version) FROM schema_migrations`).Scan(&v); err != nil {
		return 0, err
	}
	return int(v.Int64), nil
}

func now() string { return time.Now().UTC().Format(time.RFC3339) }

// --- utilisateurs ---

func (s *Store) UpsertUser(name, hash string) error {
	_, err := s.DB.Exec(`INSERT INTO user(name, password_hash, created_at) VALUES (?, ?, ?)
		ON CONFLICT(name) DO UPDATE SET password_hash = excluded.password_hash`, name, hash, now())
	return err
}

func (s *Store) UserByName(name string) (*User, error) {
	u := &User{}
	err := s.DB.QueryRow(`SELECT id, name, password_hash FROM user WHERE name = ?`, name).
		Scan(&u.ID, &u.Name, &u.PasswordHash)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return u, err
}

// --- sessions ---

func (s *Store) CreateSession(id, csrf string, userID int64, ttl time.Duration) error {
	t := time.Now().UTC()
	_, err := s.DB.Exec(`INSERT INTO session(id, user_id, csrf, created_at, expires_at) VALUES (?, ?, ?, ?, ?)`,
		id, userID, csrf, t.Format(time.RFC3339), t.Add(ttl).Format(time.RFC3339))
	return err
}

func (s *Store) SessionByID(id string) (*Session, error) {
	se := &Session{}
	var exp string
	err := s.DB.QueryRow(`SELECT s.id, s.user_id, u.name, u.role, s.csrf, s.expires_at
		FROM session s JOIN user u ON u.id = s.user_id WHERE s.id = ?`, id).
		Scan(&se.ID, &se.UserID, &se.UserName, &se.Role, &se.CSRF, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	se.ExpiresAt, err = time.Parse(time.RFC3339, exp)
	if err != nil {
		return nil, err
	}
	if time.Now().After(se.ExpiresAt) {
		s.DeleteSession(id)
		return nil, ErrNotFound
	}
	return se, nil
}

func (s *Store) DeleteSession(id string) error {
	_, err := s.DB.Exec(`DELETE FROM session WHERE id = ?`, id)
	return err
}

func (s *Store) PurgeSessions() error {
	_, err := s.DB.Exec(`DELETE FROM session WHERE expires_at < ?`, now())
	return err
}

// --- réglages et jobs ---

func (s *Store) Setting(key string) (string, bool, error) {
	var v string
	err := s.DB.QueryRow(`SELECT value FROM setting WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return v, err == nil, err
}

func (s *Store) SetSetting(key, value string) error {
	_, err := s.DB.Exec(`INSERT INTO setting(key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

func (s *Store) RecordJob(name string, ok bool, detail string) error {
	o := 0
	if ok {
		o = 1
	}
	_, err := s.DB.Exec(`INSERT INTO job_run(name, last_run, last_ok, last_detail) VALUES (?, ?, ?, ?)
		ON CONFLICT(name) DO UPDATE SET last_run = excluded.last_run, last_ok = excluded.last_ok, last_detail = excluded.last_detail`,
		name, now(), o, detail)
	return err
}

func (s *Store) Jobs() ([]JobRun, error) {
	rows, err := s.DB.Query(`SELECT name, last_run, last_ok, last_detail FROM job_run ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []JobRun
	for rows.Next() {
		var j JobRun
		var at string
		var ok int
		if err := rows.Scan(&j.Name, &at, &ok, &j.Detail); err != nil {
			return nil, err
		}
		j.At, _ = time.Parse(time.RFC3339, at)
		j.OK = ok == 1
		out = append(out, j)
	}
	return out, rows.Err()
}
