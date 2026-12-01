package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	MaxChatInputFiles     = 8
	MaxChatInputFileBytes = 8 << 20
)

type ChatInputFileInfo struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	MIMEType string `json:"mime_type"`
	Size     int    `json:"size"`
}

type ChatInputFile struct {
	ChatInputFileInfo
	Data []byte
}

func cleanAttachmentFileName(name string) string {
	name = strings.TrimSpace(filepath.Base(name))
	if name == "" || name == "." || name == ".." || len(name) > 200 || !utf8.ValidString(name) || strings.ContainsAny(name, `/\`) || strings.ContainsFunc(name, unicode.IsControl) {
		return "attachment.bin"
	}
	return name
}

func cleanUploadMIMEType(mimeType string) string {
	mimeType = strings.TrimSpace(mimeType)
	if semi := strings.IndexByte(mimeType, ';'); semi >= 0 {
		mimeType = strings.TrimSpace(mimeType[:semi])
	}
	if mimeType == "" || len(mimeType) > 120 || !utf8.ValidString(mimeType) || strings.ContainsFunc(mimeType, unicode.IsControl) || !strings.ContainsRune(mimeType, '/') {
		return "application/octet-stream"
	}
	return strings.ToLower(mimeType)
}

func (s *Store) SaveUploadedFile(owner, name, mimeType string, data []byte) (ChatInputFileInfo, error) {
	if owner == "" || len(data) > MaxChatInputFileBytes {
		return ChatInputFileInfo{}, ErrConflict
	}
	info := ChatInputFileInfo{
		ID:       ID(),
		Name:     cleanAttachmentFileName(name),
		MIMEType: cleanUploadMIMEType(mimeType),
		Size:     len(data),
	}
	tx, err := s.db.Begin()
	if err != nil {
		return ChatInputFileInfo{}, err
	}
	defer tx.Rollback()
	cutoff := time.Now().UTC().Add(-24 * time.Hour).Format("2006-01-02T15:04:05.000000000Z")
	if _, err := tx.Exec(`DELETE FROM uploaded_files WHERE bound_at='' AND created_at<?`, cutoff); err != nil {
		return ChatInputFileInfo{}, err
	}
	if _, err := tx.Exec(`INSERT INTO uploaded_files(id,owner,name,mime_type,data,created_at,bound_at) VALUES(?,?,?,?,?,?,?)`,
		info.ID, owner, info.Name, info.MIMEType, data, now(), ""); err != nil {
		return ChatInputFileInfo{}, err
	}
	return info, tx.Commit()
}

func (s *Store) ChatInputFile(id, owner string) (ChatInputFile, error) {
	var file ChatInputFile
	err := s.db.QueryRow(`SELECT id,name,mime_type,length(data),data FROM chat_input_files WHERE id=?`, id).
		Scan(&file.ID, &file.Name, &file.MIMEType, &file.Size, &file.Data)
	if err == nil {
		return file, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return file, err
	}
	err = s.db.QueryRow(`SELECT id,name,mime_type,length(data),data FROM group_message_files WHERE id=?`, id).
		Scan(&file.ID, &file.Name, &file.MIMEType, &file.Size, &file.Data)
	if err == nil {
		return file, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return file, err
	}
	err = s.db.QueryRow(`SELECT id,name,mime_type,length(data),data FROM uploaded_files WHERE id=? AND (bound_at<>'' OR owner=?)`, id, owner).
		Scan(&file.ID, &file.Name, &file.MIMEType, &file.Size, &file.Data)
	return file, err
}

func normalizeFileIDs(fileIDs []string) ([]string, error) {
	if len(fileIDs) > MaxChatInputFiles {
		return nil, ErrConflict
	}
	out := make([]string, 0, len(fileIDs))
	for _, id := range fileIDs {
		id = strings.TrimSpace(id)
		if id == "" || len(id) != 48 || slices.Contains(out, id) {
			return nil, ErrConflict
		}
		out = append(out, id)
	}
	return out, nil
}

func claimUploadedFilesTx(tx *sql.Tx, owner string, fileIDs []string) ([]ChatInputFile, error) {
	ids, err := normalizeFileIDs(fileIDs)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	files := make([]ChatInputFile, 0, len(ids))
	boundAt := now()
	for _, id := range ids {
		var file ChatInputFile
		var fileOwner, bound string
		err := tx.QueryRow(`SELECT id,owner,name,mime_type,data,bound_at FROM uploaded_files WHERE id=?`, id).
			Scan(&file.ID, &fileOwner, &file.Name, &file.MIMEType, &file.Data, &bound)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, ErrConflict
			}
			return nil, err
		}
		if bound != "" || (owner != "" && fileOwner != owner) {
			return nil, ErrConflict
		}
		file.Size = len(file.Data)
		if _, err := tx.Exec(`UPDATE uploaded_files SET bound_at=? WHERE id=?`, boundAt, id); err != nil {
			return nil, err
		}
		files = append(files, file)
	}
	return files, nil
}

func bindFilesToTaskTx(tx *sql.Tx, owner, taskID string, fileIDs []string) error {
	files, err := claimUploadedFilesTx(tx, owner, fileIDs)
	if err != nil {
		return err
	}
	for i, file := range files {
		if _, err := tx.Exec(`INSERT INTO chat_input_files(id,task_id,position,name,mime_type,data) VALUES(?,?,?,?,?,?)`,
			file.ID, taskID, i, file.Name, file.MIMEType, file.Data); err != nil {
			return err
		}
	}
	return nil
}

func bindFilesToGroupMessageTx(tx *sql.Tx, owner string, groupMessageID int64, fileIDs []string) error {
	files, err := claimUploadedFilesTx(tx, owner, fileIDs)
	if err != nil {
		return err
	}
	for i, file := range files {
		if _, err := tx.Exec(`INSERT INTO group_message_files(id,group_message_id,position,name,mime_type,data) VALUES(?,?,?,?,?,?)`,
			file.ID, groupMessageID, i, file.Name, file.MIMEType, file.Data); err != nil {
			return err
		}
	}
	return nil
}

func taskInputFilesEqualTx(tx *sql.Tx, taskID string, fileIDs []string) (bool, error) {
	ids, err := normalizeFileIDs(fileIDs)
	if err != nil {
		return false, err
	}
	rows, err := tx.Query(`SELECT id FROM chat_input_files WHERE task_id=? ORDER BY position`, taskID)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	var existing []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return false, err
		}
		existing = append(existing, id)
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	return slices.Equal(existing, ids), nil
}

func (s *Store) TaskInputFileInfos(taskID string) ([]ChatInputFileInfo, error) {
	rows, err := s.db.Query(`SELECT id,name,mime_type,length(data) FROM chat_input_files WHERE task_id=? ORDER BY position`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChatInputFileInfo
	for rows.Next() {
		var f ChatInputFileInfo
		if err := rows.Scan(&f.ID, &f.Name, &f.MIMEType, &f.Size); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Store) TaskInputFiles(taskID string) ([]ChatInputFile, error) {
	return s.taskInputFiles(taskID, 0)
}

func (s *Store) TaskInputFilePreviews(taskID string, maxBytes int) ([]ChatInputFile, error) {
	return s.taskInputFiles(taskID, maxBytes)
}

func (s *Store) taskInputFiles(taskID string, maxBytes int) ([]ChatInputFile, error) {
	rows, err := s.db.Query(`SELECT id,name,mime_type,length(data),
		CASE WHEN ?=0 THEN data ELSE substr(data,1,?) END
		FROM chat_input_files WHERE task_id=? ORDER BY position`, maxBytes, maxBytes, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChatInputFile
	for rows.Next() {
		var f ChatInputFile
		if err := rows.Scan(&f.ID, &f.Name, &f.MIMEType, &f.Size, &f.Data); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Store) groupMessageFileInfosBatch(msgIDs []int64) (map[int64][]ChatInputFileInfo, error) {
	placeholders, args := inPlaceholders(msgIDs)
	if placeholders == "" {
		return nil, nil
	}
	rows, err := s.db.Query(`SELECT group_message_id,id,name,mime_type,length(data) FROM group_message_files WHERE group_message_id IN (`+placeholders+`) ORDER BY group_message_id, position`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64][]ChatInputFileInfo)
	for rows.Next() {
		var msgID int64
		var f ChatInputFileInfo
		if err := rows.Scan(&msgID, &f.ID, &f.Name, &f.MIMEType, &f.Size); err != nil {
			return nil, err
		}
		out[msgID] = append(out[msgID], f)
	}
	return out, rows.Err()
}

func (s *Store) GroupMessageFiles(groupMessageID int64) ([]ChatInputFile, error) {
	rows, err := s.db.Query(`SELECT id,name,mime_type,length(data),data FROM group_message_files WHERE group_message_id=? ORDER BY position`, groupMessageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChatInputFile
	for rows.Next() {
		var f ChatInputFile
		if err := rows.Scan(&f.ID, &f.Name, &f.MIMEType, &f.Size, &f.Data); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}
