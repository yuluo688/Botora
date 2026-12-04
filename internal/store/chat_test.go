package store

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestInterjectionContextOnlyIncludesPendingSameParent(t *testing.T) {
	db, err := openWithTestBot(t.TempDir())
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
	if _, _, _, err := db.BudgetedInterjectionContext(second, unrelated.ID, 8192); !errors.Is(err, ErrConflict) {
		t.Fatalf("wrong parent accepted: %v", err)
	}
	second.BotID = "b2"
	if _, _, _, err := db.BudgetedInterjectionContext(second, parent.ID, 8192); !errors.Is(err, ErrConflict) {
		t.Fatalf("cross-Bot accepted: %v", err)
	}
	t.Log("pending same-parent message included; unrelated pending task and wrong parent/Bot excluded")
}

func TestConversationPaginationAndAtomicCompletion(t *testing.T) {
	db, err := openWithTestBot(t.TempDir())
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
	db, err := openWithTestBot(t.TempDir())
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
	if _, err := db.CompleteBrowse(running.ID, running.Version, "已打开", address); err != nil {
		t.Fatal(err)
	}
	thread, err := db.Conversation("b1", 0)
	if err != nil || len(thread.Turns) != 1 || thread.Turns[0].Browse != address || thread.Turns[0].Reply != "已打开" {
		t.Fatal(thread, err)
	}
}

func TestChatContextRetainsWorkspaceOpenEvent(t *testing.T) {
	db, err := openWithTestBot(t.TempDir())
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
	finished, err := db.FinishAssistant(task.ID, running.Version, "打开了", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if finished.Message != "已打开 Bot 浏览器页面" {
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
	db, err := openWithTestBot(t.TempDir())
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

func TestRegenerateChatTurnClearsArtifactsAndPreservesTurnPositionAndInputs(t *testing.T) {
	db, err := openWithTestBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	welcomeBot, _, err := db.CreateBotWithRequest(BotCreation{
		Key:           "welcome-bot",
		Name:          "助手",
		RequestedRole: "日常问答",
		Role:          "日常问答",
		Welcome:       "你好，我是助手！",
	})
	if err != nil {
		t.Fatal(err)
	}
	welcomeConv, err := db.Conversation(welcomeBot.ID, 0)
	if err != nil || len(welcomeConv.Turns) != 1 {
		t.Fatalf("expected welcome turn, got %+v %v", welcomeConv, err)
	}
	if _, err := db.RegenerateChatTurn(welcomeBot.ID, welcomeConv.Turns[0].TaskID, true, nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict regenerating welcome turn, got %v", err)
	}

	img, err := db.SaveUploadedImage("owner-1", "shot.png", "image/png", encodeSamplePNG(8, 8))
	if err != nil {
		t.Fatal(err)
	}
	file, err := db.SaveUploadedFile("owner-1", "notes.txt", "text/plain", []byte("hello"))
	if err != nil {
		t.Fatal(err)
	}
	t1, err := db.SubmitMessage("b1", "owner-1", "regen-1", "第一条问题", []string{img.ID}, []string{file.ID}, true, "")
	if err != nil {
		t.Fatal(err)
	}
	// Busy bot cannot regenerate an already-queued turn.
	if _, err := db.RegenerateChatTurn("b1", t1.ID, true, nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict while queued, got %v", err)
	}

	t1, err = db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Event(t1.ID, "assistant_notice", "旧的过渡提示"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.StartBotExchange(t1.ID, "b1", welcomeBot.ID, "旧的协作"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.FinishAssistant(t1.ID, t1.Version, "第一次旧回复", "", &PublicScreenshot{
		ScreenshotInfo: ScreenshotInfo{URL: "https://example.org", Workspace: true},
		JPEG:           encodeSampleJPEG(8, 8),
	}, &ChatAttachment{Name: "old.txt", Data: []byte("old-att")}); err != nil {
		t.Fatal(err)
	}

	t2, err := db.SubmitMessage("b1", "owner-1", "regen-2", "第二条问题", nil, nil, true, "")
	if err != nil {
		t.Fatal(err)
	}
	t2, err = db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CompleteChat(t2.ID, t2.Version, "第二条回复"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.Exec(`INSERT INTO conversation_summaries SELECT id,?,? FROM conversations WHERE bot_id='b1'`, 1, "stale summary"); err != nil {
		t.Fatal(err)
	}

	beforeConv, err := db.Conversation("b1", 0)
	if err != nil || len(beforeConv.Turns) != 2 {
		t.Fatalf("expected 2 turns before regenerate, got %+v %v", beforeConv, err)
	}
	origTurn1ID := beforeConv.Turns[0].ID

	// Regenerating t1 when model is disabled and not a standalone URL returns ErrChatUnavailable.
	if _, err := db.RegenerateChatTurn("b1", t1.ID, false, nil); !errors.Is(err, ErrChatUnavailable) {
		t.Fatalf("expected ErrChatUnavailable, got %v", err)
	}

	regenerated, err := db.RegenerateChatTurn("b1", t1.ID, true, nil)
	if err != nil {
		t.Fatalf("RegenerateChatTurn failed: %v", err)
	}
	if regenerated.State != "queued" || regenerated.ID != t1.ID {
		t.Fatalf("unexpected regenerated task: %+v", regenerated)
	}

	var summaries int
	_ = db.db.QueryRow(`SELECT count(*) FROM conversation_summaries`).Scan(&summaries)
	if summaries != 0 {
		t.Fatalf("expected stale conversation_summaries cleared, got %d", summaries)
	}

	midConv, err := db.Conversation("b1", 0)
	if err != nil || len(midConv.Turns) != 2 {
		t.Fatalf("expected exact same 2 turns during regeneration, got %+v %v", midConv, err)
	}
	got1 := midConv.Turns[0]
	if got1.ID != origTurn1ID || got1.TaskID != t1.ID || got1.Prompt != "第一条问题" || got1.Reply != "" || got1.State != "queued" {
		t.Fatalf("turn 1 not reset cleanly in place: %+v", got1)
	}
	if len(got1.InputImages) != 1 || got1.InputImages[0].ID != img.ID || len(got1.InputFiles) != 1 || got1.InputFiles[0].ID != file.ID {
		t.Fatalf("turn 1 lost input attachments: %+v", got1)
	}
	if len(got1.Notices) != 0 || len(got1.Exchanges) != 0 || got1.Screenshot != nil || got1.Attachment != nil || len(got1.Steps) != 0 {
		t.Fatalf("turn 1 retained stale assistant artifacts: %+v", got1)
	}

	// Claim and finish regenerated t1; verify t2 context does not leak into t1, and t1 keeps its original position.
	claimed, err := db.Claim(t.Context(), "b1")
	if err != nil || claimed.ID != t1.ID {
		t.Fatalf("expected t1 to be claimed, got %+v %v", claimed, err)
	}
	if _, ctxTurns, _, err := db.ChatContext(claimed); err != nil || len(ctxTurns) != 0 {
		t.Fatalf("regenerated turn 1 must not see future turn 2 in context: %+v %v", ctxTurns, err)
	}
	if _, err := db.FinishAssistant(claimed.ID, claimed.Version, "第一次全新回复", "", nil); err != nil {
		t.Fatal(err)
	}

	afterConv, err := db.Conversation("b1", 0)
	if err != nil || len(afterConv.Turns) != 2 {
		t.Fatalf("expected 2 turns after regenerate completion (no duplicate user message), got %+v %v", afterConv, err)
	}
	if afterConv.Turns[0].ID != origTurn1ID || afterConv.Turns[0].Prompt != "第一条问题" || afterConv.Turns[0].Reply != "第一次全新回复" || afterConv.Turns[1].TaskID != t2.ID {
		t.Fatalf("unexpected turns after regeneration: %+v", afterConv.Turns)
	}

	// Deleting user prompt prevents regeneration.
	if err := db.DeleteChatMessage("b1", t2.ID, "user"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.RegenerateChatTurn("b1", t2.ID, true, nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict regenerating deleted user turn, got %v", err)
	}
}
