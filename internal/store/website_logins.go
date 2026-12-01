package store

import (
	"context"
	"database/sql"
	"errors"
)

var ErrWebsiteLoginExists = errors.New("该登录页已有同名凭据")

type WebsiteLogin struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	LoginURL string `json:"login_url"`
	Origin   string `json:"-"`
	Revision int    `json:"revision"`
	BotID    string `json:"bot_id,omitempty"`
}

type SealedWebsiteLogin struct {
	WebsiteLogin
	Ciphertext []byte `json:"-"`
}

// Migrated credentials retain their original Bot's scope.
const availableWebsiteLogin = `(legacy_bot_id='' OR legacy_bot_id=?)`

func (s *Store) WebsiteLogins(ctx context.Context) ([]WebsiteLogin, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,name,login_url,revision,legacy_bot_id FROM website_logins ORDER BY name,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	logins := []WebsiteLogin{}
	for rows.Next() {
		var l WebsiteLogin
		if err := rows.Scan(&l.ID, &l.Name, &l.LoginURL, &l.Revision, &l.BotID); err != nil {
			return nil, err
		}
		logins = append(logins, l)
	}
	return logins, rows.Err()
}

func (s *Store) HasWebsiteLogin(ctx context.Context, botID string) bool {
	var exists bool
	_ = s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM website_logins WHERE `+availableWebsiteLogin+`)`, botID).Scan(&exists)
	return exists
}

func (s *Store) HasWebsiteLoginOrigin(ctx context.Context, botID, origin string) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM website_logins WHERE origin=? AND `+availableWebsiteLogin+`)`, origin, botID).Scan(&exists)
	return exists, err
}

func scanWebsiteLogin(row interface{ Scan(...any) error }) (SealedWebsiteLogin, error) {
	var l SealedWebsiteLogin
	err := row.Scan(&l.ID, &l.Name, &l.LoginURL, &l.Origin, &l.Revision, &l.BotID, &l.Ciphertext)
	return l, err
}

const sealedWebsiteLoginColumns = `id,name,login_url,origin,revision,legacy_bot_id,ciphertext`

func (s *Store) WebsiteLoginByID(ctx context.Context, id string) (SealedWebsiteLogin, error) {
	return scanWebsiteLogin(s.db.QueryRowContext(ctx, `SELECT `+sealedWebsiteLoginColumns+` FROM website_logins WHERE id=?`, id))
}

func (s *Store) WebsiteLoginsForPage(ctx context.Context, botID, loginURL, credentialID string) ([]SealedWebsiteLogin, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+sealedWebsiteLoginColumns+`
		FROM website_logins WHERE login_url=? AND (?='' OR id=?) AND `+availableWebsiteLogin+`
		AND EXISTS(SELECT 1 FROM bots WHERE id=? AND archived=0)
		ORDER BY name,id`, loginURL, credentialID, credentialID, botID, botID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var logins []SealedWebsiteLogin
	for rows.Next() {
		login, err := scanWebsiteLogin(rows)
		if err != nil {
			return nil, err
		}
		logins = append(logins, login)
	}
	return logins, rows.Err()
}

func (s *Store) SaveWebsiteLogin(ctx context.Context, l SealedWebsiteLogin) (WebsiteLogin, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return WebsiteLogin{}, err
	}
	defer tx.Rollback()
	l.BotID = ""
	if l.Revision > 0 {
		err := tx.QueryRowContext(ctx, `SELECT legacy_bot_id FROM website_logins WHERE id=? AND revision=?`, l.ID, l.Revision).Scan(&l.BotID)
		if errors.Is(err, sql.ErrNoRows) {
			return WebsiteLogin{}, ErrConflict
		}
		if err != nil {
			return WebsiteLogin{}, err
		}
	}
	var duplicate bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM website_logins
		WHERE name=? AND login_url=? AND id<>? AND legacy_bot_id=?)`, l.Name, l.LoginURL, l.ID, l.BotID).Scan(&duplicate); err != nil {
		return WebsiteLogin{}, err
	}
	if duplicate {
		return WebsiteLogin{}, ErrWebsiteLoginExists
	}
	if l.Revision == 0 {
		_, err = tx.ExecContext(ctx, `INSERT INTO website_logins(id,name,login_url,origin,ciphertext,revision)
			VALUES(?,?,?,?,?,1)`, l.ID, l.Name, l.LoginURL, l.Origin, l.Ciphertext)
	} else {
		var result sql.Result
		result, err = tx.ExecContext(ctx, `UPDATE website_logins SET name=?,login_url=?,origin=?,ciphertext=?,revision=revision+1
			WHERE id=? AND revision=?`, l.Name, l.LoginURL, l.Origin, l.Ciphertext, l.ID, l.Revision)
		if err == nil {
			err = vaultEntryChanged(result)
		}
	}
	if err != nil {
		return WebsiteLogin{}, err
	}
	l.Revision++
	return l.WebsiteLogin, tx.Commit()
}

func (s *Store) DeleteWebsiteLogin(ctx context.Context, id string, revision int) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM website_logins WHERE id=? AND revision=?`, id, revision)
	if err != nil {
		return err
	}
	return vaultEntryChanged(res)
}

func vaultEntryChanged(result sql.Result) error {
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		err = ErrConflict
	}
	return err
}
