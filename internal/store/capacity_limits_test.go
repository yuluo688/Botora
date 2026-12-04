package store

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"botora/internal/limits"
)

func testTinyPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestDiskBlobStorageNoSQLiteBlobAndOrphanCleanup(t *testing.T) {
	dir := t.TempDir()
	staleTmpDir := filepath.Join(dir, mediaDirName)
	if err := os.MkdirAll(staleTmpDir, 0o700); err != nil {
		t.Fatal(err)
	}
	staleFile := filepath.Join(staleTmpDir, mediaTempPrefix+"leftover")
	if err := os.WriteFile(staleFile, []byte("orphan"), 0o600); err != nil {
		t.Fatal(err)
	}

	s, err := OpenWithLimits(dir, limits.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	orphan, err := s.writeMediaBytes([]byte("unreferenced file"), 1024)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ReconcileMedia(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(staleFile); !os.IsNotExist(err) {
		t.Fatalf("expected stale media temp file removed, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(staleTmpDir, filepath.FromSlash(orphan))); !os.IsNotExist(err) {
		t.Fatalf("expected unreferenced file removed, stat err=%v", err)
	}

	// Verify media/attachment tables store metadata (size_bytes, storage_key), not BLOB columns.
	rows, err := s.db.Query(`SELECT name, sql FROM sqlite_master WHERE type='table' AND name IN ('chat_attachments','chat_input_files','chat_input_images','group_message_files','group_message_images','public_screenshots','uploaded_files','uploaded_images')`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	checked := 0
	for rows.Next() {
		var name, ddl string
		if err := rows.Scan(&name, &ddl); err != nil {
			t.Fatal(err)
		}
		checked++
		if strings.Contains(strings.ToUpper(ddl), "BLOB") {
			t.Fatalf("table %s unexpectedly retains BLOB column: %s", name, ddl)
		}
		if !strings.Contains(ddl, "storage_key") {
			t.Fatalf("table %s missing storage_key column: %s", name, ddl)
		}
	}
	if checked != 8 {
		t.Fatalf("expected 8 media/attachment tables, checked %d", checked)
	}

	if _, err := s.CreateBot("test-initial-bot", "测试", ""); err != nil {
		t.Fatal(err)
	}

	filePayload := []byte("hello disk blob")
	fInfo, err := s.SaveUploadedFileFromReader("owner1", "hello.txt", "text/plain", bytes.NewReader(filePayload), int64(len(filePayload)))
	if err != nil {
		t.Fatal(err)
	}
	if fInfo.StorageKey == "" {
		t.Fatal("expected StorageKey populated")
	}
	diskFilePath := filepath.Join(dir, mediaDirName, filepath.FromSlash(fInfo.StorageKey))
	if got, err := os.ReadFile(diskFilePath); err != nil || !bytes.Equal(got, filePayload) {
		t.Fatalf("file payload not on disk (%s): err=%v", diskFilePath, err)
	}

	imgPayload := testTinyPNG(t, 4, 3)
	iInfo, err := s.SaveUploadedImageFromReader("owner1", "pic.png", "image/png", bytes.NewReader(imgPayload), int64(len(imgPayload)))
	if err != nil {
		t.Fatal(err)
	}
	diskImgPath := filepath.Join(dir, mediaDirName, filepath.FromSlash(iInfo.StorageKey))
	if iInfo.Width != 4 || iInfo.Height != 3 {
		t.Fatalf("unexpected PNG dims: %+v", iInfo)
	}
	if _, err := os.Stat(diskImgPath); err != nil {
		t.Fatalf("image payload not on disk (%s): %v", diskImgPath, err)
	}

	// Open streaming handles directly.
	_, of, err := s.OpenChatInputFile(fInfo.ID, "owner1")
	if err != nil {
		t.Fatal(err)
	}
	readBack, _ := io.ReadAll(of)
	_ = of.Close()
	if !bytes.Equal(readBack, filePayload) {
		t.Fatalf("OpenChatInputFile mismatch: %q", readBack)
	}

	_, oi, err := s.OpenChatImage(iInfo.ID, "owner1")
	if err != nil {
		t.Fatal(err)
	}
	readImgBack, _ := io.ReadAll(oi)
	_ = oi.Close()
	if !bytes.Equal(readImgBack, imgPayload) {
		t.Fatalf("OpenChatImage mismatch")
	}

	// Commit message, verify blobs stay intact, delete turn, and confirm disk blobs are garbage-collected.
	task, err := s.SubmitMessage("b1", "owner1", "k-blob", "看图和文件", []string{iInfo.ID}, []string{fInfo.ID}, true, "")
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := s.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	stagedAtt, err := s.StageAttachmentFromReader("out.txt", strings.NewReader("reply disk blob"), 15)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.FinishAssistant(claimed.ID, claimed.Version, "done", "", nil, stagedAtt); err != nil {
		t.Fatal(err)
	}
	attInfos, err := s.TaskAttachmentInfos(t.Context(), "b1", task.ID)
	if err != nil || len(attInfos) != 1 || attInfos[0].Size != 15 {
		t.Fatalf("unexpected TaskAttachmentInfos: %+v err=%v", attInfos, err)
	}

	var attKey string
	if err := s.db.QueryRow(`SELECT storage_key FROM chat_attachments WHERE task_id=? AND position=0`, task.ID).Scan(&attKey); err != nil {
		t.Fatal(err)
	}
	diskAttPath := filepath.Join(dir, mediaDirName, filepath.FromSlash(attKey))
	if _, err := os.Stat(diskAttPath); err != nil {
		t.Fatalf("attachment payload not on disk (%s): %v", diskAttPath, err)
	}

	// Regenerate turn clears superseded assistant output blobs on disk while keeping user inputs intact.
	if _, err := s.RegenerateChatTurn("b1", task.ID, true, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(diskAttPath); !os.IsNotExist(err) {
		t.Fatalf("expected regenerated attachment blob deleted from disk (%s), err=%v", diskAttPath, err)
	}
	if _, err := os.Stat(diskFilePath); err != nil {
		t.Fatalf("user file should survive assistant regeneration: %v", err)
	}
	if _, err := os.Stat(diskImgPath); err != nil {
		t.Fatalf("user image should survive assistant regeneration: %v", err)
	}

	// Startup reconciliation removes expired unattached uploads without touching bound input files.
	expiredFile, err := s.SaveUploadedFile("owner1", "expired.txt", "text/plain", []byte("stale"))
	if err != nil {
		t.Fatal(err)
	}
	expiredPath := filepath.Join(dir, mediaDirName, filepath.FromSlash(expiredFile.StorageKey))
	if _, err := s.db.Exec(`UPDATE uploaded_files SET created_at=0 WHERE id=?`, expiredFile.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.ReconcileMedia(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(expiredPath); !os.IsNotExist(err) {
		t.Fatalf("expected expired unbound file blob deleted from disk (%s), err=%v", expiredPath, err)
	}
	if _, err := os.Stat(diskFilePath); err != nil {
		t.Fatalf("startup reconciliation removed a referenced file: %v", err)
	}
	if _, err := os.Stat(diskImgPath); err != nil {
		t.Fatalf("startup reconciliation removed a referenced image: %v", err)
	}
}

func TestChatInputCountPerItemAndMessageTotalLimits(t *testing.T) {
	// 1. Default counts: 20 files & 10 images allowed per message; 21st file / 11th image rejected.
	defDir := t.TempDir()
	sDef, err := OpenWithLimits(defDir, limits.Default())
	if err != nil {
		t.Fatal(err)
	}
	defer sDef.Close()
	if _, err := sDef.CreateBot("test-initial-bot", "默认配额测试", ""); err != nil {
		t.Fatal(err)
	}

	var fileIDs []string
	for i := 0; i < limits.Default().ChatInputFileMaxCount+1; i++ {
		f, err := sDef.SaveUploadedFile("owner", "f-"+string(rune('a'+i))+".txt", "text/plain", []byte("x"))
		if err != nil {
			t.Fatal(err)
		}
		fileIDs = append(fileIDs, f.ID)
	}
	var imgIDs []string
	pngBytes := testTinyPNG(t, 2, 2)
	for i := 0; i < limits.Default().ChatInputImageMaxCount+1; i++ {
		im, err := sDef.SaveUploadedImage("owner", "p.png", "image/png", pngBytes)
		if err != nil {
			t.Fatal(err)
		}
		imgIDs = append(imgIDs, im.ID)
	}

	if _, err := sDef.SubmitMessage("b1", "owner", "too-many-files", "hi", nil, fileIDs, true, ""); err == nil {
		t.Fatal("expected 21 files to be rejected")
	}
	if _, err := sDef.SubmitMessage("b1", "owner", "too-many-imgs", "hi", imgIDs, nil, true, ""); err == nil {
		t.Fatal("expected 11 images to be rejected")
	}
	if _, err := sDef.SubmitMessage("b1", "owner", "max-valid", "hi", imgIDs[:10], fileIDs[:20], true, ""); err != nil {
		t.Fatalf("expected 10 images + 20 files to succeed: %v", err)
	}

	// Default oversize file/image sizeHint rejected with ErrTooLarge before buffering.
	if _, err := sDef.SaveUploadedFileFromReader("owner", "huge.bin", "application/octet-stream", strings.NewReader(""), limits.Default().ChatInputFileMaxBytes+1); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("expected ErrTooLarge for >128 MiB file hint, got %v", err)
	}
	if _, err := sDef.SaveUploadedImageFromReader("owner", "huge.png", "image/png", strings.NewReader(""), limits.Default().ChatInputImageMaxBytes+1); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("expected ErrTooLarge for >16 MiB image hint, got %v", err)
	}

	// 2. Custom limits validate single item bytes and combined message total across files + images.
	custom := limits.Default()
	custom.ChatInputFileMaxBytes = 100
	custom.ChatInputImageMaxBytes = 200
	custom.ChatMessageMaxTotalBytes = 250
	sCustom, err := OpenWithLimits(t.TempDir(), custom)
	if err != nil {
		t.Fatal(err)
	}
	defer sCustom.Close()
	if _, err := sCustom.CreateBot("test-initial-bot", "自定义限额", ""); err != nil {
		t.Fatal(err)
	}

	if _, err := sCustom.SaveUploadedFile("owner", "over.bin", "application/octet-stream", make([]byte, 101)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("expected ErrTooLarge for 101B > 100B file limit, got %v", err)
	}
	if _, err := sCustom.SaveUploadedImageFromReader("owner", "over.png", "image/png", bytes.NewReader(make([]byte, 201)), 201); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("expected ErrTooLarge for 201B > 200B image limit, got %v", err)
	}

	f1, err := sCustom.SaveUploadedFile("owner", "a.txt", "text/plain", bytes.Repeat([]byte("a"), 100))
	if err != nil {
		t.Fatal(err)
	}
	f2, err := sCustom.SaveUploadedFile("owner", "b.txt", "text/plain", bytes.Repeat([]byte("b"), 100))
	if err != nil {
		t.Fatal(err)
	}
	f3, err := sCustom.SaveUploadedFile("owner", "c.txt", "text/plain", bytes.Repeat([]byte("c"), 51))
	if err != nil {
		t.Fatal(err)
	}
	// Image size is ~70B: 100 + 100 + ~70 = ~270B > 250B!
	im1, err := sCustom.SaveUploadedImage("owner", "small.png", "image/png", pngBytes)
	if err != nil {
		t.Fatal(err)
	}
	if im1.Size+f1.Size+f2.Size > 250 {
		if _, err := sCustom.SubmitMessage("b1", "owner", "sum-over-img", "hi", []string{im1.ID}, []string{f1.ID, f2.ID}, true, ""); !errors.Is(err, ErrTooLarge) {
			t.Fatalf("expected combined files+images > 250B to return ErrTooLarge, got %v", err)
		}
	}
	if _, err := sCustom.SubmitMessage("b1", "owner", "sum-over-files", "hi", nil, []string{f1.ID, f2.ID, f3.ID}, true, ""); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("expected 251B files > 250B message total to return ErrTooLarge, got %v", err)
	}
	if _, err := sCustom.SubmitMessage("b1", "owner", "sum-exact", "hi", nil, []string{f1.ID, f2.ID}, true, ""); err != nil {
		t.Fatalf("expected 200B <= 250B message total to succeed: %v", err)
	}
}
