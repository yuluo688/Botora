package store

import (
	"crypto/sha256"
	"database/sql"
	"fmt"
	"strings"
	"unicode/utf8"
)

func migrateDesktop(tx *sql.Tx) error {
	_, err := tx.Exec(`CREATE TABLE desktop_notes(task_id TEXT PRIMARY KEY REFERENCES tasks(id), content TEXT, digest TEXT);
PRAGMA user_version=7;`)
	return err
}

func (s *Store) SubmitDesktop(bot, key, goal string) (Task, error) {
	return s.submitDesktop(bot, "internal:desktop:"+bot+":"+key, goal, false)
}

func (s *Store) SubmitChatDesktop(bot, key, goal string) (Task, error) {
	if strings.HasPrefix(key, "internal:") {
		return Task{}, ErrConflict
	}
	return s.submitDesktop(bot, key, goal, true)
}

func (s *Store) submitDesktop(bot, key, goal string, automate bool) (Task, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	t, err := submitTx(tx, key, Task{BotID: bot, Goal: goal, Kind: KindDesktop, Automate: automate})
	if err != nil {
		return t, err
	}
	if _, err = tx.Exec(`INSERT INTO desktop_notes(task_id) VALUES(?) ON CONFLICT DO NOTHING`, t.ID); err != nil {
		return t, err
	}
	return t, s.commitTaskAndEvents(tx)
}

func (s *Store) CompleteDesktop(id string, version int, content string) (Task, error) {
	if len(content) > 8192 || !utf8.ValidString(content) || strings.ContainsRune(content, 0) {
		return Task{}, ErrConflict
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	t, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE id=?`, id))
	if err != nil {
		return t, err
	}
	wanted, message := "pausing", "已读取交还后的编辑器内容，文本可下载"
	if t.Automate {
		wanted, message = "running", "已核对隔离编辑器文本，产物可下载"
	}
	if t.Kind != KindDesktop || t.State != wanted || t.Version != version || (t.Automate && strings.TrimSpace(content) == "") {
		return t, ErrConflict
	}
	if _, err = tx.Exec(`UPDATE desktop_notes SET content=?,digest=? WHERE task_id=?`, content, fmt.Sprintf("%x", sha256.Sum256([]byte(content))), id); err != nil {
		return t, err
	}
	if t.Automate {
		if err := appendChatReply(tx, id, "已在隔离文本编辑器中写入并核对文本，可下载结果。"); err != nil {
			return t, err
		}
	}
	t, err = transition(tx, t, "succeeded", message)
	if err != nil {
		return t, err
	}
	return t, s.commitTaskAndEvents(tx)
}

type DesktopNote struct {
	Text   string `json:"text"`
	SHA256 string `json:"sha256"`
}

func (s *Store) DesktopNote(id string) (n DesktopNote, err error) {
	err = s.db.QueryRow(`SELECT content,digest FROM desktop_notes WHERE task_id=? AND digest IS NOT NULL`, id).Scan(&n.Text, &n.SHA256)
	return
}
