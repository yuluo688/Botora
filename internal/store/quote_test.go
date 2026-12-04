package store

import (
	"errors"
	"strings"
	"testing"
)

func TestSubmitMessageWithQuoteAndRegeneratePreservesQuote(t *testing.T) {
	db, err := openWithTestBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	quote := &MessageQuote{
		Text:       "这是上一条长回复的完整内容",
		Role:       "assistant",
		SenderName: "研究助手",
		TaskID:     "prev-task-1",
	}
	task, err := db.SubmitMessage("b1", "owner1", "quote-req-1", "展开第二点", nil, nil, true, "", quote)
	if err != nil {
		t.Fatal(err)
	}
	if task.Goal != "展开第二点" {
		t.Fatalf("expected clean task goal without quoted text, got %q", task.Goal)
	}

	// Idempotent retry with identical quote succeeds; mismatching quote fails with ErrConflict.
	retry, err := db.SubmitMessage("b1", "owner1", "quote-req-1", "展开第二点", nil, nil, true, "", quote)
	if err != nil || retry.ID != task.ID {
		t.Fatalf("expected idempotent retry, got task=%+v err=%v", retry, err)
	}
	if _, err := db.SubmitMessage("b1", "owner1", "quote-req-1", "展开第二点", nil, nil, true, "", &MessageQuote{Text: "另一段引用"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict on mismatched quote, got %v", err)
	}

	conv, err := db.Conversation("b1", 0)
	if err != nil || len(conv.Turns) != 1 {
		t.Fatalf("unexpected conversation: %+v err=%v", conv, err)
	}
	turn := conv.Turns[0]
	if turn.Prompt != "展开第二点" {
		t.Fatalf("expected clean prompt, got %q", turn.Prompt)
	}
	if turn.Quote == nil || turn.Quote.Text != quote.Text || turn.Quote.SenderName != quote.SenderName || turn.Quote.TaskID != quote.TaskID {
		t.Fatalf("expected turn quote preserved, got %+v", turn.Quote)
	}

	// Complete and regenerate turn; quote must survive task_events cleanup.
	claimed, err := db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatalf("claim failed: err=%v", err)
	}
	if _, err := db.CompleteChat(claimed.ID, claimed.Version, "好的，第二点是这样。"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.RegenerateChatTurn("b1", claimed.ID, true, nil); err != nil {
		t.Fatal(err)
	}
	convAfter, err := db.Conversation("b1", 0)
	if err != nil || len(convAfter.Turns) != 1 || convAfter.Turns[0].Quote == nil || convAfter.Turns[0].Quote.Text != quote.Text {
		t.Fatalf("expected quote preserved after regenerate, got %+v err=%v", convAfter, err)
	}

	// Quote must never show up in user-visible steps.
	for _, step := range convAfter.Turns[0].Steps {
		if step.Type == messageQuoteEvent {
			t.Fatalf("unexpected message_quote leaked into steps: %+v", step)
		}
	}
}

func TestNormalizeMessageQuoteClipsAndRejectsInvalid(t *testing.T) {
	if _, err := NormalizeMessageQuote(&MessageQuote{Text: "   "}); !errors.Is(err, ErrInvalidQuote) {
		t.Fatalf("expected ErrInvalidQuote for blank text, got %v", err)
	}
	if _, err := NormalizeMessageQuote(&MessageQuote{Text: "ok", Role: "system"}); !errors.Is(err, ErrInvalidQuote) {
		t.Fatalf("expected ErrInvalidQuote for unsupported role, got %v", err)
	}
	longText := strings.Repeat("甲", maxMessageQuoteRunes+50)
	normalized, err := NormalizeMessageQuote(&MessageQuote{Text: longText, Role: "assistant"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(normalized.Text, "…") || len([]rune(normalized.Text)) != maxMessageQuoteRunes+1 {
		t.Fatalf("expected clipped quote, got rune count %d", len([]rune(normalized.Text)))
	}
}

func TestGroupQuotePersistsWithoutFalseMentions(t *testing.T) {
	db, err := openWithTestBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.CreateBot("b2-req", "技术架构", "架构"); err != nil {
		t.Fatal(err)
	}
	group, err := db.CreateGroup("grp-quote", "评审组", "话题", "mention", 2, []string{"b1", "b2"})
	if err != nil {
		t.Fatal(err)
	}

	quote := &MessageQuote{
		Text:       "请 @技术架构 看下接口设计",
		Role:       "bot",
		SenderName: "Bot 01",
		MessageID:  1,
	}
	run, msg, _, err := db.SubmitGroupMessageWithMedia(group.ID, "owner", "grp-q-1", "我同意这个结论", nil, nil, nil, true, quote)
	if err != nil {
		t.Fatal(err)
	}
	if msg.Body != "我同意这个结论" || msg.Quote == nil || msg.Quote.Text != quote.Text {
		t.Fatalf("unexpected group message: %+v", msg)
	}
	if run.TriggerMessageID != msg.ID {
		t.Fatalf("unexpected trigger id: %+v", run)
	}

	// Retry idempotency checks quote too.
	if _, _, _, err := db.SubmitGroupMessageWithMedia(group.ID, "owner", "grp-q-1", "我同意这个结论", nil, nil, nil, true, &MessageQuote{Text: "其他"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict on mismatched group quote, got %v", err)
	}

	conv, err := db.GroupConversation(group.ID, 0)
	if err != nil || len(conv.Messages) < 2 {
		t.Fatalf("unexpected group conv: %+v err=%v", conv, err)
	}
	if conv.Messages[0].Body != "我同意这个结论" || conv.Messages[0].Quote == nil || conv.Messages[0].Quote.Text != quote.Text {
		t.Fatalf("expected stored quote on group user message, got %+v", conv.Messages[0])
	}
	// In mention mode with no @mention in user's body, it falls back to all members starting with b1, not b2 alone.
	if conv.Messages[1].SenderBotID != "b1" {
		t.Fatalf("expected quoted @技术架构 not to trigger mention routing, got first bot %q", conv.Messages[1].SenderBotID)
	}
}
