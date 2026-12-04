package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"botora/internal/limits"
)

func TestWorkspaceCapacityLimitsAndSegmentedTextRead(t *testing.T) {
	dir := t.TempDir()
	const bot = "b1"
	wsDir := filepath.Join(dir, "bots", bot, "workspace")
	if err := os.MkdirAll(wsDir, 0o700); err != nil {
		t.Fatal(err)
	}

	def := limits.Default()

	// 1. Segmented read via ReadTextChunk (128 KiB default chunk) across a ~300 KiB UTF-8 file.
	unit := "你好世界1234\n" // 17 bytes per line
	fullText := strings.Repeat(unit, (300<<10)/len(unit))
	if err := UploadFile(dir, bot, "long.txt", []byte(fullText)); err != nil {
		t.Fatal(err)
	}

	var assembled strings.Builder
	var offset int64
	chunks := 0
	for {
		chunk, totalSize, nextOffset, hasMore, err := ReadTextChunk(dir, bot, "long.txt", offset, def.WorkspaceToolReadMaxBytes, def.WorkspaceFileMaxBytes)
		if err != nil {
			t.Fatalf("ReadTextChunk(offset=%d) failed: %v", offset, err)
		}
		chunks++
		if totalSize != int64(len(fullText)) {
			t.Fatalf("totalSize = %d, want %d", totalSize, len(fullText))
		}
		if int64(len(chunk)) > def.WorkspaceToolReadMaxBytes {
			t.Fatalf("chunk %d exceeded %d bytes: %d", chunks, def.WorkspaceToolReadMaxBytes, len(chunk))
		}
		if !utf8.ValidString(chunk) {
			t.Fatalf("chunk %d cut mid UTF-8 rune", chunks)
		}
		assembled.WriteString(chunk)
		if !hasMore {
			break
		}
		if nextOffset <= offset {
			t.Fatalf("nextOffset %d did not advance from %d", nextOffset, offset)
		}
		offset = nextOffset
	}
	if chunks < 3 || assembled.String() != fullText {
		t.Fatalf("segmented read mismatch: chunks=%d assembled=%d want=%d", chunks, assembled.Len(), len(fullText))
	}

	// 2. Text editor copy (4 MiB cap): 4 MiB accepted, 4 MiB + 1 rejected with ErrTooLarge.
	editorMax := strings.Repeat("a", int(def.WorkspaceTextEditorMaxBytes))
	if err := UploadFile(dir, bot, "editor-ok.txt", []byte(editorMax)); err != nil {
		t.Fatal(err)
	}
	txt, ver, err := ReadEditorTextWithLimit(dir, bot, "editor-ok.txt", def.WorkspaceTextEditorMaxBytes)
	if err != nil || len(txt) != len(editorMax) || ver == "" {
		t.Fatalf("expected 4 MiB editor read to succeed: len=%d err=%v", len(txt), err)
	}
	if err := SaveEditorCopyWithLimit(dir, bot, "editor-ok.txt", ver, "editor-copy.txt", editorMax, def.WorkspaceTextEditorMaxBytes, def.WorkspaceFileMaxBytes); err != nil {
		t.Fatalf("expected 4 MiB editor save copy to succeed: %v", err)
	}
	if err := SaveEditorCopyWithLimit(dir, bot, "editor-ok.txt", ver, "editor-too-big.txt", editorMax+"x", def.WorkspaceTextEditorMaxBytes, def.WorkspaceFileMaxBytes); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("expected 4 MiB + 1 save copy to fail with ErrTooLarge, got %v", err)
	}
	if err := UploadFile(dir, bot, "editor-over.txt", []byte(editorMax+"x")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ReadEditorTextWithLimit(dir, bot, "editor-over.txt", def.WorkspaceTextEditorMaxBytes); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("expected >4 MiB editor read to fail with ErrTooLarge, got %v", err)
	}

	// 3. Patch diff (1 MiB cap): 1 MiB accepted, 1 MiB + 1 rejected with ErrTooLarge.
	patchOK := strings.Repeat("p", int(def.WorkspacePatchMaxBytes))
	if _, err := DiffWithLimit("a.txt", "old\n", patchOK, def.WorkspacePatchMaxBytes); err != nil {
		t.Fatalf("expected 1 MiB diff to succeed: %v", err)
	}
	if _, err := DiffWithLimit("a.txt", "old\n", patchOK+"x", def.WorkspacePatchMaxBytes); err == nil {
		t.Fatal("expected 1 MiB + 1 diff to fail")
	}
	if ValidContentWithLimit(patchOK+"x", def.WorkspacePatchMaxBytes) {
		t.Fatal("expected ValidContentWithLimit to reject 1 MiB + 1")
	}

	// 4. Streaming 2 GiB boundary check via sizeHint & sparse file (0 RAM).
	if err := UploadFileFromReader(dir, bot, "over-2g.bin", strings.NewReader(""), def.WorkspaceFileMaxBytes+1, def.WorkspaceFileMaxBytes); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("expected ErrTooLarge for 2 GiB + 1 hint, got %v", err)
	}
	sparsePath := filepath.Join(wsDir, "sparse-over-2g.bin")
	sf, err := os.Create(sparsePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := sf.Truncate(def.WorkspaceFileMaxBytes + 1); err != nil {
		_ = sf.Close()
		t.Fatal(err)
	}
	_ = sf.Close()
	if _, _, err := OpenDownloadFile(dir, bot, "sparse-over-2g.bin", def.WorkspaceFileMaxBytes); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("expected OpenDownloadFile to reject >2 GiB sparse file with ErrTooLarge, got %v", err)
	}
}
