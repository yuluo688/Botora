package store

import (
	"context"
	"time"
)

func (s *Store) Password() (string, error) {
	var hash string
	err := s.db.QueryRow(`SELECT value FROM settings WHERE key='admin_password'`).Scan(&hash)
	return hash, err
}

func (s *Store) SetPassword(hash string) error {
	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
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
	if err := tx.Commit(); err != nil {
		return err
	}
	for owner := range s.sessionWatches {
		s.cancelSessionWatches(owner)
	}
	return nil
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
	err := s.readDB().QueryRow(`SELECT csrf FROM auth_sessions WHERE token_hash=? AND expires>?`, hash, time.Now().Unix()).Scan(&csrf)
	return csrf, err
}

func (s *Store) SessionDeadline(hash string) (time.Time, error) {
	var expires int64
	err := s.readDB().QueryRow(`SELECT expires FROM auth_sessions WHERE token_hash=? AND expires>?`, hash, time.Now().Unix()).Scan(&expires)
	return time.Unix(expires, 0), err
}

func (s *Store) ExtendSession(hash string, expires int64) error {
	return s.db.QueryRow(`UPDATE auth_sessions SET expires=max(expires,?) WHERE token_hash=? AND expires>? RETURNING expires`,
		expires, hash, time.Now().Unix()).Scan(new(int64))
}

func (s *Store) DeleteSession(hash string) error {
	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	_, err := s.db.Exec(`DELETE FROM auth_sessions WHERE token_hash=?`, hash)
	if err == nil {
		s.cancelSessionWatches(hash)
	}
	return err
}

// WatchSession binds a long-lived request to both expiry and explicit revocation.
func (s *Store) WatchSession(parent context.Context, owner string) (context.Context, context.CancelFunc, error) {
	s.sessionMu.Lock()
	defer s.sessionMu.Unlock()
	deadline, err := s.SessionDeadline(owner)
	if err != nil {
		return nil, nil, err
	}
	ctx, cancel := context.WithDeadline(parent, deadline)
	if s.sessionWatches == nil {
		s.sessionWatches = make(map[string]map[context.Context]context.CancelFunc)
	}
	watches := s.sessionWatches[owner]
	if watches == nil {
		watches = make(map[context.Context]context.CancelFunc)
		s.sessionWatches[owner] = watches
	}
	watches[ctx] = cancel
	return ctx, func() {
		cancel()
		s.sessionMu.Lock()
		defer s.sessionMu.Unlock()
		delete(s.sessionWatches[owner], ctx)
		if len(s.sessionWatches[owner]) == 0 {
			delete(s.sessionWatches, owner)
		}
	}, nil
}

func (s *Store) cancelSessionWatches(owner string) {
	for _, cancel := range s.sessionWatches[owner] {
		cancel()
	}
	delete(s.sessionWatches, owner)
}
