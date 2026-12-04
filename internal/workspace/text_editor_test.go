package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"botora/internal/limits"
)

func TestEditorCopiesNeverOverwrite(t *testing.T) {
	dir := t.TempDir()
	for _, bot := range []string{"b1", "b2"} {
		if err := os.MkdirAll(filepath.Join(dir, "bots", bot, "workspace", "docs"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	original := filepath.Join(dir, "bots", "b1", "workspace", "docs", "note.txt")
	if err := os.WriteFile(original, []byte("before\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	text, version, err := ReadEditorText(dir, "b1", "docs/note.txt")
	if err != nil || text != "before\r\n" {
		t.Fatal(text, err)
	}
	if err = SaveEditorCopy(dir, "b1", "docs/note.txt", version, "copy.md", "edited\n"); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(original); err != nil || string(data) != "before\r\n" {
		t.Fatal("source changed", err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "bots", "b1", "workspace", "docs", "copy.md")); err != nil || string(data) != "edited\n" {
		t.Fatal("copy mismatch", err)
	}
	if err = SaveEditorCopy(dir, "b1", "docs/note.txt", version, "copy.md", "overwrite"); !errors.Is(err, ErrFileExists) {
		t.Fatal("copy overwrite", err)
	}
	if err = os.WriteFile(original, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = SaveEditorCopy(dir, "b1", "docs/note.txt", version, "stale.txt", "draft"); !errors.Is(err, ErrTextChanged) {
		t.Fatal("stale accepted", err)
	}
	for _, path := range []string{"../b2/workspace/docs/note.txt", `docs\note.txt`, "docs/no.bin"} {
		if _, _, err = ReadEditorText(dir, "b1", path); err == nil {
			t.Fatal("unsafe path", path)
		}
	}
	if _, _, err = ReadEditorText(dir, "b2", "docs/note.txt"); err == nil {
		t.Fatal("cross Bot read")
	}
	if err = SaveEditorCopy(dir, "b1", "docs/note.txt", version, "../escape.txt", "x"); err == nil {
		t.Fatal("unsafe destination")
	}
	if err = os.WriteFile(original, []byte(strings.Repeat("x", int(limits.Default().WorkspaceTextEditorMaxBytes)+1)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err = ReadEditorText(dir, "b1", "docs/note.txt"); err == nil {
		t.Fatal("large accepted")
	}
	if err = os.WriteFile(original, []byte{0xff}, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err = ReadEditorText(dir, "b1", "docs/note.txt"); err == nil {
		t.Fatal("invalid utf8 accepted")
	}
	link := filepath.Join(dir, "bots", "b1", "workspace", "docs", "link.txt")
	if err = os.Symlink(original, link); err == nil {
		if _, _, err = ReadEditorText(dir, "b1", "docs/link.txt"); err == nil {
			t.Fatal("symlink accepted")
		}
	} else {
		t.Logf("symlink case skipped: %v", err)
	}
}
