package store

import (
	"database/sql"
	"errors"
	"testing"
)

func TestBrowserWorkspaceMigrationAndScopedCheckpoint(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	const home, item = "https://example.org/", "https://example.org/news"
	receipt := BrowseReceipt{URL: home}
	newTask := func(key string) Task {
		t.Helper()
		submitted, err := db.SubmitMessage("b1", key, "请查看网页", true, "")
		if err != nil {
			t.Fatal(err)
		}
		job, err := db.Claim(t.Context(), "b1")
		if err != nil || job.ID != submitted.ID {
			t.Fatal(job, err)
		}
		return job
	}
	old := newTask("before-migration")
	if _, err := db.FinishAssistant(old.ID, old.Version, "旧回复", receipt, "", "", nil, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.Exec(`DROP TABLE chat_attachment_extras; DROP TABLE conversation_summaries; DROP TABLE public_screenshots; ALTER TABLE browse_artifacts DROP COLUMN evidence; DROP TABLE bot_browser_workspaces; PRAGMA user_version=8;`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if reply, err := db.ChatReply(old.ID); err != nil || reply != "旧回复" {
		t.Fatal(reply, err)
	}
	if _, err := db.BrowserWorkspace("b1"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("old receipts must not be automatically restored", err)
	}
	if _, err := db.CreateBot("other", "另一个 Bot", ""); err != nil {
		t.Fatal(err)
	}
	job := newTask("verified")
	w := BrowserWorkspace{Pages: []BrowserPage{{ID(), "首页", home}, {ID(), "新闻", item}}}
	w.Selected = w.Pages[0].ID
	for _, target := range []string{"https://example.com/", "https://example.org/captcha/", item + "?secret=1"} {
		bad := BrowserWorkspace{Pages: append([]BrowserPage(nil), w.Pages...), Selected: w.Selected}
		bad.Pages[1].URL = target
		if _, err := db.FinishAssistant(job.ID, job.Version, "不能保存", receipt, "", "", &bad, nil); !errors.Is(err, ErrConflict) {
			t.Fatalf("unapproved checkpoint %s: %v", target, err)
		}
		if got, err := db.BrowseArtifact(job.ID); err != nil || got != "" {
			t.Fatal("invalid pages should roll back the whole receipt", got, err)
		}
	}
	if _, err = db.FinishAssistant(job.ID, job.Version, "已核对", receipt, "", "", &w, nil); err != nil {
		t.Fatal(err)
	}
	saved, err := db.BrowserWorkspace("b1")
	if err != nil || len(saved.Pages) != 2 || saved.Selected != w.Selected || saved.Revision == "" {
		t.Fatal(saved, err)
	}
	if _, err := db.BrowserWorkspace("b2"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("checkpoint visible to another Bot", err)
	}
	if err := db.ClearBrowserWorkspace("b2", saved.Revision); !errors.Is(err, ErrConflict) {
		t.Fatal("cross-Bot revision was used to delete checkpoint", err)
	}
	if err := db.SelectBrowserPage("b1", saved.Revision, ID()); !errors.Is(err, ErrConflict) {
		t.Fatal("unknown page selected", err)
	}
	if err := db.SelectBrowserPage("b1", saved.Revision, w.Pages[1].ID); err != nil {
		t.Fatal(err)
	}
	blocked := newTask("blocked")
	if _, err := db.FinishAssistant(blocked.ID, blocked.Version, "", receipt, "", "没有完成", &w, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := db.BrowserWorkspace("b1"); err != nil || got.Revision != saved.Revision || got.Selected != w.Pages[1].ID {
		t.Fatal("failed task replaced the saved checkpoint", got, err)
	}
	replacement := newTask("replacement")
	if _, err := db.FinishAssistant(replacement.ID, replacement.Version, "新回复", receipt, "", "", &w, nil); err != nil {
		t.Fatal(err)
	}
	if err := db.ClearBrowserWorkspace("b1", saved.Revision); !errors.Is(err, ErrConflict) {
		t.Fatal("stale revision cleared newer checkpoint", err)
	}
	if got, err := db.BrowseArtifact(old.ID); err != nil || got != home {
		t.Fatal("old task receipt was changed", got, err)
	}
}
