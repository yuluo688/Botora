package store

import (
	"bytes"
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type ChatInputFileInfo struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	MIMEType   string `json:"mime_type"`
	Size       int64  `json:"size"`
	StorageKey string `json:"-"`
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

// SaveUploadedFile stores an uploaded file payload via disk-backed streaming storage.
func (s *Store) SaveUploadedFile(owner, name, mimeType string, data []byte) (ChatInputFileInfo, error) {
	return s.SaveUploadedFileFromReader(owner, name, mimeType, bytes.NewReader(data), int64(len(data)))
}

// SaveUploadedFileFromReader streams an uploaded chat file to disk without buffering it in RAM.
func (s *Store) SaveUploadedFileFromReader(owner, name, mimeType string, r io.Reader, sizeHint int64) (ChatInputFileInfo, error) {
	if owner == "" {
		return ChatInputFileInfo{}, ErrConflict
	}
	key, written, err := s.writeMediaFromReader(r, sizeHint, s.limits.ChatInputFileMaxBytes)
	if err != nil {
		return ChatInputFileInfo{}, err
	}
	committed := false
	defer func() {
		if !committed {
			s.deleteMediaKeys(key)
		}
	}()

	info := ChatInputFileInfo{
		ID:         ID(),
		Name:       cleanAttachmentFileName(name),
		MIMEType:   cleanUploadMIMEType(mimeType),
		Size:       written,
		StorageKey: key,
	}
	tx, err := s.db.Begin()
	if err != nil {
		return ChatInputFileInfo{}, err
	}
	defer tx.Rollback()

	cutoff := expiredUploadCutoff()
	expiredKeys, err := collectStorageKeysTx(tx, `SELECT storage_key FROM uploaded_files WHERE bound_at='' AND created_at<?`, cutoff)
	if err != nil {
		return ChatInputFileInfo{}, err
	}
	if _, err := tx.Exec(`DELETE FROM uploaded_files WHERE bound_at='' AND created_at<?`, cutoff); err != nil {
		return ChatInputFileInfo{}, err
	}
	if _, err := tx.Exec(`INSERT INTO uploaded_files(id,owner,name,mime_type,size_bytes,storage_key,created_at,bound_at) VALUES(?,?,?,?,?,?,?,?)`,
		info.ID, owner, info.Name, info.MIMEType, info.Size, info.StorageKey, now(), ""); err != nil {
		return ChatInputFileInfo{}, err
	}
	if err := tx.Commit(); err != nil {
		return ChatInputFileInfo{}, err
	}
	committed = true
	s.deleteMediaKeys(expiredKeys...)
	return info, nil
}

// OpenChatInputFile resolves metadata and opens the disk file stream for a chat or group input attachment.
func (s *Store) OpenChatInputFile(id, owner string) (ChatInputFileInfo, *os.File, error) {
	info, err := s.lookupChatInputFileInfo(id, owner)
	if err != nil {
		return ChatInputFileInfo{}, nil, err
	}
	f, err := s.openMedia(info.StorageKey)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ChatInputFileInfo{}, nil, sql.ErrNoRows
		}
		return ChatInputFileInfo{}, nil, err
	}
	return info, f, nil
}

func (s *Store) lookupChatInputFileInfo(id, owner string) (ChatInputFileInfo, error) {
	var file ChatInputFileInfo
	err := s.db.QueryRow(`SELECT id,name,mime_type,size_bytes,storage_key FROM chat_input_files WHERE id=?`, id).
		Scan(&file.ID, &file.Name, &file.MIMEType, &file.Size, &file.StorageKey)
	if err == nil || !errors.Is(err, sql.ErrNoRows) {
		return file, err
	}
	err = s.db.QueryRow(`SELECT id,name,mime_type,size_bytes,storage_key FROM group_message_files WHERE id=?`, id).
		Scan(&file.ID, &file.Name, &file.MIMEType, &file.Size, &file.StorageKey)
	if err == nil || !errors.Is(err, sql.ErrNoRows) {
		return file, err
	}
	err = s.db.QueryRow(`SELECT id,name,mime_type,size_bytes,storage_key FROM uploaded_files WHERE id=? AND (bound_at<>'' OR owner=?)`, id, owner).
		Scan(&file.ID, &file.Name, &file.MIMEType, &file.Size, &file.StorageKey)
	return file, err
}

func (s *Store) ChatInputFile(id, owner string) (ChatInputFile, error) {
	info, f, err := s.OpenChatInputFile(id, owner)
	if err != nil {
		return ChatInputFile{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, s.limits.ChatInputFileMaxBytes+1))
	if err != nil {
		return ChatInputFile{}, err
	}
	if int64(len(data)) > s.limits.ChatInputFileMaxBytes {
		return ChatInputFile{}, ErrTooLarge
	}
	return ChatInputFile{ChatInputFileInfo: info, Data: data}, nil
}

func normalizeFileIDs(fileIDs []string, maxCount int) ([]string, error) {
	if len(fileIDs) > maxCount {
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

func claimUploadedFilesTx(tx *sql.Tx, owner string, fileIDs []string, maxCount int) ([]ChatInputFileInfo, int64, error) {
	ids, err := normalizeFileIDs(fileIDs, maxCount)
	if err != nil {
		return nil, 0, err
	}
	if len(ids) == 0 {
		return nil, 0, nil
	}
	files := make([]ChatInputFileInfo, 0, len(ids))
	var totalBytes int64
	boundAt := now()
	for _, id := range ids {
		var file ChatInputFileInfo
		var fileOwner, bound string
		err := tx.QueryRow(`SELECT id,owner,name,mime_type,size_bytes,storage_key,bound_at FROM uploaded_files WHERE id=?`, id).
			Scan(&file.ID, &fileOwner, &file.Name, &file.MIMEType, &file.Size, &file.StorageKey, &bound)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, 0, ErrConflict
			}
			return nil, 0, err
		}
		if bound != "" || (owner != "" && fileOwner != owner) {
			return nil, 0, ErrConflict
		}
		if _, err := tx.Exec(`UPDATE uploaded_files SET bound_at=? WHERE id=?`, boundAt, id); err != nil {
			return nil, 0, err
		}
		totalBytes += file.Size
		files = append(files, file)
	}
	return files, totalBytes, nil
}

func (s *Store) bindFilesToTaskTx(tx *sql.Tx, owner, taskID string, fileIDs []string) (int64, error) {
	files, totalBytes, err := claimUploadedFilesTx(tx, owner, fileIDs, s.limits.ChatInputFileMaxCount)
	if err != nil {
		return 0, err
	}
	for i, file := range files {
		if _, err := tx.Exec(`INSERT INTO chat_input_files(id,task_id,position,name,mime_type,size_bytes,storage_key) VALUES(?,?,?,?,?,?,?)`,
			file.ID, taskID, i, file.Name, file.MIMEType, file.Size, file.StorageKey); err != nil {
			return 0, err
		}
	}
	return totalBytes, nil
}

func (s *Store) bindFilesToGroupMessageTx(tx *sql.Tx, owner string, groupMessageID int64, fileIDs []string) (int64, error) {
	files, totalBytes, err := claimUploadedFilesTx(tx, owner, fileIDs, s.limits.ChatInputFileMaxCount)
	if err != nil {
		return 0, err
	}
	for i, file := range files {
		if _, err := tx.Exec(`INSERT INTO group_message_files(id,group_message_id,position,name,mime_type,size_bytes,storage_key) VALUES(?,?,?,?,?,?,?)`,
			file.ID, groupMessageID, i, file.Name, file.MIMEType, file.Size, file.StorageKey); err != nil {
			return 0, err
		}
	}
	return totalBytes, nil
}

func (s *Store) taskInputFilesEqualTx(tx *sql.Tx, taskID string, fileIDs []string) (bool, error) {
	ids, err := normalizeFileIDs(fileIDs, s.limits.ChatInputFileMaxCount)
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
	rows, err := s.db.Query(`SELECT id,name,mime_type,size_bytes,storage_key FROM chat_input_files WHERE task_id=? ORDER BY position`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChatInputFileInfo
	for rows.Next() {
		var f ChatInputFileInfo
		if err := rows.Scan(&f.ID, &f.Name, &f.MIMEType, &f.Size, &f.StorageKey); err != nil {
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
	infos, err := s.TaskInputFileInfos(taskID)
	if err != nil {
		return nil, err
	}
	return s.readInputFileList(infos, int64(maxBytes))
}

func (s *Store) readInputFileList(infos []ChatInputFileInfo, maxBytes int64) ([]ChatInputFile, error) {
	out := make([]ChatInputFile, 0, len(infos))
	for _, info := range infos {
		var data []byte
		var err error
		if maxBytes > 0 {
			data, err = s.readMediaPrefix(info.StorageKey, maxBytes)
		} else {
			data, err = s.readMediaBounded(info.StorageKey, s.limits.ChatInputFileMaxBytes)
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		out = append(out, ChatInputFile{ChatInputFileInfo: info, Data: data})
	}
	return out, nil
}

func (s *Store) groupMessageFileInfosBatch(msgIDs []int64) (map[int64][]ChatInputFileInfo, error) {
	placeholders, args := inPlaceholders(msgIDs)
	if placeholders == "" {
		return nil, nil
	}
	rows, err := s.db.Query(`SELECT group_message_id,id,name,mime_type,size_bytes FROM group_message_files WHERE group_message_id IN (`+placeholders+`) ORDER BY group_message_id, position`, args...)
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

// GroupMessageFileInfos lists metadata for attachments bound to a group message.
func (s *Store) GroupMessageFileInfos(groupMessageID int64) ([]ChatInputFileInfo, error) {
	rows, err := s.db.Query(`SELECT id,name,mime_type,size_bytes,storage_key FROM group_message_files WHERE group_message_id=? ORDER BY position`, groupMessageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChatInputFileInfo
	for rows.Next() {
		var f ChatInputFileInfo
		if err := rows.Scan(&f.ID, &f.Name, &f.MIMEType, &f.Size, &f.StorageKey); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// GroupMessageFilePreviews reads only up to maxBytes prefix of each group message attachment from disk.
func (s *Store) GroupMessageFilePreviews(groupMessageID int64, maxBytes int) ([]ChatInputFile, error) {
	infos, err := s.GroupMessageFileInfos(groupMessageID)
	if err != nil {
		return nil, err
	}
	return s.readInputFileList(infos, int64(maxBytes))
}

func (s *Store) GroupMessageFiles(groupMessageID int64) ([]ChatInputFile, error) {
	infos, err := s.GroupMessageFileInfos(groupMessageID)
	if err != nil {
		return nil, err
	}
	return s.readInputFileList(infos, 0)
}

func collectStorageKeysTx(tx *sql.Tx, query string, args ...any) ([]string, error) {
	rows, err := tx.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var key string
		if err := rows.Scan(&key); err != nil {
			return nil, err
		}
		if key != "" {
			keys = append(keys, key)
		}
	}
	return keys, rows.Err()
}

func (s *Store) groupMessageFilesEqualTx(tx *sql.Tx, msgID int64, fileIDs []string) (bool, error) {
	ids, err := normalizeFileIDs(fileIDs, s.limits.ChatInputFileMaxCount)
	if err != nil {
		return false, err
	}
	rows, err := tx.Query(`SELECT id FROM group_message_files WHERE group_message_id=? ORDER BY position`, msgID)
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

func reclaimFileInfosTx(tx *sql.Tx, owner string, files []ChatInputFileInfo) error {
	ts := now()
	for _, file := range files {
		res, err := tx.Exec(`UPDATE uploaded_files SET bound_at='', owner=? WHERE id=?`, owner, file.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			if _, err := tx.Exec(`INSERT INTO uploaded_files(id,owner,name,mime_type,size_bytes,storage_key,created_at,bound_at) VALUES(?,?,?,?,?,?,?,?)`,
				file.ID, owner, file.Name, file.MIMEType, file.Size, file.StorageKey, ts, ""); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Store) reclaimTaskFilesTx(tx *sql.Tx, owner, taskID string) ([]ChatInputFileInfo, error) {
	rows, err := tx.Query(`SELECT id,name,mime_type,size_bytes,storage_key FROM chat_input_files WHERE task_id=? ORDER BY position`, taskID)
	if err != nil {
		return nil, err
	}
	var out []ChatInputFileInfo
	for rows.Next() {
		var f ChatInputFileInfo
		if err := rows.Scan(&f.ID, &f.Name, &f.MIMEType, &f.Size, &f.StorageKey); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(out) == 0 {
		return nil, nil
	}
	if err := reclaimFileInfosTx(tx, owner, out); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`DELETE FROM chat_input_files WHERE task_id=?`, taskID); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) reclaimGroupMessageFilesTx(tx *sql.Tx, owner string, msgID int64) ([]ChatInputFileInfo, error) {
	rows, err := tx.Query(`SELECT id,name,mime_type,size_bytes,storage_key FROM group_message_files WHERE group_message_id=? ORDER BY position`, msgID)
	if err != nil {
		return nil, err
	}
	var out []ChatInputFileInfo
	for rows.Next() {
		var f ChatInputFileInfo
		if err := rows.Scan(&f.ID, &f.Name, &f.MIMEType, &f.Size, &f.StorageKey); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(out) == 0 {
		return nil, nil
	}
	if err := reclaimFileInfosTx(tx, owner, out); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`DELETE FROM group_message_files WHERE group_message_id=?`, msgID); err != nil {
		return nil, err
	}
	return out, nil
}
