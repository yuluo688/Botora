package store

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	MaxChatInputImages     = 4
	MaxChatInputImageBytes = 4 << 20
)

type ChatImageInfo struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	MIMEType string `json:"mime_type"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Size     int    `json:"size"`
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

func inspectImageBytes(mimeType string, data []byte) (string, int, int, error) {
	if len(data) == 0 || len(data) > MaxChatInputImageBytes {
		return "", 0, 0, ErrConflict
	}
	switch {
	case len(data) >= 8 && string(data[:8]) == "\x89PNG\r\n\x1a\n":
		if mimeType != "" && mimeType != "image/png" {
			return "", 0, 0, ErrConflict
		}
		cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || format != "png" || !validImageDims(cfg.Width, cfg.Height) {
			return "", 0, 0, ErrConflict
		}
		return "image/png", cfg.Width, cfg.Height, nil
	case len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff:
		if mimeType != "" && mimeType != "image/jpeg" {
			return "", 0, 0, ErrConflict
		}
		cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || format != "jpeg" || !validImageDims(cfg.Width, cfg.Height) {
			return "", 0, 0, ErrConflict
		}
		return "image/jpeg", cfg.Width, cfg.Height, nil
	case len(data) >= 16 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		if mimeType != "" && mimeType != "image/webp" {
			return "", 0, 0, ErrConflict
		}
		w, h, ok := parseWebPDims(data)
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
	if owner == "" {
		return ChatImageInfo{}, ErrConflict
	}
	detected, w, h, err := inspectImageBytes(mimeType, data)
	if err != nil {
		return ChatImageInfo{}, err
	}
	info := ChatImageInfo{
		ID:       ID(),
		Name:     cleanImageName(name),
		MIMEType: detected,
		Width:    w,
		Height:   h,
		Size:     len(data),
	}
	tx, err := s.db.Begin()
	if err != nil {
		return ChatImageInfo{}, err
	}
	defer tx.Rollback()
	cutoff := time.Now().UTC().Add(-24 * time.Hour).Format("2006-01-02T15:04:05.000000000Z")
	if _, err := tx.Exec(`DELETE FROM uploaded_images WHERE bound_at='' AND created_at<?`, cutoff); err != nil {
		return ChatImageInfo{}, err
	}
	if _, err := tx.Exec(`INSERT INTO uploaded_images(id,owner,name,mime_type,width,height,data,created_at,bound_at) VALUES(?,?,?,?,?,?,?,?,'')`,
		info.ID, owner, info.Name, info.MIMEType, info.Width, info.Height, data, now()); err != nil {
		return ChatImageInfo{}, err
	}
	return info, tx.Commit()
}

func (s *Store) ChatImage(id, owner string) (ChatImage, error) {
	var img ChatImage
	err := s.db.QueryRow(`SELECT id,name,mime_type,width,height,length(data),data FROM chat_input_images WHERE id=?`, id).
		Scan(&img.ID, &img.Name, &img.MIMEType, &img.Width, &img.Height, &img.Size, &img.Data)
	if err == nil {
		return img, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return img, err
	}
	err = s.db.QueryRow(`SELECT id,name,mime_type,width,height,length(data),data FROM group_message_images WHERE id=?`, id).
		Scan(&img.ID, &img.Name, &img.MIMEType, &img.Width, &img.Height, &img.Size, &img.Data)
	if err == nil {
		return img, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return img, err
	}
	err = s.db.QueryRow(`SELECT id,name,mime_type,width,height,length(data),data FROM uploaded_images WHERE id=? AND (bound_at<>'' OR owner=?)`, id, owner).
		Scan(&img.ID, &img.Name, &img.MIMEType, &img.Width, &img.Height, &img.Size, &img.Data)
	return img, err
}

func normalizeImageIDs(imageIDs []string) ([]string, error) {
	if len(imageIDs) > MaxChatInputImages {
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

func claimUploadedImagesTx(tx *sql.Tx, owner string, imageIDs []string) ([]ChatImage, error) {
	ids, err := normalizeImageIDs(imageIDs)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, nil
	}
	images := make([]ChatImage, 0, len(ids))
	boundAt := now()
	for _, id := range ids {
		var img ChatImage
		var imgOwner, bound string
		err := tx.QueryRow(`SELECT id,owner,name,mime_type,width,height,data,bound_at FROM uploaded_images WHERE id=?`, id).
			Scan(&img.ID, &imgOwner, &img.Name, &img.MIMEType, &img.Width, &img.Height, &img.Data, &bound)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, ErrConflict
			}
			return nil, err
		}
		if bound != "" || (owner != "" && imgOwner != owner) {
			return nil, ErrConflict
		}
		img.Size = len(img.Data)
		if _, err := tx.Exec(`UPDATE uploaded_images SET bound_at=? WHERE id=?`, boundAt, id); err != nil {
			return nil, err
		}
		images = append(images, img)
	}
	return images, nil
}

func bindImagesToTaskTx(tx *sql.Tx, owner, taskID string, imageIDs []string) error {
	images, err := claimUploadedImagesTx(tx, owner, imageIDs)
	if err != nil {
		return err
	}
	for i, img := range images {
		if _, err := tx.Exec(`INSERT INTO chat_input_images(id,task_id,position,name,mime_type,width,height,data) VALUES(?,?,?,?,?,?,?,?)`,
			img.ID, taskID, i, img.Name, img.MIMEType, img.Width, img.Height, img.Data); err != nil {
			return err
		}
	}
	return nil
}

func bindImagesToGroupMessageTx(tx *sql.Tx, owner string, groupMessageID int64, imageIDs []string) error {
	images, err := claimUploadedImagesTx(tx, owner, imageIDs)
	if err != nil {
		return err
	}
	for i, img := range images {
		if _, err := tx.Exec(`INSERT INTO group_message_images(id,group_message_id,position,name,mime_type,width,height,data) VALUES(?,?,?,?,?,?,?,?)`,
			img.ID, groupMessageID, i, img.Name, img.MIMEType, img.Width, img.Height, img.Data); err != nil {
			return err
		}
	}
	return nil
}

func taskInputImagesEqualTx(tx *sql.Tx, taskID string, imageIDs []string) (bool, error) {
	ids, err := normalizeImageIDs(imageIDs)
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
	rows, err := s.db.Query(`SELECT id,name,mime_type,width,height,length(data) FROM chat_input_images WHERE task_id=? ORDER BY position`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChatImageInfo
	for rows.Next() {
		var img ChatImageInfo
		if err := rows.Scan(&img.ID, &img.Name, &img.MIMEType, &img.Width, &img.Height, &img.Size); err != nil {
			return nil, err
		}
		out = append(out, img)
	}
	return out, rows.Err()
}

func (s *Store) TaskInputImages(taskID string) ([]ChatImage, error) {
	rows, err := s.db.Query(`SELECT id,name,mime_type,width,height,length(data),data FROM chat_input_images WHERE task_id=? ORDER BY position`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChatImage
	for rows.Next() {
		var img ChatImage
		if err := rows.Scan(&img.ID, &img.Name, &img.MIMEType, &img.Width, &img.Height, &img.Size, &img.Data); err != nil {
			return nil, err
		}
		out = append(out, img)
	}
	return out, rows.Err()
}

func (s *Store) groupMessageImageInfosBatch(msgIDs []int64) (map[int64][]ChatImageInfo, error) {
	placeholders, args := inPlaceholders(msgIDs)
	if placeholders == "" {
		return nil, nil
	}
	rows, err := s.db.Query(`SELECT group_message_id,id,name,mime_type,width,height,length(data) FROM group_message_images WHERE group_message_id IN (`+placeholders+`) ORDER BY group_message_id, position`, args...)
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

func (s *Store) GroupMessageImages(groupMessageID int64) ([]ChatImage, error) {
	rows, err := s.db.Query(`SELECT id,name,mime_type,width,height,length(data),data FROM group_message_images WHERE group_message_id=? ORDER BY position`, groupMessageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ChatImage
	for rows.Next() {
		var img ChatImage
		if err := rows.Scan(&img.ID, &img.Name, &img.MIMEType, &img.Width, &img.Height, &img.Size, &img.Data); err != nil {
			return nil, err
		}
		out = append(out, img)
	}
	return out, rows.Err()
}
