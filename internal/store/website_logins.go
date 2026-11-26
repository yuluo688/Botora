package store

import (
	"context"
	"database/sql"
	"errors"
)

var ErrWebsiteLoginExists = errors.New("该 Bot 已为这个登录页保存凭据")

type WebsiteLogin struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	BotID       string `json:"bot_id"`
	BotName     string `json:"bot_name"`
	BotArchived bool   `json:"bot_archived"`
	LoginURL    string `json:"login_url"`
	Origin      string `json:"-"`
	Revision    int    `json:"revision"`
}

type SealedWebsiteLogin struct {
	WebsiteLogin
	Ciphertext []byte `json:"-"`
}

func (s *Store) WebsiteLogins(ctx context.Context) ([]WebsiteLogin, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT l.id,l.name,l.bot_id,b.name,b.archived,l.login_url,l.revision
		FROM website_logins l JOIN bots b ON b.id=l.bot_id ORDER BY l.name,l.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	logins := []WebsiteLogin{}
	for rows.Next() {
		var l WebsiteLogin
		if err := rows.Scan(&l.ID, &l.Name, &l.BotID, &l.BotName, &l.BotArchived, &l.LoginURL, &l.Revision); err != nil {
			return nil, err
		}
		logins = append(logins, l)
	}
	return logins, rows.Err()
}

func (s *Store) HasWebsiteLogin(ctx context.Context, botID string) bool {
	var exists bool
	_ = s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM website_logins WHERE bot_id=?)`, botID).Scan(&exists)
	return exists
}

func (s *Store) HasWebsiteLoginOrigin(ctx context.Context, botID, origin string) (bool, error) {
	var exists bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM website_logins WHERE bot_id=? AND origin=?)`, botID, origin).Scan(&exists)
	return exists, err
}

func scanWebsiteLogin(row *sql.Row) (SealedWebsiteLogin, error) {
	var l SealedWebsiteLogin
	err := row.Scan(&l.ID, &l.Name, &l.BotID, &l.LoginURL, &l.Origin, &l.Revision, &l.Ciphertext)
	return l, err
}

const sealedWebsiteLoginColumns = `l.id,l.name,l.bot_id,l.login_url,l.origin,l.revision,l.ciphertext`

func (s *Store) WebsiteLoginByID(ctx context.Context, id string) (SealedWebsiteLogin, error) {
	return scanWebsiteLogin(s.db.QueryRowContext(ctx, `SELECT `+sealedWebsiteLoginColumns+` FROM website_logins l WHERE id=?`, id))
}

func (s *Store) WebsiteLoginForBot(ctx context.Context, botID, loginURL string) (SealedWebsiteLogin, error) {
	return scanWebsiteLogin(s.db.QueryRowContext(ctx, `SELECT `+sealedWebsiteLoginColumns+`
		FROM website_logins l JOIN bots b ON b.id=l.bot_id WHERE l.bot_id=? AND l.login_url=? AND b.archived=0`, botID, loginURL))
}

func (s *Store) SaveWebsiteLogin(ctx context.Context, l SealedWebsiteLogin) (WebsiteLogin, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return WebsiteLogin{}, err
	}
	defer tx.Rollback()
	if err := tx.QueryRowContext(ctx, `SELECT name FROM bots WHERE id=? AND archived=0`, l.BotID).Scan(&l.BotName); err != nil {
		return WebsiteLogin{}, err
	}
	var duplicate bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM website_logins WHERE bot_id=? AND login_url=? AND id<>?)`,
		l.BotID, l.LoginURL, l.ID).Scan(&duplicate); err != nil {
		return WebsiteLogin{}, err
	}
	if duplicate {
		return WebsiteLogin{}, ErrWebsiteLoginExists
	}
	if l.Revision == 0 {
		_, err = tx.ExecContext(ctx, `INSERT INTO website_logins(id,name,bot_id,login_url,origin,ciphertext,revision)
			VALUES(?,?,?,?,?,?,1)`, l.ID, l.Name, l.BotID, l.LoginURL, l.Origin, l.Ciphertext)
	} else {
		var result sql.Result
		result, err = tx.ExecContext(ctx, `UPDATE website_logins SET name=?,bot_id=?,login_url=?,origin=?,ciphertext=?,revision=revision+1
			WHERE id=? AND revision=?`, l.Name, l.BotID, l.LoginURL, l.Origin, l.Ciphertext, l.ID, l.Revision)
		if err == nil {
			err = websiteLoginChanged(result)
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
	return websiteLoginChanged(res)
}

func websiteLoginChanged(result sql.Result) error {
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		err = ErrConflict
	}
	return err
}
