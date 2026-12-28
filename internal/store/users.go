package store

import (
	"errors"
	"strings"
)

// Account : un compte, sans son mot de passe.
type Account struct {
	ID         int64
	Name, Role string
}

var (
	ErrLastAdmin = errors.New("il faut garder au moins un administrateur")
	ErrNameTaken = errors.New("ce nom est déjà pris")
)

func (s *Store) Accounts() ([]Account, error) {
	rows, err := s.DB.Query(`SELECT id, name, role FROM user ORDER BY name COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Account
	for rows.Next() {
		var a Account
		if err := rows.Scan(&a.ID, &a.Name, &a.Role); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) AddAccount(name, hash, role string) error {
	_, err := s.DB.Exec(`INSERT INTO user(name, password_hash, created_at, role) VALUES (?, ?, ?, ?)`, name, hash, now(), role)
	if err != nil && strings.Contains(err.Error(), "UNIQUE") {
		return ErrNameTaken
	}
	return err
}

// otherAdmin : il reste un administrateur sans compter ce compte. La condition est dans la même requête que
// l'écriture : deux demandes simultanées ne peuvent pas retirer les deux derniers.
const otherAdmin = `(role<>'admin' OR EXISTS(SELECT 1 FROM user o WHERE o.role='admin' AND o.id<>user.id))`

func (s *Store) SetRole(id int64, role string) error {
	q := `UPDATE user SET role=? WHERE id=?`
	if role != RoleAdmin {
		q += ` AND ` + otherAdmin
	}
	res, err := s.DB.Exec(q, role, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrLastAdmin
	}
	return nil
}

// SetPassword change le mot de passe et ferme toutes les sessions du compte, sauf « keep ».
func (s *Store) SetPassword(id int64, hash, keep string) error {
	if _, err := s.DB.Exec(`UPDATE user SET password_hash=? WHERE id=?`, hash, id); err != nil {
		return err
	}
	_, err := s.DB.Exec(`DELETE FROM session WHERE user_id=? AND id<>?`, id, keep)
	return err
}

func (s *Store) DeleteAccount(id int64) error {
	res, err := s.DB.Exec(`DELETE FROM user WHERE id=? AND `+otherAdmin, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrLastAdmin
	}
	_, err = s.DB.Exec(`DELETE FROM session WHERE user_id=?`, id)
	return err
}
