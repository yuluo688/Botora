package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInterjectionContextOnlyIncludesPendingSameParent(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	parent, err := db.SubmitChat("b1", "context-parent", "原任务", "")
	if err != nil {
		t.Fatal(err)
	}
	parent, err = db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	first, _, err := db.SubmitInterjection("b1", "context-first", "先选红色", parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	unrelated, err := db.SubmitChat("b1", "context-unrelated", "无关的排队消息", "")
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := db.SubmitInterjection("b1", "context-second", "改成蓝色", parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	_, normal, _, err := db.BudgetedChatContext(second, 8192)
	if err != nil || len(normal) != 0 {
		t.Fatalf("normal context unexpectedly includes pending messages: %+v %v", normal, err)
	}
	_, turns, _, err := db.BudgetedInterjectionContext(second, parent.ID, 8192)
	if err != nil || len(turns) != 1 || turns[0].TaskID != first.ID || turns[0].Reply != "" {
		t.Fatalf("pending context: %+v %v", turns, err)
	}
	_, limited, older, err := db.BudgetedInterjectionContext(second, parent.ID, 1)
	if err != nil || len(limited) != 0 || older == 0 {
		t.Fatalf("budget must exclude whole pending turn: %+v older=%d err=%v", limited, older, err)
	}
	if err := db.Event(first.ID, authorizedReadEvent, "隔离内容"); err != nil {
		t.Fatal(err)
	}
	_, protected, _, err := db.BudgetedInterjectionContext(second, parent.ID, 8192)
	if err != nil || len(protected) != 0 {
		t.Fatalf("authorized read entered context: %+v %v", protected, err)
	}
	if _, _, _, err := db.BudgetedInterjectionContext(second, unrelated.ID, 8192); !errors.Is(err, ErrConflict) {
		t.Fatalf("wrong parent accepted: %v", err)
	}
	second.BotID = "b2"
	if _, _, _, err := db.BudgetedInterjectionContext(second, parent.ID, 8192); !errors.Is(err, ErrConflict) {
		t.Fatalf("cross-Bot accepted: %v", err)
	}
	t.Log("pending same-parent message included; unrelated pending task and wrong parent/Bot excluded")
}

func TestChatMigrationPreservesDiagnosticsAndWorkspace(t *testing.T) {
	dir := t.TempDir()
	work := filepath.Join(dir, "bots", "b1", "workspace")
	if err := os.MkdirAll(work, 0700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(work, "原有文件.txt")
	if err := os.WriteFile(marker, []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	old, err := sql.Open("sqlite", filepath.Join(dir, "bothub.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = old.Exec(`CREATE TABLE bots(id TEXT PRIMARY KEY,name TEXT NOT NULL,workspace TEXT NOT NULL);
CREATE TABLE tasks(id TEXT PRIMARY KEY,bot_id TEXT NOT NULL REFERENCES bots(id),client_request_id TEXT NOT NULL UNIQUE,goal TEXT NOT NULL,state TEXT NOT NULL,version INTEGER NOT NULL,run_id TEXT NOT NULL,message TEXT NOT NULL,created_at TEXT NOT NULL,updated_at TEXT NOT NULL,site TEXT NOT NULL DEFAULT '',tabs INTEGER NOT NULL DEFAULT 0,automate INTEGER NOT NULL DEFAULT 0);
CREATE TABLE task_events(id INTEGER PRIMARY KEY AUTOINCREMENT,task_id TEXT NOT NULL REFERENCES tasks(id),type TEXT NOT NULL,message TEXT NOT NULL,time TEXT NOT NULL);
INSERT INTO bots VALUES('b1','已有 Bot',?);
INSERT INTO tasks VALUES('fixture-id','b1','a','old fixture','queued',1,'','queued','now','now','',0,0);
INSERT INTO tasks VALUES('preview-id','b1','b','old preview','manual',2,'active','paused','now','now','github',2,0);
INSERT INTO tasks VALUES('public-id','b1','c','old public','queued',1,'','queued','now','now','zhihu',1,1);
INSERT INTO task_events(task_id,type,message,time) VALUES('preview-id','manual','existing event','now');
PRAGMA user_version=3;`, work)
	old.Close()
	if err != nil {
		t.Fatal(err)
	}
	var threadID string
	for range 2 {
		db, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		if err := db.Recover(); err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct{ id, kind, state string }{{"fixture-id", KindFixture, "queued"}, {"preview-id", KindPreview, "interrupted"}, {"public-id", KindPublic, "queued"}} {
			got, err := db.Task(tc.id)
			if err != nil || got.Kind != tc.kind || got.State != tc.state {
				t.Fatalf("legacy task changed: %+v (%v)", got, err)
			}
		}
		c, err := db.Conversation("b1", 0)
		if err != nil || c.ID == "" || len(c.Turns) != 0 || (threadID != "" && c.ID != threadID) {
			t.Fatalf("migration produced wrong thread: %+v (%v)", c, err)
		}
		threadID = c.ID
		bots, err := db.Bots()
		if err != nil || len(bots) != 3 || bots[0].Name != "已有 Bot" {
			t.Fatalf("legacy bot identity not preserved: %+v (%v)", bots, err)
		}
		if got, err := os.ReadFile(marker); err != nil || string(got) != "existing" {
			t.Fatal("workspace data changed", err)
		}
		es, err := db.Events("preview-id", 0)
		if err != nil || len(es) != 2 || es[0].Message != "existing event" {
			t.Fatal("legacy history not preserved", es, err)
		}
		if err = db.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestConversationPaginationAndAtomicCompletion(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for i := range 23 {
		s := fmt.Sprint(i)
		task, err := db.SubmitChat("b1", s, s, "")
		if err != nil {
			t.Fatal(err)
		}
		running, err := db.Claim(t.Context(), "b1")
		if err != nil || running.ID != task.ID {
			t.Fatal("did not claim submitted task", err)
		}
		if _, err := db.CompleteChat(task.ID, task.Version, "must not appear"); !errors.Is(err, ErrConflict) {
			t.Fatal("stale version accepted", err)
		}
		if _, err := db.CompleteChat(task.ID, running.Version, "reply "+s); err != nil {
			t.Fatal(err)
		}
		if _, err := db.CompleteChat(task.ID, running.Version, "duplicate"); !errors.Is(err, ErrConflict) {
			t.Fatal("duplicate completion accepted", err)
		}
	}
	newest, err := db.Conversation("b1", 0)
	if err != nil || len(newest.Turns) != 20 || newest.Turns[0].Prompt != "3" || newest.Turns[19].Reply != "reply 22" || newest.NextBefore == 0 {
		t.Fatalf("latest page incorrect: %+v (%v)", newest, err)
	}
	old, err := db.Conversation("b1", newest.NextBefore)
	if err != nil || len(old.Turns) != 3 || old.Turns[0].Reply != "reply 0" || old.Turns[2].Prompt != "2" || old.NextBefore != 0 {
		t.Fatalf("previous page incorrect: %+v (%v)", old, err)
	}
	current, err := db.SubmitChat("b1", "current", "current", "zhihu")
	if err != nil || current.Kind != KindChatBrowse || current.Tabs != 1 {
		t.Fatal("chat browse did not use the expected kind", err)
	}
	_, prior, older, err := db.ChatContext(current)
	if err != nil || len(prior) != 23 || prior[0].Prompt != "0" || prior[22].Prompt != "22" || older != 0 {
		t.Fatalf("incomplete model context: %d turns, cursor %d (%v)", len(prior), older, err)
	}
}

func TestChatOpenRequiresBrowseReceipt(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const prompt, key = "打开知乎", "open-receipt"
	task, err := db.SubmitChatOpen("b1", key, prompt, "zhihu")
	if err != nil || !task.IsChatOpen() {
		t.Fatal(task, err)
	}
	if _, err := db.SubmitChat("b1", key, prompt, "zhihu"); !errors.Is(err, ErrConflict) {
		t.Fatal("an idempotent retry cannot change the execution mode", err)
	}
	running, err := db.Claim(t.Context(), "b1")
	if err != nil || running.ID != task.ID {
		t.Fatal(running, err)
	}
	if _, err := db.CompleteChat(running.ID, running.Version, "已打开"); !errors.Is(err, ErrConflict) {
		t.Fatal("plain text completed an open task without a receipt", err)
	}
	const address = "https://www.zhihu.com/explore"
	if _, err := db.CompleteBrowse(running.ID, running.Version, "已打开", address, nil); err != nil {
		t.Fatal(err)
	}
	thread, err := db.Conversation("b1", 0)
	if err != nil || len(thread.Turns) != 1 || thread.Turns[0].Browse != address || thread.Turns[0].Reply != "已打开" {
		t.Fatal(thread, err)
	}
}

func TestChatContextRetainsWorkspaceOpenEvent(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	task, err := db.SubmitChat("b1", "open-workspace", "打开知乎", "")
	if err != nil {
		t.Fatal(err)
	}
	running, err := db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Event(task.ID, "browser_workspace", "已打开 Bot 的持久浏览器页面"); err != nil {
		t.Fatal(err)
	}
	finished, err := db.FinishAssistant(task.ID, running.Version, "打开了", BrowseReceipt{}, "", "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if finished.Message != "已打开 Bot 浏览器页面；未登记公开网页回执" {
		t.Fatalf("misleading workspace status: %s", finished.Message)
	}
	current, err := db.SubmitChat("b1", "next-workspace", "之前做了什么", "")
	if err != nil {
		t.Fatal(err)
	}
	_, turns, _, err := db.BudgetedChatContext(current, 8192)
	if err != nil || len(turns) != 1 || !turns[0].WorkspaceOpened || turns[0].Browse != "" {
		t.Fatalf("workspace event lost or mistaken for receipt: %+v, %v", turns, err)
	}
}

func TestOlderChatContextPagesWholeTurnsAndStaysBeforeCurrent(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const count = 24
	long := strings.Repeat("上下文", 540)
	for i := range count {
		key := fmt.Sprintf("turn-%02d", i)
		if _, err := db.SubmitChat("b1", key, key, ""); err != nil {
			t.Fatal(err)
		}
		job, err := db.Claim(t.Context(), "b1")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.CompleteChat(job.ID, job.Version, long+key); err != nil {
			t.Fatal(err)
		}
	}
	current, err := db.SubmitChat("b1", "current", "now", "")
	if err != nil {
		t.Fatal(err)
	}
	current, err = db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CompleteChat(current.ID, current.Version, "current reply"); err != nil {
		t.Fatal(err)
	}
	_, turns, older, err := db.ChatContext(current)
	if err != nil || older == 0 || len(turns) < 5 || len(turns) >= count {
		t.Fatal("bad initial history window", len(turns), older, err)
	}
	for older != 0 {
		batch, next, err := db.OlderChatContext(current, older)
		if err != nil || len(batch) == 0 || next >= older {
			t.Fatal("invalid older history page", len(batch), older, next, err)
		}
		turns = append(batch, turns...)
		older = next
	}
	if len(turns) != count {
		t.Fatal("lost or duplicated history", len(turns))
	}
	for i, turn := range turns {
		key := fmt.Sprintf("turn-%02d", i)
		if turn.Prompt != key || turn.Reply != long+key {
			t.Fatal("history was truncated or out of order", i, turn.Prompt)
		}
	}
	if match, err := db.SearchChatContext(current, "current reply"); err != nil || len(match) != 0 {
		t.Fatal("history lookup returned its current turn", match, err)
	}
}
