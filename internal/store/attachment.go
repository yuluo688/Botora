package store

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

type AttachmentInfo struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

type TaskAttachmentInfo struct {
	AttachmentInfo
	Position int `json:"position"`
}

// ChatAttachment represents a Bot reply attachment ready to commit or downloaded.
// Staged holds an uncommitted disk-backed temp file when streaming large files;
// Data is retained only for small in-memory text or unit-test attachments.
type ChatAttachment struct {
	Name   string
	Size   int64
	Data   []byte
	Staged *StagedMedia
}

// ByteSize returns the attachment byte length regardless of whether it is in memory or disk-staged.
func (c *ChatAttachment) ByteSize() int64 {
	if c == nil {
		return 0
	}
	if c.Staged != nil {
		return c.Staged.Size
	}
	if c.Size > 0 {
		return c.Size
	}
	return int64(len(c.Data))
}

func cleanAttachmentName(name string) bool {
	return name != "" && len(name) <= 240 && utf8.ValidString(name) && filepath.Base(name) == name &&
		!strings.ContainsAny(name, `/\`) && !strings.ContainsFunc(name, unicode.IsControl)
}

// StageAttachmentFromReader streams an outgoing Bot reply attachment to disk without loading it into RAM.
func (s *Store) StageAttachmentFromReader(name string, r io.Reader, sizeHint int64) (*ChatAttachment, error) {
	if !cleanAttachmentName(name) {
		return nil, ErrConflict
	}
	staged, err := s.stageMediaTemp(r, sizeHint, s.limits.BotAttachmentMaxBytes)
	if err != nil {
		return nil, err
	}
	return &ChatAttachment{Name: name, Size: staged.Size, Staged: staged}, nil
}

func (s *Store) saveChatAttachmentAt(tx *sql.Tx, task string, index int, file *ChatAttachment) (string, error) {
	if file == nil || !cleanAttachmentName(file.Name) || file.ByteSize() > s.limits.BotAttachmentMaxBytes {
		return "", ErrConflict
	}
	var key string
	var size int64
	if file.Staged != nil {
		var err error
		key, err = s.promoteStagedMedia(file.Staged)
		if err != nil {
			return "", err
		}
		size = file.Staged.Size
	} else {
		var err error
		key, err = s.writeMediaBytes(file.Data, s.limits.BotAttachmentMaxBytes)
		if err != nil {
			return "", err
		}
		size = int64(len(file.Data))
	}
	if _, err := tx.Exec(`INSERT INTO chat_attachments(task_id,position,name,size_bytes,storage_key) VALUES(?,?,?,?,?)`,
		task, index, file.Name, size, key); err != nil {
		return key, err
	}
	return key, nil
}

// OpenChatAttachmentAt opens the Bot output attachment at index as a streaming disk file.
func (s *Store) OpenChatAttachmentAt(bot, task string, index int) (AttachmentInfo, *os.File, error) {
	var info AttachmentInfo
	if index < 0 || index >= s.limits.BotAttachmentMaxCount {
		return info, nil, sql.ErrNoRows
	}
	var key string
	query := `SELECT a.name,a.size_bytes,a.storage_key FROM chat_attachments a JOIN tasks t ON t.id=a.task_id WHERE t.bot_id=? AND t.id=? AND a.position=? AND `
	if index == 0 {
		query += `t.state IN ('succeeded','failed')`
	} else {
		query += `t.state='succeeded'`
	}
	err := s.db.QueryRow(query, bot, task, index).Scan(&info.Name, &info.Size, &key)
	if err != nil {
		return info, nil, err
	}
	f, err := s.openMedia(key)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return info, nil, sql.ErrNoRows
		}
		return info, nil, err
	}
	return info, f, nil
}

// OpenChatAttachment opens the primary (position 0) Bot output attachment for streaming.
func (s *Store) OpenChatAttachment(bot, task string) (AttachmentInfo, *os.File, error) {
	return s.OpenChatAttachmentAt(bot, task, 0)
}

func (s *Store) ChatAttachmentAt(bot, task string, index int) (ChatAttachment, error) {
	info, f, err := s.OpenChatAttachmentAt(bot, task, index)
	if err != nil {
		return ChatAttachment{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, s.limits.BotAttachmentMaxBytes+1))
	if err != nil {
		return ChatAttachment{}, err
	}
	if int64(len(data)) > s.limits.BotAttachmentMaxBytes {
		return ChatAttachment{}, ErrTooLarge
	}
	return ChatAttachment{Name: info.Name, Size: info.Size, Data: data}, nil
}

func (s *Store) ChatAttachment(bot, task string) (ChatAttachment, error) {
	return s.ChatAttachmentAt(bot, task, 0)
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
		SELECT a.position, a.name, a.size_bytes
		FROM chat_attachments a
		JOIN target t ON t.id = a.task_id
		WHERE (a.position = 0 OR t.state = 'succeeded') AND a.position BETWEEN 0 AND ?
		ORDER BY a.position`, task, bot, s.limits.BotAttachmentMaxCount-1)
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
