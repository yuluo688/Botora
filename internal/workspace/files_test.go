package workspace

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"botora/internal/limits"
)

func TestFilesScopedAndBounded(t *testing.T) {
	dir := t.TempDir()
	for _, bot := range []string{"b1", "b2"} {
		if err := os.MkdirAll(filepath.Join(dir, "bots", bot, "workspace", "docs"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write := func(bot, path, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "bots", bot, "workspace", path), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("b1", "docs/report.txt", "first bot bytes")
	write("b2", "docs/report.txt", "second bot bytes")
	write("b1", ".hidden", "hidden")
	write("b1", "credential.txt", "sensitive")
	entries, err := ListFiles(dir, "b1", "")
	if err != nil || len(entries) != 1 || entries[0].Name != "docs" {
		t.Fatal(entries, err)
	}
	data, err := DownloadFile(dir, "b1", "docs/report.txt")
	if err != nil || string(data) != "first bot bytes" {
		t.Fatal(string(data), err)
	}
	data, err = DownloadFile(dir, "b2", "docs/report.txt")
	if err != nil || string(data) != "second bot bytes" {
		t.Fatal(string(data), err)
	}
	for _, path := range []string{"../b2/workspace/docs/report.txt", "/etc/passwd", `..\b2\secret`, "docs/../../b2/workspace/docs/report.txt", ".hidden", "credential.txt"} {
		if _, err := DownloadFile(dir, "b1", path); err == nil {
			t.Fatalf("accepted %q", path)
		}
	}
	for _, missing := range []string{"docs/missing.txt", "missing-dir/report.txt"} {
		if _, err := DownloadFile(dir, "b1", missing); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected os.ErrNotExist for %q, got %v", missing, err)
		}
	}
	largeFile, err := os.OpenFile(filepath.Join(dir, "bots", "b1", "workspace", "large.bin"), os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal(err)
	}
	if err := largeFile.Truncate(limits.Default().WorkspaceFileMaxBytes + 1); err != nil {
		_ = largeFile.Close()
		t.Fatal(err)
	}
	_ = largeFile.Close()
	if _, err := DownloadFile(dir, "b1", "large.bin"); err == nil {
		t.Fatal("oversized accepted")
	}
	link := filepath.Join(dir, "bots", "b1", "workspace", "link")
	if os.Symlink(filepath.Join(dir, "bots", "b2", "workspace"), link) == nil {
		if _, err := ListFiles(dir, "b1", "link"); err == nil {
			t.Fatal("directory symlink accepted")
		}
		if _, err := DownloadFile(dir, "b1", "link/docs/report.txt"); err == nil {
			t.Fatal("symlink traversal accepted")
		}
	}
}

func TestUploadFileBoundariesAndNoOverwrite(t *testing.T) {
	dir := t.TempDir()
	for _, bot := range []string{"b1", "b2"} {
		if err := os.MkdirAll(filepath.Join(dir, "bots", bot, "workspace", "docs"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	content := []byte{0, 1, 128, 255}
	if err := UploadFile(dir, "b1", "docs/file.bin", content); err != nil {
		t.Fatal(err)
	}
	if err := UploadFile(dir, "b1", "docs/file.bin", []byte("replace")); !errors.Is(err, ErrFileExists) {
		t.Fatalf("overwrite: %v", err)
	}
	if data, err := DownloadFile(dir, "b1", "docs/file.bin"); err != nil || !bytes.Equal(data, content) {
		t.Fatalf("content %v %v", data, err)
	}
	if _, err := DownloadFile(dir, "b2", "docs/file.bin"); err == nil {
		t.Fatal("other bot contains upload")
	}
	for _, path := range []string{"../b2/workspace/bad.bin", "docs/../../bad.bin", "/absolute", ".hidden", "docs/credential.txt"} {
		if err := UploadFile(dir, "b1", path, content); err == nil {
			t.Fatalf("accepted %q", path)
		}
	}
	if err := UploadFileFromReader(dir, "b1", "docs/large.bin", strings.NewReader("ab"), limits.Default().WorkspaceFileMaxBytes+1, limits.Default().WorkspaceFileMaxBytes); err == nil {
		t.Fatal("oversize hint accepted")
	}
	if err := UploadFileFromReader(dir, "b1", "docs/large.bin", strings.NewReader("exceeds"), -1, 4); err == nil {
		t.Fatal("oversize stream accepted")
	}
	if err := UploadFileFromReader(dir, "b1", "docs/stream.bin", io.NopCloser(strings.NewReader("ok")), -1, 4); err != nil {
		t.Fatalf("small stream failed: %v", err)
	}
	if err := UploadFile(dir, "b1", "docs/empty.txt", nil); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "bots", "b1", "workspace", "link")
	if err := os.Symlink(filepath.Join(dir, "bots", "b2", "workspace"), link); err == nil {
		if err := UploadFile(dir, "b1", "link/escape.txt", content); err == nil {
			t.Fatal("symlink traversal accepted")
		}
	} else {
		t.Logf("symlink test skipped: %v", err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for _, data := range [][]byte{[]byte("one"), []byte("two")} {
		wg.Add(1)
		go func(data []byte) { defer wg.Done(); results <- UploadFile(dir, "b1", "docs/race.txt", data) }(data)
	}
	wg.Wait()
	close(results)
	var success, conflict int
	for err := range results {
		if err == nil {
			success++
		} else if errors.Is(err, ErrFileExists) {
			conflict++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatalf("concurrent upload results: %d %d", success, conflict)
	}
	entries, err := os.ReadDir(filepath.Join(dir, "bots", "b1", "workspace", "docs"))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".botora-upload-") {
			t.Fatal("staging file leaked", e.Name())
		}
	}
}

func TestCreateDirectoryScopedAndExclusive(t *testing.T) {
	dir := t.TempDir()
	for _, bot := range []string{"b1", "b2"} {
		if err := os.MkdirAll(filepath.Join(dir, "bots", bot, "workspace", "docs"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(dir, "bots", "b1", "workspace", "docs", "existing")
	if err := os.WriteFile(file, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := CreateDirectory(dir, "b1", "docs", "reports"); err != nil {
		t.Fatal(err)
	}
	if err := CreateDirectory(dir, "b1", "docs", "reports"); !errors.Is(err, ErrFileExists) {
		t.Fatal("existing directory", err)
	}
	if err := CreateDirectory(dir, "b1", "docs", "existing"); !errors.Is(err, ErrFileExists) {
		t.Fatal("existing file", err)
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "keep" {
		t.Fatal("overwrote file", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "bots", "b2", "workspace", "docs", "reports")); !os.IsNotExist(err) {
		t.Fatal("other Bot directory created", err)
	}
	for _, test := range []struct{ parent, name string }{{"../b2/workspace", "evil"}, {"docs", "../evil"}, {"docs", `a\b`}, {"docs", "a/b"}, {"docs", ".hidden"}, {"docs", "credential"}, {"missing", "child"}, {"", "CON"}} {
		if err := CreateDirectory(dir, "b1", test.parent, test.name); err == nil {
			t.Fatalf("accepted %+v", test)
		}
	}
	link := filepath.Join(dir, "bots", "b1", "workspace", "link")
	if err := os.Symlink(filepath.Join(dir, "bots", "b2", "workspace"), link); err == nil {
		if err := CreateDirectory(dir, "b1", "link", "escape"); err == nil {
			t.Fatal("symlink accepted")
		}
	} else {
		t.Logf("symlink creation unavailable: %v", err)
	}
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		go func() { results <- CreateDirectory(dir, "b1", "docs", "race") }()
	}
	var success, conflict int
	for i := 0; i < 2; i++ {
		err := <-results
		if err == nil {
			success++
		} else if errors.Is(err, ErrFileExists) {
			conflict++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatalf("concurrent create: %d success, %d conflict", success, conflict)
	}
}
