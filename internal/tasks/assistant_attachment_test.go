package tasks

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"botora/internal/store"
	"botora/internal/teststore"
)

func TestAttachTextFileLimitsAndSingleAttachment(t *testing.T) {
	for _, tc := range []struct{ name, content string }{
		{"../report.txt", "hello"}, {`C:\secret.txt`, "hello"}, {".md", "hello"}, {"report.html", "hello"}, {"report.txt", ""}, {"report.txt", "bad\x00content"}, {"report.txt", strings.Repeat("a", (32<<10)+1)},
	} {
		a := newTestAssistant(t)
		if _, err := a.attachTextFile(context.Background(), map[string]string{"name": tc.name, "content": tc.content}); err == nil || a.attachment != nil {
			t.Fatalf("accepted invalid file %q", tc.name)
		}
	}
	a := newTestAssistant(t)
	if _, err := a.attachTextFile(context.Background(), map[string]string{"name": "计划.md", "content": "# 计划\n内容"}); err != nil {
		t.Fatal(err)
	}
	if a.attachment.Name != "计划.md" || string(a.attachment.Data) != "# 计划\n内容" {
		t.Fatal(a.attachment)
	}
	if _, err := a.attachTextFile(context.Background(), map[string]string{"name": "second.txt", "content": "second"}); err == nil {
		t.Fatal("second attachment accepted")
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
	if string(a.attachment.Data) != string([]byte{0, 1, 2, 255}) {
		t.Fatal("wrong Bot data")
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
			for _, name := range []string{"a.bin", "b.bin", "c.bin", "d.bin", "e.bin"} {
				if err := a.s.db.UploadWorkspaceFile("b1", name, []byte(name)); err != nil {
					t.Fatal(err)
				}
			}
			for _, name := range []string{"a.bin", "b.bin", "c.bin", "d.bin"} {
				if _, err := a.attachWorkspaceFile(t.Context(), map[string]string{"path": name}); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := a.attachWorkspaceFile(t.Context(), map[string]string{"path": "e.bin"}); err == nil {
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
			for i, name := range []string{"a.bin", "b.bin", "c.bin", "d.bin"} {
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
	a := newTestAssistant(t)
	if err := a.s.db.UploadWorkspaceFile("b1", "large.bin", make([]byte, store.MaxChatAttachmentBytes)); err != nil {
		t.Fatal(err)
	}
	if err := a.s.db.UploadWorkspaceFile("b1", "small.bin", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if _, err := a.attachWorkspaceFile(t.Context(), map[string]string{"path": "large.bin"}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.attachWorkspaceFile(t.Context(), map[string]string{"path": "small.bin"}); err == nil {
		t.Fatal("total size exceeded")
	}
	if _, err := a.attachWorkspaceFile(t.Context(), map[string]string{"path": "large.bin"}); err == nil {
		t.Fatal("duplicate accepted")
	}
}

func TestTextAttachmentNeverCommitsForBlockedOrStaleGeneration(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(*assistantRun)
	}{
		{"blocked", func(a *assistantRun) { a.blocked = "需要人工处理" }},
		{"late browser failure", func(a *assistantRun) { a.publicOpenAttempted = true }},
		{"stale generation", func(a *assistantRun) { a.r.gen = 2 }},
		{"cancelled", func(a *assistantRun) { a.r.t.State = "cancelled" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newTestAssistant(t)
			if _, err := a.attachTextFile(t.Context(), map[string]string{"name": "note.txt", "content": "draft"}); err != nil {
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
