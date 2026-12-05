package store

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type ChatImageInfo struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	MIMEType   string `json:"mime_type"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	Size       int64  `json:"size"`
	StorageKey string `json:"-"`
}

type ChatImage struct {
	ChatImageInfo
	Data []byte
}

func cleanImageName(name string) string {
	name = strings.TrimSpace(filepath.Base(name))
	if name == "" || name == "." || name == ".." || len(name) > 200 || !utf8.ValidString(name) || strings.ContainsAny(name, `/\`) || strings.ContainsFunc(name, unicode.IsControl) {
		return "image.jpg"
	}
	return name
}

func inspectImageReader(mimeType string, rs io.ReadSeeker) (string, int, int, error) {
	var header [32]byte
	if _, err := rs.Seek(0, io.SeekStart); err != nil {
		return "", 0, 0, err
	}
	n, err := io.ReadFull(rs, header[:])
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return "", 0, 0, err
	}
	head := header[:n]
	if _, err := rs.Seek(0, io.SeekStart); err != nil {
		return "", 0, 0, err
	}
	switch {
	case len(head) >= 8 && string(head[:8]) == "\x89PNG\r\n\x1a\n":
		if mimeType != "" && mimeType != "image/png" {
			return "", 0, 0, ErrConflict
		}
		cfg, format, err := image.DecodeConfig(rs)
		if err != nil || format != "png" || !validImageDims(cfg.Width, cfg.Height) {
			return "", 0, 0, ErrConflict
		}
		return "image/png", cfg.Width, cfg.Height, nil
	case len(head) >= 3 && head[0] == 0xff && head[1] == 0xd8 && head[2] == 0xff:
		if mimeType != "" && mimeType != "image/jpeg" {
			return "", 0, 0, ErrConflict
		}
		cfg, format, err := image.DecodeConfig(rs)
		if err != nil || format != "jpeg" || !validImageDims(cfg.Width, cfg.Height) {
			return "", 0, 0, ErrConflict
		}
		return "image/jpeg", cfg.Width, cfg.Height, nil
	case len(head) >= 16 && string(head[:4]) == "RIFF" && string(head[8:12]) == "WEBP":
		if mimeType != "" && mimeType != "image/webp" {
			return "", 0, 0, ErrConflict
		}
		w, h, ok := parseWebPDims(head)
		if !ok || !validImageDims(w, h) {
			return "", 0, 0, ErrConflict
		}
		return "image/webp", w, h, nil
	default:
		return "", 0, 0, ErrConflict
	}
}

func validImageDims(w, h int) bool {
	return w >= 1 && h >= 1 && w <= 32767 && h <= 32767 && int64(w)*int64(h) <= 100_000_000
}

func parseWebPDims(data []byte) (int, int, bool) {
	if len(data) < 25 {
		return 0, 0, false
	}
	chunk := string(data[12:16])
	switch chunk {
	case "VP8 ":
		if len(data) < 30 || data[23] != 0x9d || data[24] != 0x01 || data[25] != 0x2a {
			return 0, 0, false
		}
		w := int(binary.LittleEndian.Uint16(data[26:28]) & 0x3fff)
		h := int(binary.LittleEndian.Uint16(data[28:30]) & 0x3fff)
		return w, h, true
	case "VP8L":
		if data[20] != 0x2f {
			return 0, 0, false
		}
		bits := binary.LittleEndian.Uint32(data[21:25])
		w := int(bits&0x3fff) + 1
		h := int((bits>>14)&0x3fff) + 1
		return w, h, true
	case "VP8X":
		if len(data) < 30 {
			return 0, 0, false
		}
		w := (int(data[24]) | int(data[25])<<8 | int(data[26])<<16) + 1
		h := (int(data[27]) | int(data[28])<<8 | int(data[29])<<16) + 1
		return w, h, true
	default:
		return 0, 0, false
	}
}

func (s *Store) SaveUploadedImage(owner, name, mimeType string, data []byte) (ChatImageInfo, error) {
	return s.SaveUploadedImageFromReader(owner, name, mimeType, bytes.NewReader(data), int64(len(data)))
}

// SaveUploadedImageFromReader streams an uploaded image to disk, validates format/dimensions without full RAM buffering, and saves metadata.
func (s *Store) SaveUploadedImageFromReader(owner, name, mimeType string, r io.Reader, sizeHint int64) (ChatImageInfo, error) {
	if owner == "" {
		return ChatImageInfo{}, ErrConflict
	}
	staged, err := s.stageMediaTemp(r, sizeHint, s.limits.ChatInputImageMaxBytes)
	if err != nil {
		return ChatImageInfo{}, err
	}
	if staged.Size == 0 {
		staged.Remove()
		return ChatImageInfo{}, ErrConflict
	}
	f, err := staged.Open()
	if err != nil {
		staged.Remove()
		return ChatImageInfo{}, err
	}
	detected, w, h, inspectErr := inspectImageReader(mimeType, f)
	_ = f.Close()
	if inspectErr != nil {
		staged.Remove()
		return ChatImageInfo{}, inspectErr
	}
	key, err := s.promoteStagedMedia(staged)
	if err != nil {
		staged.Remove()
		return ChatImageInfo{}, err
	}
	committed := false
	defer func() {
		if !committed {
			s.deleteMediaKeys(key)
		}
	}()

	info := ChatImageInfo{
		ID:         ID(),
		Name:       cleanImageName(name),
		MIMEType:   detected,
		Width:      w,
		Height:     h,
		Size:       staged.Size,
		StorageKey: key,
	}
	tx, err := s.db.Begin()
	if err != nil {
		return ChatImageInfo{}, err
	}
	defer tx.Rollback()
	cutoff := expiredUploadCutoff()
	expiredKeys, err := collectStorageKeysTx(tx, `SELECT storage_key FROM uploaded_images WHERE bound_at='' AND created_at<?`, cutoff)
	if err != nil {
		return ChatImageInfo{}, err
	}
	if _, err := tx.Exec(`DELETE FROM uploaded_images WHERE bound_at='' AND created_at<?`, cutoff); err != nil {
		return ChatImageInfo{}, err
	}
	if _, err := tx.Exec(`INSERT INTO uploaded_images(id,owner,name,mime_type,width,height,size_bytes,storage_key,created_at,bound_at) VALUES(?,?,?,?,?,?,?,?,?,'')`,
		info.ID, owner, info.Name, info.MIMEType, info.Width, info.Height, info.Size, info.StorageKey, now()); err != nil {
		return ChatImageInfo{}, err
	}
	if err := tx.Commit(); err != nil {
		return ChatImageInfo{}, err
	}
	committed = true
	s.deleteMediaKeys(expiredKeys...)
	return info, nil
}

// ErrInvalidAvatar indicates a referenced custom avatar image is missing, expired, or unavailable.
var ErrInvalidAvatar = fmt.Errorf("自定义头像图片无效或已失效: %w", ErrConflict)

func (s *Store) openImageByInfo(info ChatImageInfo, err error) (ChatImageInfo, *os.File, error) {
	if err != nil {
		return ChatImageInfo{}, nil, err
	}
	f, err := s.openMedia(info.StorageKey)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ChatImageInfo{}, nil, sql.ErrNoRows
		}
		return ChatImageInfo{}, nil, err
	}
	return info, f, nil
}

// OpenChatImage opens an uploaded or bound chat/group image stream on disk.
func (s *Store) OpenChatImage(id, owner string) (ChatImageInfo, *os.File, error) {
	info, err := s.lookupChatImageInfo(id, owner)
	return s.openImageByInfo(info, err)
}

// OpenAvatarImage opens an uploaded or bound Bot/Group avatar image stream on disk.
func (s *Store) OpenAvatarImage(id, owner string) (ChatImageInfo, *os.File, error) {
	if !ValidMediaID(id) {
		return ChatImageInfo{}, nil, sql.ErrNoRows
	}
	var img ChatImageInfo
	err := s.readDB().QueryRow(
		`SELECT id,name,mime_type,width,height,size_bytes,storage_key FROM uploaded_images WHERE id=? AND (bound_at LIKE 'avatar:%' OR (bound_at='' AND owner=?))`,
		id, owner,
	).Scan(&img.ID, &img.Name, &img.MIMEType, &img.Width, &img.Height, &img.Size, &img.StorageKey)
	return s.openImageByInfo(img, err)
}

func syncAvatarImageTx(tx *sql.Tx, owner, targetTag, prevID, nextID string) ([]string, error) {
	prevID = strings.TrimSpace(prevID)
	nextID = strings.TrimSpace(nextID)
	if prevID == nextID {
		return nil, nil
	}
	if nextID != "" {
		if !ValidMediaID(nextID) {
			return nil, ErrInvalidAvatar
		}
		var imgOwner, bound string
		err := tx.QueryRow(`SELECT owner,bound_at FROM uploaded_images WHERE id=?`, nextID).Scan(&imgOwner, &bound)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, ErrInvalidAvatar
			}
			return nil, err
		}
		if bound != "" || (owner != "" && imgOwner != owner) {
			return nil, ErrInvalidAvatar
		}
		if _, err := tx.Exec(`UPDATE uploaded_images SET bound_at=? WHERE id=?`, targetTag, nextID); err != nil {
			return nil, err
		}
	}
	if prevID == "" {
		return nil, nil
	}
	var oldKey string
	err := tx.QueryRow(`SELECT storage_key FROM uploaded_images WHERE id=? AND bound_at=?`, prevID, targetTag).Scan(&oldKey)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`DELETE FROM uploaded_images WHERE id=? AND bound_at=?`, prevID, targetTag); err != nil {
		return nil, err
	}
	if oldKey != "" {
		return []string{oldKey}, nil
	}
	return nil, nil
}

func (s *Store) lookupChatImageInfo(id, owner string) (ChatImageInfo, error) {
	var img ChatImageInfo
	err := s.db.QueryRow(`SELECT id,name,mime_type,width,height,size_bytes,storage_key FROM chat_input_images WHERE id=?`, id).
		Scan(&img.ID, &img.Name, &img.MIMEType, &img.Width, &img.Height, &img.Size, &img.StorageKey)
	if err == nil || !errors.Is(err, sql.ErrNoRows) {
		return img, err
	}
	err = s.db.QueryRow(`SELECT id,name,mime_type,width,height,size_bytes,storage_key FROM group_message_images WHERE id=?`, id).
		Scan(&img.ID, &img.Name, &img.MIMEType, &img.Width, &img.Height, &img.Size, &img.StorageKey)
	if err == nil || !errors.Is(err, sql.ErrNoRows) {
		return img, err
	}
	err = s.db.QueryRow(`SELECT id,name,mime_type,width,height,size_bytes,storage_key FROM uploaded_images WHERE id=? AND (bound_at<>'' OR owner=?)`, id, owner).
		Scan(&img.ID, &img.Name, &img.MIMEType, &img.Width, &img.Height, &img.Size, &img.StorageKey)
	return img, err
}

func (s *Store) ChatImage(id, owner string) (ChatImage, error) {
	info, f, err := s.OpenChatImage(id, owner)
	if err != nil {
		return ChatImage{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, s.limits.ChatInputImageMaxBytes+1))
	if err != nil {
		return ChatImage{}, err
	}
	if int64(len(data)) > s.limits.ChatInputImageMaxBytes {
		return ChatImage{}, ErrTooLarge
	}
	return ChatImage{ChatImageInfo: info, Data: data}, nil
}

func normalizeImageIDs(imageIDs []string, maxCount int) ([]string, error) {
	if len(imageIDs) > maxCount {
		return nil, ErrConflict
	}
	out := make([]string, 0, len(imageIDs))
	for _, id := range imageIDs {
		id = strings.TrimSpace(id)
		if id == "" || len(id) != 48 || slices.Contains(out, id) {
			return nil, ErrConflict
		}
		out = append(out, id)
	}
	return out, nil
}

func claimUploadedImagesTx(tx *sql.Tx, owner string, imageIDs []string, maxCount int) ([]ChatImageInfo, int64, error) {
	ids, err := normalizeImageIDs(imageIDs, maxCount)
	if err != nil {
		return nil, 0, err
	}
	if len(ids) == 0 {
		return nil, 0, nil
	}
	images := make([]ChatImageInfo, 0, len(ids))
	var totalBytes int64
	boundAt := now()
	for _, id := range ids {
		var img ChatImageInfo
		var imgOwner, bound string
		err := tx.QueryRow(`SELECT id,owner,name,mime_type,width,height,size_bytes,storage_key,bound_at FROM uploaded_images WHERE id=?`, id).
			Scan(&img.ID, &imgOwner, &img.Name, &img.MIMEType, &img.Width, &img.Height, &img.Size, &img.StorageKey, &bound)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, 0, ErrConflict
			}
			return nil, 0, err
		}
		if bound != "" || (owner != "" && imgOwner != owner) {
			return nil, 0, ErrConflict
		}
		if _, err := tx.Exec(`UPDATE uploaded_images SET bound_at=? WHERE id=?`, boundAt, id); err != nil {
			return nil, 0, err
		}
		totalBytes += img.Size
		images = append(images, img)
	}
	return images, totalBytes, nil
}

func (s *Store) bindImagesToTaskTx(tx *sql.Tx, owner, taskID string, imageIDs []string) (int64, error) {
	images, totalBytes, err := claimUploadedImagesTx(tx, owner, imageIDs, s.limits.ChatInputImageMaxCount)
	if err != nil {
		return 0, err
	}
	for i, img := range images {
		if _, err := tx.Exec(`INSERT INTO chat_input_images(id,task_id,position,name,mime_type,width,height,size_bytes,storage_key) VALUES(?,?,?,?,?,?,?,?,?)`,
			img.ID, taskID, i, img.Name, img.MIMEType, img.Width, img.Height, img.Size, img.StorageKey); err != nil {
			return 0, err
		}
	}
	return totalBytes, nil
}

func (s *Store) bindImagesToGroupMessageTx(tx *sql.Tx, owner string, groupMessageID int64, imageIDs []string) (int64, error) {
	images, totalBytes, err := claimUploadedImagesTx(tx, owner, imageIDs, s.limits.ChatInputImageMaxCount)
	if err != nil {
		return 0, err
	}
	for i, img := range images {
		if _, err := tx.Exec(`INSERT INTO group_message_images(id,group_message_id,position,name,mime_type,width,height,size_bytes,storage_key) VALUES(?,?,?,?,?,?,?,?,?)`,
			img.ID, groupMessageID, i, img.Name, img.MIMEType, img.Width, img.Height, img.Size, img.StorageKey); err != nil {
			return 0, err
		}
	}
	return totalBytes, nil
}

func (s *Store) taskInputImagesEqualTx(tx *sql.Tx, taskID string, imageIDs []string) (bool, error) {
	ids, err := normalizeImageIDs(imageIDs, s.limits.ChatInputImageMaxCount)
	if err != nil {
		return false, err
	}
	rows, err := tx.Query(`SELECT id FROM chat_input_images WHERE task_id=? ORDER BY position`, taskID)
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

func (s *Store) TaskInputImageInfos(taskID string) ([]ChatImageInfo, error) {
	rows, err := s.db.Query(`SELECT id,name,mime_type,width,height,size_bytes,storage_key FROM chat_input_images WHERE task_id=? ORDER BY position`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChatImageInfo
	for rows.Next() {
		var img ChatImageInfo
		if err := rows.Scan(&img.ID, &img.Name, &img.MIMEType, &img.Width, &img.Height, &img.Size, &img.StorageKey); err != nil {
			return nil, err
		}
		out = append(out, img)
	}
	return out, rows.Err()
}

func (s *Store) TaskInputImages(taskID string) ([]ChatImage, error) {
	infos, err := s.TaskInputImageInfos(taskID)
	if err != nil {
		return nil, err
	}
	return s.readImageList(infos)
}

func (s *Store) readImageList(infos []ChatImageInfo) ([]ChatImage, error) {
	out := make([]ChatImage, 0, len(infos))
	for _, info := range infos {
		data, err := s.readMediaBounded(info.StorageKey, s.limits.ChatInputImageMaxBytes)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		out = append(out, ChatImage{ChatImageInfo: info, Data: data})
	}
	return out, nil
}

func (s *Store) groupMessageImageInfosBatch(msgIDs []int64) (map[int64][]ChatImageInfo, error) {
	placeholders, args := inPlaceholders(msgIDs)
	if placeholders == "" {
		return nil, nil
	}
	rows, err := s.db.Query(`SELECT group_message_id,id,name,mime_type,width,height,size_bytes FROM group_message_images WHERE group_message_id IN (`+placeholders+`) ORDER BY group_message_id, position`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64][]ChatImageInfo)
	for rows.Next() {
		var msgID int64
		var info ChatImageInfo
		if err := rows.Scan(&msgID, &info.ID, &info.Name, &info.MIMEType, &info.Width, &info.Height, &info.Size); err != nil {
			return nil, err
		}
		out[msgID] = append(out[msgID], info)
	}
	return out, rows.Err()
}

// GroupMessageImageInfos lists metadata for images attached to a group message.
func (s *Store) GroupMessageImageInfos(groupMessageID int64) ([]ChatImageInfo, error) {
	rows, err := s.db.Query(`SELECT id,name,mime_type,width,height,size_bytes,storage_key FROM group_message_images WHERE group_message_id=? ORDER BY position`, groupMessageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChatImageInfo
	for rows.Next() {
		var img ChatImageInfo
		if err := rows.Scan(&img.ID, &img.Name, &img.MIMEType, &img.Width, &img.Height, &img.Size, &img.StorageKey); err != nil {
			return nil, err
		}
		out = append(out, img)
	}
	return out, rows.Err()
}

func (s *Store) GroupMessageImages(groupMessageID int64) ([]ChatImage, error) {
	infos, err := s.GroupMessageImageInfos(groupMessageID)
	if err != nil {
		return nil, err
	}
	return s.readImageList(infos)
}

func (s *Store) groupMessageImagesEqualTx(tx *sql.Tx, msgID int64, imageIDs []string) (bool, error) {
	ids, err := normalizeImageIDs(imageIDs, s.limits.ChatInputImageMaxCount)
	if err != nil {
		return false, err
	}
	rows, err := tx.Query(`SELECT id FROM group_message_images WHERE group_message_id=? ORDER BY position`, msgID)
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

func reclaimImageInfosTx(tx *sql.Tx, owner string, imgs []ChatImageInfo) error {
	ts := now()
	for _, img := range imgs {
		res, err := tx.Exec(`UPDATE uploaded_images SET bound_at='', owner=? WHERE id=?`, owner, img.ID)
		if err != nil {
			return err
		}
		if n, _ := res.RowsAffected(); n == 0 {
			if _, err := tx.Exec(`INSERT INTO uploaded_images(id,owner,name,mime_type,width,height,size_bytes,storage_key,created_at,bound_at) VALUES(?,?,?,?,?,?,?,?,?,?)`,
				img.ID, owner, img.Name, img.MIMEType, img.Width, img.Height, img.Size, img.StorageKey, ts, ""); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Store) reclaimTaskImagesTx(tx *sql.Tx, owner, taskID string) ([]ChatImageInfo, error) {
	rows, err := tx.Query(`SELECT id,name,mime_type,width,height,size_bytes,storage_key FROM chat_input_images WHERE task_id=? ORDER BY position`, taskID)
	if err != nil {
		return nil, err
	}
	var out []ChatImageInfo
	for rows.Next() {
		var img ChatImageInfo
		if err := rows.Scan(&img.ID, &img.Name, &img.MIMEType, &img.Width, &img.Height, &img.Size, &img.StorageKey); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, img)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(out) == 0 {
		return nil, nil
	}
	if err := reclaimImageInfosTx(tx, owner, out); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`DELETE FROM chat_input_images WHERE task_id=?`, taskID); err != nil {
		return nil, err
	}
	return out, nil
}

func (s *Store) reclaimGroupMessageImagesTx(tx *sql.Tx, owner string, msgID int64) ([]ChatImageInfo, error) {
	rows, err := tx.Query(`SELECT id,name,mime_type,width,height,size_bytes,storage_key FROM group_message_images WHERE group_message_id=? ORDER BY position`, msgID)
	if err != nil {
		return nil, err
	}
	var out []ChatImageInfo
	for rows.Next() {
		var img ChatImageInfo
		if err := rows.Scan(&img.ID, &img.Name, &img.MIMEType, &img.Width, &img.Height, &img.Size, &img.StorageKey); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, img)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(out) == 0 {
		return nil, nil
	}
	if err := reclaimImageInfosTx(tx, owner, out); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`DELETE FROM group_message_images WHERE group_message_id=?`, msgID); err != nil {
		return nil, err
	}
	return out, nil
}
