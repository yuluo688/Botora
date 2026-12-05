package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"botora/internal/platform"
)

const (
	mediaDirName    = "media"
	mediaTempPrefix = ".tmp-"
	streamBufSize   = 64 << 10
)

// ErrTooLarge indicates a streamed or staged payload exceeded its configured ceiling.
var ErrTooLarge = fmt.Errorf("内容超过大小上限: %w", ErrConflict)

// StagedMedia holds a disk-staged file inside <data_dir>/media prior to DB commit.
type StagedMedia struct {
	store    *Store
	tempName string
	Size     int64
}

// Open opens the staged temp file for reading.
func (m *StagedMedia) Open() (*os.File, error) {
	if m == nil || m.store == nil || m.tempName == "" {
		return nil, os.ErrNotExist
	}
	root, err := m.store.openMediaRoot()
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.Open(m.tempName)
}

// Remove deletes an uncommitted temp file from disk. Safe to call multiple times or on nil.
func (m *StagedMedia) Remove() {
	if m == nil || m.store == nil || m.tempName == "" {
		return
	}
	root, err := m.store.openMediaRoot()
	if err == nil {
		_ = root.Remove(m.tempName)
		_ = root.Close()
	}
	m.tempName = ""
}

func (s *Store) mediaDir() string {
	return filepath.Join(s.dir, mediaDirName)
}

func (s *Store) openMediaRoot() (*os.Root, error) {
	dir := s.mediaDir()
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	return os.OpenRoot(dir)
}

func validStorageKey(key string) bool {
	if len(key) != 51 || key[2] != '/' {
		return false
	}
	prefix, id := key[:2], key[3:]
	return prefix == id[:2] && isLowerHex(id)
}

// ValidMediaID reports whether id is a 48-character lowercase hex media identifier.
func ValidMediaID(id string) bool {
	return len(id) == 48 && isLowerHex(id)
}

func isLowerHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return len(s) > 0
}

func expiredUploadCutoff() string {
	return time.Now().UTC().Add(-24 * time.Hour).Format("2006-01-02T15:04:05.000000000Z")
}

// ReconcileMedia must run with the instance's exclusive data-directory lock,
// before any worker or request can stage a new file.
func (s *Store) ReconcileMedia(ctx context.Context) error {
	root, err := os.OpenRoot(s.mediaDir())
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	cutoff := expiredUploadCutoff()
	if _, err := tx.ExecContext(ctx, `DELETE FROM uploaded_files WHERE bound_at='' AND created_at<?`, cutoff); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM uploaded_images WHERE bound_at='' AND created_at<?`, cutoff); err != nil {
		return err
	}
	keys, err := collectStorageKeysTx(tx, `SELECT storage_key FROM chat_attachments
		UNION ALL SELECT storage_key FROM chat_input_files
		UNION ALL SELECT storage_key FROM chat_input_images
		UNION ALL SELECT storage_key FROM group_message_files
		UNION ALL SELECT storage_key FROM group_message_images
		UNION ALL SELECT storage_key FROM public_screenshots
		UNION ALL SELECT storage_key FROM uploaded_files
		UNION ALL SELECT storage_key FROM uploaded_images`)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	referenced := make(map[string]bool, len(keys))
	for _, key := range keys {
		referenced[key] = true
	}
	return fs.WalkDir(root.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if entry.IsDir() {
			if path == "." || len(path) == 2 && isLowerHex(path) {
				return nil
			}
			return fs.SkipDir
		}
		if entry.Type().IsRegular() && (strings.HasPrefix(path, mediaTempPrefix) || validStorageKey(path) && !referenced[path]) {
			return root.Remove(path)
		}
		return nil
	})
}

func (s *Store) stageMediaTemp(r io.Reader, sizeHint, maxBytes int64) (*StagedMedia, error) {
	if maxBytes <= 0 {
		return nil, ErrConflict
	}
	if sizeHint > maxBytes {
		return nil, ErrTooLarge
	}
	dir := s.mediaDir()
	if err := platform.CheckDiskSpace(dir, sizeHint); err != nil {
		return nil, err
	}
	root, err := s.openMediaRoot()
	if err != nil {
		return nil, err
	}
	defer root.Close()

	tempName := mediaTempPrefix + ID()
	f, err := root.OpenFile(tempName, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}

	cleanupTemp := func() {
		_ = f.Close()
		_ = root.Remove(tempName)
	}

	buf := make([]byte, streamBufSize)
	written, copyErr := io.CopyBuffer(f, io.LimitReader(r, maxBytes+1), buf)
	if copyErr != nil {
		cleanupTemp()
		return nil, copyErr
	}
	if written > maxBytes {
		cleanupTemp()
		return nil, ErrTooLarge
	}
	if err := f.Close(); err != nil {
		_ = root.Remove(tempName)
		return nil, err
	}
	return &StagedMedia{store: s, tempName: tempName, Size: written}, nil
}

func (s *Store) promoteStagedMedia(staged *StagedMedia) (string, error) {
	if staged == nil || staged.store != s || staged.tempName == "" {
		return "", ErrConflict
	}
	root, err := s.openMediaRoot()
	if err != nil {
		return "", err
	}
	defer root.Close()

	id := ID()
	prefix := id[:2]
	if err := root.MkdirAll(prefix, 0700); err != nil {
		return "", err
	}
	key := prefix + "/" + id
	if err := root.Rename(staged.tempName, key); err != nil {
		return "", err
	}
	staged.tempName = ""
	return key, nil
}

func (s *Store) writeMediaFromReader(r io.Reader, sizeHint, maxBytes int64) (string, int64, error) {
	staged, err := s.stageMediaTemp(r, sizeHint, maxBytes)
	if err != nil {
		return "", 0, err
	}
	key, err := s.promoteStagedMedia(staged)
	if err != nil {
		staged.Remove()
		return "", 0, err
	}
	return key, staged.Size, nil
}

func (s *Store) writeMediaBytes(data []byte, maxBytes int64) (string, error) {
	key, _, err := s.writeMediaFromReader(bytes.NewReader(data), int64(len(data)), maxBytes)
	return key, err
}

func (s *Store) openMedia(key string) (*os.File, error) {
	if !validStorageKey(key) {
		return nil, os.ErrNotExist
	}
	root, err := os.OpenRoot(s.mediaDir())
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.Open(key)
}

func (s *Store) readMediaPrefix(key string, limit int64) ([]byte, error) {
	if limit <= 0 {
		return nil, nil
	}
	f, err := s.openMedia(key)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, limit))
}

func (s *Store) readMediaBounded(key string, maxBytes int64) ([]byte, error) {
	f, err := s.openMedia(key)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if maxBytes > 0 {
		info, statErr := f.Stat()
		if statErr == nil && info.Size() > maxBytes {
			return nil, ErrTooLarge
		}
		data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
		if err != nil {
			return nil, err
		}
		if int64(len(data)) > maxBytes {
			return nil, ErrTooLarge
		}
		return data, nil
	}
	return io.ReadAll(f)
}

func (s *Store) deleteMediaKeys(keys ...string) {
	if len(keys) == 0 {
		return
	}
	root, err := os.OpenRoot(s.mediaDir())
	if err != nil {
		return
	}
	defer root.Close()
	for _, key := range keys {
		if validStorageKey(key) {
			_ = root.Remove(key)
		}
	}
}

func streamFilesEqual(a io.Reader, b io.Reader) (bool, error) {
	ha, hb := sha256.New(), sha256.New()
	buf := make([]byte, streamBufSize)
	if _, err := io.CopyBuffer(ha, a, buf); err != nil {
		return false, err
	}
	if _, err := io.CopyBuffer(hb, b, buf); err != nil {
		return false, err
	}
	return bytes.Equal(ha.Sum(nil), hb.Sum(nil)), nil
}

// StreamCompareToMedia computes whether r has the exact same bytes as the stored media key.
func (s *Store) StreamCompareToMedia(key string, r io.Reader) (bool, error) {
	f, err := s.openMedia(key)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, nil
		}
		return false, err
	}
	defer f.Close()
	return streamFilesEqual(f, r)
}
