package browser

import (
	"botora/internal/limits"
	"os"
	"path/filepath"
	"testing"
)

func TestDownloadAttachmentRejectsUntrackedIncompleteAndUnsafe(t *testing.T) {
	dir := t.TempDir()
	s := &ProfileSession{Downloads: dir, downloads: &downloadTracker{items: map[string]*downloadRecord{}}}
	file := filepath.Join(dir, "safe.txt")
	if err := os.WriteFile(file, []byte("hello"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ReadCompletedDownload("unknown"); err == nil {
		t.Fatal("untracked file accepted")
	}
	s.downloads.items["x"] = &downloadRecord{WorkspaceDownload: WorkspaceDownload{ID: "x"}, path: file}
	if _, _, err := s.ReadCompletedDownload("x"); err == nil {
		t.Fatal("incomplete download accepted")
	}
	s.downloads.items["x"].Completed = true
	if name, data, err := s.ReadCompletedDownload("x"); err != nil || name != "safe.txt" || string(data) != "hello" {
		t.Fatal(name, string(data), err)
	}
	s.downloads.items["x"].path = filepath.Join(dir, "..", "outside")
	if _, _, err := s.ReadCompletedDownload("x"); err == nil {
		t.Fatal("outside path accepted")
	}
	s.downloads.items["x"].path = filepath.Join(dir, "pending.crdownload")
	if _, _, err := s.ReadCompletedDownload("x"); err == nil {
		t.Fatal("partial file accepted")
	}
	if err := os.Truncate(file, limits.Default().BrowserDownloadAttachmentMaxBytes+1); err != nil {
		t.Fatal(err)
	}
	s.downloads.items["x"].path = file
	if _, _, err := s.ReadCompletedDownload("x"); err == nil {
		t.Fatal("oversized file accepted")
	}
	link := filepath.Join(dir, "link")
	if os.Symlink(file, link) == nil {
		s.downloads.items["x"].path = link
		if _, _, err := s.ReadCompletedDownload("x"); err == nil {
			t.Fatal("symlink accepted")
		}
	}
}
