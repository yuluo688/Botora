package store

import (
	"database/sql"
	"errors"
	"strings"
)

// SubmitInterjection persists a separate chat turn without changing the parent task.
// The returned boolean is true only for a newly claimed interjection.
func (s *Store) SubmitInterjection(bot, key, text, parent string) (Task, bool, error) {
	t, _, created, err := s.submitInterjection(bot, key, text, parent, 0)
	return t, created, err
}

// SubmitResumingInterjection atomically records the new message and resumes a
// waiting task. The caller must first exclude actual or pending human control.
// A retried request never resumes the parent a second time.
func (s *Store) SubmitResumingInterjection(bot, key, text string, parent Task) (Task, Task, bool, error) {
	if parent.Version < 1 {
		return Task{}, Task{}, false, ErrConflict
	}
	return s.submitInterjection(bot, key, text, parent.ID, parent.Version)
}

func (s *Store) submitInterjection(bot, key, text, parent string, resumeVersion int) (Task, Task, bool, error) {
	if strings.HasPrefix(key, "internal:") {
		return Task{}, Task{}, false, ErrConflict
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, Task{}, false, err
	}
	defer tx.Rollback()
	existing, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE client_request_id=?`, key))
	if err == nil {
		if existing.BotID != bot || existing.Goal != text || existing.Kind != KindChat {
			return Task{}, Task{}, false, ErrConflict
		}
		return existing, Task{}, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Task{}, Task{}, false, err
	}
	parentTask, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE id=? AND bot_id=? AND kind='chat'`, parent, bot))
	if err != nil {
		return Task{}, Task{}, false, err
	}
	if parentTask.State != "manual" && parentTask.State != "waiting_user" && parentTask.State != "running" {
		return Task{}, Task{}, false, ErrConflict
	}
	if resumeVersion > 0 && (parentTask.State != "waiting_user" || parentTask.Version != resumeVersion) {
		return Task{}, Task{}, false, ErrConflict
	}
	t, err := s.submitTx(tx, key, newChatTask(bot, text, ""))
	if err != nil {
		return Task{}, Task{}, false, err
	}
	if _, err = tx.Exec(`INSERT INTO chat_interjections(task_id,parent_task_id) VALUES(?,?)`, t.ID, parent); err != nil {
		return Task{}, Task{}, false, err
	}
	t.RunID = ID()
	t, err = transition(tx, t, "running", "正在回应插话")
	if err != nil {
		return Task{}, Task{}, false, err
	}
	if resumeVersion > 0 {
		parentTask, err = transition(tx, parentTask, "running", "已收到补充消息，正在重新观察页面并继续")
		if err != nil {
			return Task{}, Task{}, false, err
		}
	}
	if err := s.commitEvents(tx); err != nil {
		return Task{}, Task{}, false, err
	}
	return t, parentTask, true, nil
}

func (s *Store) InterjectionPrompts(parent string) ([]string, error) {
	rows, err := s.db.Query(`SELECT t.goal FROM chat_interjections i JOIN tasks t ON t.id=i.task_id WHERE i.parent_task_id=? ORDER BY t.created_at,t.rowid`, parent)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []string
	for rows.Next() {
		var text string
		if err := rows.Scan(&text); err != nil {
			return nil, err
		}
		result = append(result, text)
	}
	return result, rows.Err()
}

// SubmitIdleInterjection answers without starting a second browser session.
func (s *Store) SubmitIdleInterjection(bot, key, text string) (Task, bool, error) {
	if strings.HasPrefix(key, "internal:") {
		return Task{}, false, ErrConflict
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, false, err
	}
	defer tx.Rollback()
	existing, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE client_request_id=?`, key))
	if err == nil {
		if existing.BotID != bot || existing.Goal != text || existing.Kind != KindChat {
			return Task{}, false, ErrConflict
		}
		return existing, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Task{}, false, err
	}
	t, err := s.submitTx(tx, key, newChatTask(bot, text, ""))
	if err != nil {
		return Task{}, false, err
	}
	t.RunID = ID()
	t, err = transition(tx, t, "running", "正在回应插话；浏览器由人工控制")
	if err != nil {
		return Task{}, false, err
	}
	return t, true, s.commitEvents(tx)
}
