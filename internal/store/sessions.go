package store

import (
	"time"
)

func (s *Store) Password() (string, error) {
	var hash string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key='admin_password'`).Scan(&hash)
	return hash, err
}

func (s *Store) SetPassword(hash string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`INSERT OR REPLACE INTO settings VALUES('admin_password',?)`, hash); err != nil {
		return err
	}
	if _, err = tx.Exec(`DELETE FROM auth_sessions`); err != nil {
		return err
	}
	if err = revokePublicationApprovals(tx, "管理员密码已更新，旧批准已撤销"); err != nil {
		return err
	}
	return tx.Commit()
}

// InitPassword only succeeds once, even with simultaneous setup requests.
func (s *Store) InitPassword(hash string) error {
	result, err := s.db.Exec(`INSERT INTO settings VALUES('admin_password',?) ON CONFLICT(key) DO NOTHING`, hash)
	if err != nil {
		return err
	}
	if changed, err := result.RowsAffected(); err != nil {
		return err
	} else if changed != 1 {
		return ErrConflict
	}
	return nil
}

func (s *Store) AddSession(hash, csrf string, expires int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec(`DELETE FROM auth_sessions WHERE expires<=?`, time.Now().Unix()); err != nil {
		return err
	}
	if _, err = tx.Exec(`INSERT INTO auth_sessions VALUES(?,?,?)`, hash, csrf, expires); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Session(hash string) (string, error) {
	var csrf string
	err := s.db.QueryRow(`SELECT csrf FROM auth_sessions WHERE token_hash=? AND expires>?`, hash, time.Now().Unix()).Scan(&csrf)
	return csrf, err
}

func (s *Store) SessionDeadline(hash string) (time.Time, error) {
	var expires int64
	err := s.db.QueryRow(`SELECT expires FROM auth_sessions WHERE token_hash=? AND expires>?`, hash, time.Now().Unix()).Scan(&expires)
	return time.Unix(expires, 0), err
}

func (s *Store) DeleteSession(hash string) error {
	_, err := s.db.Exec(`DELETE FROM auth_sessions WHERE token_hash=?`, hash)
	return err
}
