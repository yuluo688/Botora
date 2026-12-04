package tasks

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf8"

	"botora/internal/limits"
	"botora/internal/sites"
	"botora/internal/store"
)

func TestAttachmentPreviewPerFileAndTotalBudgets(t *testing.T) {
	def := limits.Default()
	if def.AttachmentTextPreviewBytes != 32<<10 || def.AttachmentTextPreviewTotalBytes != 128<<10 {
		t.Fatalf("unexpected preview defaults: %+v", def)
	}

	db, err := store.OpenWithLimits(t.TempDir(), def)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.CreateBot("test-initial-bot", "助手", ""); err != nil {
		t.Fatal(err)
	}

	// Each UTF-8 rune "你" is 3 bytes. Upload a 40 KiB file (> 32 KiB per-file cap)
	// plus four 32 KiB files so combined size (> 168 KiB) exceeds the 128 KiB total budget.
	file40K := strings.Repeat("你", (40<<10)/3)
	file32K := strings.Repeat("你", (32<<10)/3)
	var fileIDs []string
	f0, err := db.SaveUploadedFile("owner", "p0-40k.txt", "text/plain", []byte(file40K))
	if err != nil {
		t.Fatal(err)
	}
	fileIDs = append(fileIDs, f0.ID)
	for i := 1; i <= 5; i++ {
		fi, err := db.SaveUploadedFile("owner", "p"+string(rune('0'+i))+"-32k.txt", "text/plain", []byte(file32K))
		if err != nil {
			t.Fatal(err)
		}
		fileIDs = append(fileIDs, fi.ID)
	}

	task, err := db.SubmitMessage("b1", "owner", "k-preview-budget", "请阅读这些文本附件", nil, fileIDs, true, "")
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	if claimed.ID != task.ID {
		t.Fatalf("claimed %s want %s", claimed.ID, task.ID)
	}

	svc := &Service{db: db}
	conv, _, err := svc.chatContext(claimed)
	if err != nil {
		t.Fatal(err)
	}
	if len(conv.CurrentFiles) != len(fileIDs) {
		t.Fatalf("CurrentFiles = %d, want %d", len(conv.CurrentFiles), len(fileIDs))
	}

	var totalPreview int64
	emptyCount := 0
	for i, f := range conv.CurrentFiles {
		if int64(len(f.TextPreview)) > def.AttachmentTextPreviewBytes {
			t.Fatalf("file %d preview exceeded 32 KiB cap: %d", i, len(f.TextPreview))
		}
		if !utf8.ValidString(f.TextPreview) {
			t.Fatalf("file %d preview cut mid-UTF-8 rune", i)
		}
		totalPreview += int64(len(f.TextPreview))
		if len(f.TextPreview) == 0 {
			emptyCount++
		}
		_ = sites.Site{}
	}
	if len(conv.CurrentFiles[0].TextPreview) == 0 || int64(len(conv.CurrentFiles[0].TextPreview)) > def.AttachmentTextPreviewBytes || len(conv.CurrentFiles[0].TextPreview) >= len(file40K) {
		t.Fatalf("expected 40 KiB file preview truncated at <=32 KiB: len=%d", len(conv.CurrentFiles[0].TextPreview))
	}
	if totalPreview > def.AttachmentTextPreviewTotalBytes {
		t.Fatalf("combined previews %d exceeded 128 KiB budget %d", totalPreview, def.AttachmentTextPreviewTotalBytes)
	}
	if emptyCount == 0 {
		t.Fatalf("expected tail file(s) left without preview after exhausting 128 KiB total budget (total=%d)", totalPreview)
	}
	_ = bytes.MinRead
}
