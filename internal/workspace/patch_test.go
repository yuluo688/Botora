package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSingleFileBoundary(t *testing.T) {
	dir := t.TempDir()
	bot := filepath.Join(dir, "bots", "b1", "workspace")
	if err := os.MkdirAll(bot, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(bot, "notes.txt")
	if err := os.WriteFile(file, []byte("line 1\r\nreplace me"), 0600); err != nil {
		t.Fatal(err)
	}
	text, hash, err := Read(dir, "b1", "notes.txt")
	if err != nil || len(hash) != 64 || text != "line 1\nreplace me" {
		t.Fatal("unexpected input", err)
	}
	for _, bad := range []string{"../workspace/notes.txt", "a/../../notes.txt", "/notes.txt", `a\notes.txt`, "notes.txt:stream", ".git/config", "config/credentials.json", "CON.conf", "test.pem", "notes.txt."} {
		if ValidPath(bad) {
			t.Error("accepted disallowed path", bad)
		}
	}
	if err := os.Symlink(file, filepath.Join(bot, "linked.txt")); err == nil {
		if _, _, err := Read(dir, "b1", "linked.txt"); err == nil {
			t.Fatal("followed a symlink")
		}
	}
	diff, err := Diff("notes.txt", text, "line 1\nnew line\n")
	for _, line := range []string{"--- a/notes.txt", "+++ b/notes.txt", "@@ -1,2 +1,2 @@", " line 1", "-replace me", "\\ No newline at end of file", "+new line"} {
		if err != nil || !strings.Contains(diff, line) {
			t.Fatal("bad diff", err, diff)
		}
	}
	if insert, err := Diff("notes.txt", "", "new\n"); err != nil || !strings.Contains(insert, "@@ -0,0 +1,1 @@") {
		t.Fatal("empty file diff", err, insert)
	}
	if body, err := os.ReadFile(file); err != nil || string(body) != "line 1\r\nreplace me" {
		t.Fatal("modified original", err)
	}
}
