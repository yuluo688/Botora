package tasks

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"botora/internal/limits"
	"botora/internal/sites"
	"botora/internal/store"
	"botora/internal/teststore"
)

func newTestAssistantWithLimits(t *testing.T, l limits.Limits) *assistantRun {
	t.Helper()
	return newTestAssistantInDir(t, t.TempDir(), l)
}

func newTestAssistantInDir(t *testing.T, dir string, l limits.Limits) *assistantRun {
	t.Helper()
	db, err := store.OpenWithLimits(dir, l)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.CreateBot("test-initial-bot", "通用助手", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SubmitChat("b1", "source", "原始目标", ""); err != nil {
		t.Fatal(err)
	}
	task, err := db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	return &assistantRun{
		s:       &Service{db: db},
		r:       &run{t: task, ctx: t.Context(), gen: 1, opt: &Options{}},
		goal:    task.Goal,
		allowed: make(map[string]sites.Site),
	}
}

func TestAttachTextFileLimitsAndSingleAttachment(t *testing.T) {
	maxText := limits.Default().BotTextAttachmentMaxBytes
	for _, tc := range []struct{ name, content string }{
		{"../report.txt", "hello"},
		{`C:\secret.txt`, "hello"},
		{".md", "hello"},
		{"report.html", "hello"},
		{"report.txt", ""},
		{"report.txt", "bad\x00content"},
		{"report.txt", strings.Repeat("a", int(maxText)+1)},
	} {
		a := newTestAssistant(t)
		if _, err := a.attachTextFile(context.Background(), map[string]string{"name": tc.name, "content": tc.content}); err == nil || a.attachment != nil {
			t.Fatalf("accepted invalid file %q", tc.name)
		}
	}
	a := newTestAssistant(t)
	exact := strings.Repeat("a", int(maxText))
	if _, err := a.attachTextFile(context.Background(), map[string]string{"name": "计划.md", "content": exact}); err != nil {
		t.Fatal(err)
	}
	if a.attachment.Name != "计划.md" || a.attachment.Size != maxText {
		t.Fatal(a.attachment)
	}
	if _, err := a.attachTextFile(context.Background(), map[string]string{"name": "计划.md", "content": "dup"}); err == nil {
		t.Fatal("duplicate filename accepted")
	}
	for i := 1; i < a.s.Limits().BotAttachmentMaxCount; i++ {
		if _, err := a.attachTextFile(context.Background(), map[string]string{"name": fmt.Sprintf("note-%d.txt", i), "content": "ok"}); err != nil {
			t.Fatalf("unexpected error on attachment #%d: %v", i+1, err)
		}
	}
	if _, err := a.attachTextFile(context.Background(), map[string]string{"name": "overflow.txt", "content": "overflow"}); err == nil {
		t.Fatal("overflow attachment accepted")
	}
}

func TestWorkspaceAttachmentScopedAndTransactional(t *testing.T) {
	dir := t.TempDir()
	db, err := teststore.OpenWithBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.SubmitChat("b1", "workspace-attach-test", "获取文件", ""); err != nil {
		t.Fatal(err)
	}
	job, err := db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	for _, bot := range []string{"b1", "b2"} {
		if err = os.MkdirAll(filepath.Join(dir, "bots", bot, "workspace", "docs"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err = os.WriteFile(filepath.Join(dir, "bots", "b1", "workspace", "docs", "same.bin"), []byte{0, 1, 2, 255}, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "bots", "b2", "workspace", "docs", "same.bin"), []byte("other bot"), 0600); err != nil {
		t.Fatal(err)
	}
	a := &assistantRun{s: &Service{db: db}, r: &run{t: job, ctx: t.Context(), gen: 1, opt: &Options{}}}
	for _, path := range []string{"../b2/workspace/docs/same.bin", `C:\private.txt`, "docs/../../b2/workspace/docs/same.bin", "docs/missing.bin"} {
		if _, err := a.attachWorkspaceFile(t.Context(), map[string]string{"path": path}); err == nil || a.attachment != nil {
			t.Fatalf("accepted unsafe path %q", path)
		}
	}
	link := filepath.Join(dir, "bots", "b1", "workspace", "link.bin")
	if os.Symlink(filepath.Join(dir, "bots", "b2", "workspace", "docs", "same.bin"), link) == nil {
		if _, err := a.attachWorkspaceFile(t.Context(), map[string]string{"path": "link.bin"}); err == nil {
			t.Fatal("accepted symlink")
		}
	} else {
		t.Log("symlink creation unavailable; symlink case skipped")
	}
	if _, err := a.attachWorkspaceFile(t.Context(), map[string]string{"path": "docs/same.bin"}); err != nil {
		t.Fatal(err)
	}
	if a.attachment == nil || a.attachment.Staged == nil {
		t.Fatal("expected disk-staged attachment")
	}
	stagedFile, err := a.attachment.Staged.Open()
	if err != nil {
		t.Fatal(err)
	}
	stagedBytes, err := io.ReadAll(stagedFile)
	_ = stagedFile.Close()
	if err != nil || string(stagedBytes) != string([]byte{0, 1, 2, 255}) {
		t.Fatalf("wrong staged Bot data: %v %x", err, stagedBytes)
	}
	if err = os.WriteFile(filepath.Join(dir, "bots", "b1", "workspace", "docs", "same.bin"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if !a.s.finishAssistantGeneration(a, 1, "已附文件", nil) {
		t.Fatal("finish failed")
	}
	file, err := db.ChatAttachment("b1", job.ID)
	if err != nil || string(file.Data) != string([]byte{0, 1, 2, 255}) {
		t.Fatal(file, err)
	}
	if _, err = db.ChatAttachment("b2", job.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("cross-bot attachment", err)
	}
}

func TestWorkspaceAttachmentEmptyAndBlocked(t *testing.T) {
	for _, blocked := range []bool{false, true} {
		dir := t.TempDir()
		db, err := teststore.OpenWithBot(dir)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = db.SubmitChat("b1", "empty-attach", "获取文件", ""); err != nil {
			t.Fatal(err)
		}
		job, err := db.Claim(t.Context(), "b1")
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(dir, "bots", "b1", "workspace", "empty.txt"), []byte{}, 0600); err != nil {
			t.Fatal(err)
		}
		a := &assistantRun{s: &Service{db: db}, r: &run{t: job, ctx: t.Context(), gen: 1, opt: &Options{}}}
		if _, err = a.attachWorkspaceFile(t.Context(), map[string]string{"path": "empty.txt"}); err != nil {
			t.Fatal(err)
		}
		if blocked {
			a.blocked = "未完成"
		}
		if !a.s.finishAssistantGeneration(a, 1, "回复", nil) {
			t.Fatal("finish failed")
		}
		file, err := db.ChatAttachment("b1", job.ID)
		if blocked {
			if !errors.Is(err, sql.ErrNoRows) {
				t.Fatal("blocked file delivered", err)
			}
		} else if err != nil || len(file.Data) != 0 {
			t.Fatal("empty file lost", file, err)
		}
		db.Close()
	}
}

func TestMultipleWorkspaceAttachmentsBoundaries(t *testing.T) {
	for _, mode := range []string{"success", "blocked", "stale", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			a := newTestAssistant(t)
			maxCount := a.s.Limits().BotAttachmentMaxCount
			names := make([]string, maxCount)
			for i := 0; i < maxCount; i++ {
				names[i] = fmt.Sprintf("f%02d.bin", i+1)
				if err := a.s.db.UploadWorkspaceFile("b1", names[i], []byte(names[i])); err != nil {
					t.Fatal(err)
				}
			}
			overflowName := fmt.Sprintf("f%02d.bin", maxCount+1)
			if err := a.s.db.UploadWorkspaceFile("b1", overflowName, []byte(overflowName)); err != nil {
				t.Fatal(err)
			}
			for _, name := range names {
				if _, err := a.attachWorkspaceFile(t.Context(), map[string]string{"path": name}); err != nil {
					t.Fatal(name, err)
				}
			}
			if _, err := a.attachWorkspaceFile(t.Context(), map[string]string{"path": overflowName}); err == nil {
				t.Fatal("file count exceeded")
			}
			switch mode {
			case "blocked":
				a.blocked = "blocked"
			case "stale":
				a.r.gen = 2
			case "cancelled":
				a.r.t.State = "cancelled"
			}
			a.s.finishAssistantGeneration(a, 1, "reply", nil)
			for i, name := range names {
				file, err := a.s.db.ChatAttachmentAt("b1", a.r.t.ID, i)
				if mode == "success" {
					if err != nil || file.Name != name || string(file.Data) != name {
						t.Fatal(i, file, err)
					}
				} else if !errors.Is(err, sql.ErrNoRows) {
					t.Fatal("unexpected delivery", i, err)
				}
				if _, err = a.s.db.ChatAttachmentAt("b2", a.r.t.ID, i); !errors.Is(err, sql.ErrNoRows) {
					t.Fatal("cross bot", i, err)
				}
			}
		})
	}

	// Custom limits validate per-file, per-turn total, and duplicate-filename caps without huge allocations.
	custom := limits.Default()
	custom.BotAttachmentMaxBytes = 100
	custom.BotTurnAttachmentTotalBytes = 150
	a := newTestAssistantWithLimits(t, custom)
	if err := a.s.db.UploadWorkspaceFile("b1", "single.bin", make([]byte, 100)); err != nil {
		t.Fatal(err)
	}
	if err := a.s.db.UploadWorkspaceFile("b1", "too-big.bin", make([]byte, 101)); err != nil {
		t.Fatal(err)
	}
	if err := a.s.db.UploadWorkspaceFile("b1", "half.bin", make([]byte, 50)); err != nil {
		t.Fatal(err)
	}
	if err := a.s.db.UploadWorkspaceFile("b1", "extra.bin", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if _, err := a.attachWorkspaceFile(t.Context(), map[string]string{"path": "too-big.bin"}); err == nil {
		t.Fatal("oversize single attachment accepted")
	}
	if _, err := a.attachWorkspaceFile(t.Context(), map[string]string{"path": "single.bin"}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.attachWorkspaceFile(t.Context(), map[string]string{"path": "half.bin"}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.attachWorkspaceFile(t.Context(), map[string]string{"path": "extra.bin"}); err == nil {
		t.Fatal("turn total size exceeded")
	}
	if _, err := a.attachWorkspaceFile(t.Context(), map[string]string{"path": "single.bin"}); err == nil {
		t.Fatal("duplicate accepted")
	}

	// Verify default 256 MiB per-attachment rejection with sparse file (0 RAM).
	defDir := t.TempDir()
	def := newTestAssistantInDir(t, defDir, limits.Default())
	wsOversize := filepath.Join(defDir, "bots", "b1", "workspace", "oversize.bin")
	if err := os.MkdirAll(filepath.Dir(wsOversize), 0o700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(wsOversize)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(def.s.Limits().BotAttachmentMaxBytes + 1); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	_ = f.Close()
	if _, err := def.attachWorkspaceFile(t.Context(), map[string]string{"path": "oversize.bin"}); err == nil {
		t.Fatal("expected >256 MiB workspace attachment rejection")
	}
}

func TestTextAttachmentNeverCommitsForBlockedOrStaleGeneration(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*assistantRun)
	}{
		{"blocked", func(a *assistantRun) { a.blocked = "需要人工处理" }},
		{"late browser failure", func(a *assistantRun) { a.browserOpenAttempted = true }},
		{"stale generation", func(a *assistantRun) { a.r.gen = 2 }},
		{"cancelled", func(a *assistantRun) { a.r.t.State = "cancelled" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newTestAssistant(t)
			if _, err := a.attachTextFile(context.Background(), map[string]string{"name": "note.txt", "content": "draft"}); err != nil {
				t.Fatal(err)
			}
			tc.setup(a)
			a.s.finishAssistantGeneration(a, 1, "结果", nil)
			if _, err := a.s.db.ChatAttachment("b1", a.r.t.ID); !errors.Is(err, sql.ErrNoRows) {
				t.Fatalf("uncommitted attachment available: %v", err)
			}
		})
	}
}
