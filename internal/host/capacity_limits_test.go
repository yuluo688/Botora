package host

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"botora/internal/limits"
)

func TestHostReadWriteEditCapacityDefaults(t *testing.T) {
	ws := t.TempDir()
	def := limits.Default()

	// 1. WriteFile: 4 MiB allowed, 4 MiB + 1 rejected.
	writeOK := strings.Repeat("w", int(def.HostWriteMaxBytes))
	if _, err := WriteFile(t.Context(), ws, "write-ok.txt", writeOK, "overwrite"); err != nil {
		t.Fatalf("expected 4 MiB WriteFile to succeed: %v", err)
	}
	if _, err := WriteFile(t.Context(), ws, "write-over.txt", writeOK+"x", "overwrite"); err == nil {
		t.Fatal("expected 4 MiB + 1 WriteFile to fail")
	}

	// 2. ReadFile: multi-line 300 KiB UTF-8 file bounds each call to <= 128 KiB and keeps HasMore=true.
	line := strings.Repeat("字", 100) + "\n"
	bigBody := strings.Repeat(line, 1100) // ~330 KiB
	if err := os.WriteFile(filepath.Join(ws, "big-utf8.txt"), []byte(bigBody), 0o600); err != nil {
		t.Fatal(err)
	}
	r1, err := ReadFile(t.Context(), ws, "big-utf8.txt", 1, 1000, nil)
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}
	if int64(len(r1.Content)) > def.HostReadMaxBytes || !r1.HasMore || !utf8.ValidString(r1.Content) {
		t.Fatalf("ReadFile cap violation: len=%d max=%d hasMore=%t", len(r1.Content), def.HostReadMaxBytes, r1.HasMore)
	}

	// 3. EditFile: sparse > 32 MiB file rejected cleanly before full-file rewrite.
	sparseEdit := filepath.Join(ws, "too-big-edit.txt")
	f, err := os.Create(sparseEdit)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(def.HostEditMaxBytes + 1); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()
	if _, err := EditFile(t.Context(), ws, sparseEdit, "a", "b", false); err == nil {
		t.Fatal("expected >32 MiB EditFile to fail")
	}
}
