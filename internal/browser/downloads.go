package browser

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"botora/internal/limits"
	cdpbrowser "github.com/chromedp/cdproto/browser"
)

type WorkspaceDownload struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Completed bool   `json:"completed"`
}

type downloadRecord struct {
	WorkspaceDownload
	path string
}
type downloadTracker struct {
	mu    sync.Mutex
	items map[string]*downloadRecord
}

func (d *downloadTracker) event(event any) {
	d.mu.Lock()
	defer d.mu.Unlock()
	switch e := event.(type) {
	case *cdpbrowser.EventDownloadWillBegin:
		if len(d.items) < 1000 {
			d.items[e.GUID] = &downloadRecord{WorkspaceDownload: WorkspaceDownload{ID: e.GUID, Name: e.SuggestedFilename}}
		}
	case *cdpbrowser.EventDownloadProgress:
		if item := d.items[e.GUID]; item != nil && string(e.State) == "completed" {
			item.Completed, item.path = true, e.FilePath
		}
	}
}

func (s *ProfileSession) CompletedDownloads() []WorkspaceDownload {
	if s.downloads == nil {
		return nil
	}
	s.downloads.mu.Lock()
	defer s.downloads.mu.Unlock()
	items := make([]WorkspaceDownload, 0, len(s.downloads.items))
	for _, item := range s.downloads.items {
		items = append(items, item.WorkspaceDownload)
	}
	return items
}

// OpenCompletedDownload opens a verified completed browser download as a streaming *os.File bounded by maxBytes.
func (s *ProfileSession) OpenCompletedDownload(id string, maxBytes int64) (string, *os.File, int64, error) {
	if maxBytes <= 0 {
		maxBytes = limits.Default().BrowserDownloadAttachmentMaxBytes
	}
	if s.downloads == nil {
		return "", nil, 0, errors.New("浏览器下载不可用")
	}
	s.downloads.mu.Lock()
	item := s.downloads.items[id]
	if item == nil || !item.Completed || item.path == "" {
		s.downloads.mu.Unlock()
		return "", nil, 0, errors.New("下载未完成，或浏览器未提供最终文件路径")
	}
	path := item.path
	s.downloads.mu.Unlock()
	name := filepath.Base(path)
	if filepath.Clean(filepath.Dir(path)) != filepath.Clean(s.Downloads) || name == "." || name == "" || strings.HasSuffix(strings.ToLower(name), ".crdownload") || !utf8.ValidString(name) || len(name) > 240 {
		return "", nil, 0, errors.New("下载文件路径无效")
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", nil, 0, errors.New("下载文件名无效")
		}
	}
	root, err := os.OpenRoot(s.Downloads)
	if err != nil {
		return "", nil, 0, err
	}
	defer root.Close()
	if info, err := os.Lstat(s.Downloads); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", nil, 0, errors.New("下载目录已变化")
	}
	before, err := root.Lstat(name)
	if err != nil || !before.Mode().IsRegular() || before.Size() > maxBytes {
		return "", nil, 0, fmt.Errorf("下载文件不存在、不是普通文件或超过 %s", limits.FormatBytes(maxBytes))
	}
	f, err := root.Open(name)
	if err != nil {
		return "", nil, 0, err
	}
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(before, opened) || opened.Size() > maxBytes {
		_ = f.Close()
		return "", nil, 0, errors.New("下载文件已变化或超出大小限制")
	}
	return name, f, opened.Size(), nil
}

// ReadCompletedDownload reads a completed download bounded by maxBytes (primarily for small downloads/tests).
func (s *ProfileSession) ReadCompletedDownload(id string) (string, []byte, error) {
	return s.ReadCompletedDownloadWithLimit(id, limits.Default().BrowserDownloadAttachmentMaxBytes)
}

func (s *ProfileSession) ReadCompletedDownloadWithLimit(id string, maxBytes int64) (string, []byte, error) {
	if maxBytes <= 0 {
		maxBytes = limits.Default().BrowserDownloadAttachmentMaxBytes
	}
	name, f, expectedSize, err := s.OpenCompletedDownload(id, maxBytes)
	if err != nil {
		return "", nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil || int64(len(data)) > maxBytes {
		return "", nil, fmt.Errorf("读取下载文件失败或超过 %s", limits.FormatBytes(maxBytes))
	}
	after, err := f.Stat()
	if err != nil || after.Size() != expectedSize || int64(len(data)) != expectedSize {
		return "", nil, errors.New("读取时下载文件发生变化")
	}
	return name, data, nil
}
