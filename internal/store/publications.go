package store

import (
	"database/sql"
	"time"
)

type Publication struct {
	ID      string `json:"id"`
	BotID   string `json:"bot_id"`
	Account string `json:"account_id"`
	Body    string `json:"text"`
	State   string `json:"state"`
	Version int    `json:"version"`
	Message string `json:"message"`
	PostID  string `json:"post_id,omitempty"`
	Created string `json:"created_at"`
	Source  string `json:"source_task"`
	Started int64  `json:"started_at,omitempty"`
}

const publicationColumns = `id,bot_id,account,body,state,version,message,post_id,created_at,source_task,started_at`

func scanPublication(row interface{ Scan(...any) error }) (p Publication, err error) {
	err = row.Scan(&p.ID, &p.BotID, &p.Account, &p.Body, &p.State, &p.Version, &p.Message, &p.PostID, &p.Created, &p.Source, &p.Started)
	return
}

func (s *Store) Publication(id string) (Publication, error) {
	return scanPublication(s.db.QueryRow(`SELECT `+publicationColumns+` FROM publications WHERE id=?`, id))
}

func (s *Store) Publications(task string) ([]Publication, error) {
	rows, err := s.db.Query(`SELECT `+publicationColumns+` FROM publications WHERE source_task=? ORDER BY created_at DESC,id DESC`, task)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Publication{}
	for rows.Next() {
		p, err := scanPublication(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, p)
	}
	return items, rows.Err()
}

func (s *Store) DraftPublication(source, account, body string) (Publication, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Publication{}, err
	}
	defer tx.Rollback()
	// One mutable approval record per task and account. A lost HTTP response
	// cannot create a second eligible publication for the same workflow.
	p, err := scanPublication(tx.QueryRow(`SELECT `+publicationColumns+` FROM publications WHERE source_task=? AND account=?`, source, account))
	if err == nil {
		if p.Body != body {
			return p, ErrConflict
		}
		return p, nil
	}
	if err != sql.ErrNoRows {
		return p, err
	}
	t, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE id=?`, source))
	if err != nil {
		return p, err
	}
	if (t.Kind != KindChat && t.Kind != KindChatBrowse) || t.State != "succeeded" {
		return p, ErrConflict
	}
	var authorizedRead bool
	if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM task_events WHERE task_id=? AND type=?)`, source, authorizedReadEvent).Scan(&authorizedRead); err != nil {
		return p, err
	}
	if authorizedRead {
		return p, ErrConflict
	}
	p = Publication{ID: ID(), BotID: t.BotID, Account: account, Body: body, State: "draft", Version: 1, Message: "等待逐条批准", Created: now(), Source: source}
	_, err = tx.Exec(`INSERT INTO publications(id,bot_id,account,body,state,version,message,post_id,created_at,source_task) VALUES(?,?,?,?,?,?,?,'',?,?)`, p.ID, p.BotID, p.Account, p.Body, p.State, p.Version, p.Message, p.Created, p.Source)
	if err != nil {
		return p, err
	}
	return p, tx.Commit()
}

func (s *Store) EditPublication(id string, version int, body string) (Publication, error) {
	return publicationChange(s.db.QueryRow(`UPDATE publications SET body=?,state='draft',version=version+1,approved_at=0,message='等待逐条批准' WHERE id=? AND version=? AND state IN ('draft','approved','rejected') RETURNING `+publicationColumns, body, id, version))
}

func (s *Store) ApprovePublication(id string, version int, account string, at time.Time) (Publication, error) {
	return publicationChange(s.db.QueryRow(`UPDATE publications SET state='approved',version=version+1,approved_at=?,message='已批准，等待发布' WHERE id=? AND version=? AND account=? AND state IN ('draft','rejected') AND NOT EXISTS(SELECT 1 FROM publications x WHERE x.account=? AND x.state='unknown') AND NOT EXISTS(SELECT 1 FROM publication_limits WHERE account=? AND retry_at>?) RETURNING `+publicationColumns, at.Unix(), id, version, account, account, account, at.Unix()))
}

func (s *Store) ClaimPublication(account string, at time.Time) (Publication, error) {
	return scanPublication(s.db.QueryRow(`UPDATE publications SET state='sending',version=version+1,started_at=?,message='正在向 X 提交；请勿重复发布' WHERE id=(SELECT id FROM publications WHERE account=? AND state='approved' AND approved_at>? ORDER BY approved_at,id LIMIT 1) AND NOT EXISTS(SELECT 1 FROM publications WHERE account=? AND state IN ('sending','unknown')) AND NOT EXISTS(SELECT 1 FROM publication_limits WHERE account=? AND retry_at>?) RETURNING `+publicationColumns, at.Unix(), account, at.Add(-5*time.Minute).Unix(), account, account, at.Unix()))
}

func (s *Store) ExpirePublications(at time.Time) error {
	_, err := s.db.Exec(`UPDATE publications SET state='draft',version=version+1,approved_at=0,message='批准已过期，请重新审核' WHERE state='approved' AND approved_at<=?`, at.Add(-5*time.Minute).Unix())
	return err
}

// A password replacement invalidates all outstanding approvals, even while
// the service is being brought up after an offline administrator change.
func revokePublicationApprovals(tx *sql.Tx, message string) error {
	_, err := tx.Exec(`UPDATE publications SET state='draft',version=version+1,approved_at=0,message=? WHERE state='approved'`, message)
	return err
}

func (s *Store) RecordPublication(p Publication, state, message, postID string, retryAt int64) (Publication, error) {
	if !(p.State == "sending" && (state == "published" || state == "unknown" || state == "rejected") || p.State == "unknown" && state == "published") || (state == "published") != (postID != "") {
		return p, ErrConflict
	}
	tx, err := s.db.Begin()
	if err != nil {
		return p, err
	}
	defer tx.Rollback()
	updated, err := publicationChange(tx.QueryRow(`UPDATE publications SET state=?,version=version+1,message=?,post_id=? WHERE id=? AND version=? AND state=? RETURNING `+publicationColumns, state, message, postID, p.ID, p.Version, p.State))
	if err != nil {
		return p, err
	}
	if retryAt > 0 {
		if _, err = tx.Exec(`INSERT INTO publication_limits(account,retry_at) VALUES(?,?) ON CONFLICT(account) DO UPDATE SET retry_at=MAX(retry_at,excluded.retry_at)`, p.Account, retryAt); err != nil {
			return p, err
		}
		// Never publish later based on an approval made before the rate limit.
		if _, err = tx.Exec(`UPDATE publications SET state='draft',version=version+1,approved_at=0,message='X 限流，冷却后请重新审核' WHERE account=? AND state='approved'`, p.Account); err != nil {
			return p, err
		}
	}
	if state == "unknown" {
		if _, err = tx.Exec(`UPDATE publications SET state='draft',version=version+1,approved_at=0,message='同账号有待核实操作；解除阻塞后需重新批准' WHERE account=? AND state='approved'`, p.Account); err != nil {
			return p, err
		}
	}
	return updated, tx.Commit()
}

func publicationChange(row *sql.Row) (Publication, error) {
	p, err := scanPublication(row)
	if err == sql.ErrNoRows {
		return p, ErrConflict
	}
	return p, err
}

func recoverPublications(tx *sql.Tx) error {
	if _, err := tx.Exec(`UPDATE publications SET state='unknown',version=version+1,message='服务停止时未取得回执，需核实；不会重发' WHERE state='sending'`); err != nil {
		return err
	}
	return revokePublicationApprovals(tx, "服务重启，旧批准已撤销")
}
