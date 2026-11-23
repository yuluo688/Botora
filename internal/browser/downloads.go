package browser

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	cdpbrowser "github.com/chromedp/cdproto/browser"
)

const MaxDownloadAttachment = 8 << 20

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

// ReadCompletedDownload accepts only a browser-reported completed file with a
// concrete final path in this profile's download directory. Never guess names.
func (s *ProfileSession) ReadCompletedDownload(id string) (string, []byte, error) {
	if s.downloads == nil {
		return "", nil, errors.New("浏览器下载不可用")
	}
	s.downloads.mu.Lock()
	item := s.downloads.items[id]
	if item == nil || !item.Completed || item.path == "" {
		s.downloads.mu.Unlock()
		return "", nil, errors.New("下载未完成，或浏览器未提供最终文件路径")
	}
	path := item.path
	s.downloads.mu.Unlock()
	name := filepath.Base(path)
	if filepath.Clean(filepath.Dir(path)) != filepath.Clean(s.Downloads) || name == "." || name == "" || strings.HasSuffix(strings.ToLower(name), ".crdownload") || !utf8.ValidString(name) || len(name) > 240 {
		return "", nil, errors.New("下载文件路径无效")
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", nil, errors.New("下载文件名无效")
		}
	}
	root, err := os.OpenRoot(s.Downloads)
	if err != nil {
		return "", nil, err
	}
	defer root.Close()
	if info, err := os.Lstat(s.Downloads); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", nil, errors.New("下载目录已变化")
	}
	before, err := root.Lstat(name)
	if err != nil || !before.Mode().IsRegular() || before.Size() > MaxDownloadAttachment {
		return "", nil, errors.New("下载文件不存在、不是普通文件或超过 8 MiB")
	}
	f, err := root.Open(name)
	if err != nil {
		return "", nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(before, opened) {
		return "", nil, errors.New("下载文件已变化")
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxDownloadAttachment+1))
	if err != nil || len(data) > MaxDownloadAttachment {
		return "", nil, errors.New("读取下载文件失败或超过 8 MiB")
	}
	after, err := f.Stat()
	if err != nil || after.Size() != opened.Size() || !after.ModTime().Equal(opened.ModTime()) || int64(len(data)) != opened.Size() {
		return "", nil, errors.New("读取时下载文件发生变化")
	}
	return name, data, nil
}
