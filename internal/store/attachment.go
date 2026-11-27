package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

type AttachmentInfo struct {
	Name string `json:"name"`
	Size int    `json:"size"`
}

type TaskAttachmentInfo struct {
	AttachmentInfo
	Position int `json:"position"`
}
type ChatAttachment struct {
	Name string
	Data []byte
}

const MaxChatAttachments = 4
const MaxChatAttachmentBytes = 8 << 20

func saveChatAttachmentAt(tx *sql.Tx, task string, index int, file ChatAttachment) error {
	if file.Name == "" || len(file.Name) > 240 || !utf8.ValidString(file.Name) || filepath.Base(file.Name) != file.Name || strings.ContainsAny(file.Name, `/\`) || strings.ContainsFunc(file.Name, unicode.IsControl) || len(file.Data) > 8<<20 {
		return ErrConflict
	}
	var err error
	if index == 0 {
		_, err = tx.Exec(`INSERT INTO chat_attachments(task_id,name,data) VALUES(?,?,?)`, task, file.Name, file.Data)
	} else {
		_, err = tx.Exec(`INSERT INTO chat_attachment_extras(task_id,position,name,data) VALUES(?,?,?,?)`, task, index, file.Name, file.Data)
	}
	return err
}

func (s *Store) ChatAttachmentAt(bot, task string, index int) (ChatAttachment, error) {
	if index == 0 {
		return s.ChatAttachment(bot, task)
	}
	var file ChatAttachment
	if index < 1 || index >= MaxChatAttachments {
		return file, sql.ErrNoRows
	}
	err := s.db.QueryRow(`SELECT a.name,a.data FROM chat_attachment_extras a JOIN tasks t ON t.id=a.task_id WHERE t.bot_id=? AND t.id=? AND a.position=? AND t.state='succeeded'`, bot, task, index).Scan(&file.Name, &file.Data)
	return file, err
}

func (s *Store) ChatAttachment(bot, task string) (ChatAttachment, error) {
	var file ChatAttachment
	err := s.db.QueryRow(`SELECT a.name,a.data FROM chat_attachments a JOIN tasks t ON t.id=a.task_id WHERE t.bot_id=? AND t.id=? AND t.state IN ('succeeded','failed')`, bot, task).Scan(&file.Name, &file.Data)
	return file, err
}

func (s *Store) TaskAttachmentInfos(ctx context.Context, bot, task string) ([]TaskAttachmentInfo, error) {
	rows, err := s.db.QueryContext(ctx, `
		WITH target AS (
			SELECT id, state FROM tasks
			WHERE id = ? AND bot_id = ? AND state IN ('succeeded', 'failed')
			AND NOT EXISTS (
				SELECT 1 FROM chat_messages WHERE task_id = tasks.id AND role = 'assistant' AND deleted = 1
			)
			AND NOT EXISTS (
				SELECT 1 FROM group_messages WHERE task_id = tasks.id AND sender_type = 'bot' AND deleted = 1
			)
		)
		SELECT 0 AS position, a.name, length(a.data) FROM chat_attachments a JOIN target t ON t.id = a.task_id
		UNION ALL
		SELECT a.position, a.name, length(a.data) FROM chat_attachment_extras a JOIN target t ON t.id = a.task_id
		WHERE t.state = 'succeeded' AND a.position BETWEEN 1 AND ?
		ORDER BY position`, task, bot, MaxChatAttachments-1)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var files []TaskAttachmentInfo
	for rows.Next() {
		var file TaskAttachmentInfo
		if err := rows.Scan(&file.Position, &file.Name, &file.Size); err != nil {
			return nil, err
		}
		files = append(files, file)
	}
	return files, rows.Err()
}
