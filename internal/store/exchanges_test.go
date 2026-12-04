package store

import (
	"errors"
	"testing"
)

func TestDelegatedTaskIsQueuedOnceAndReturnsItsReply(t *testing.T) {
	db, err := openWithTestBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	target, err := db.CreateBot("delegation-receiver", "复核", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SubmitChat("b1", "delegate-parent", "请让另一个 Bot 复核", ""); err != nil {
		t.Fatal(err)
	}
	parent, err := db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	id, err := db.DelegateTask(parent, target.ID, "复核文字")
	if err != nil {
		t.Fatal(err)
	}
	if retry, err := db.DelegateTask(parent, target.ID, "复核文字"); err != nil || retry != id {
		t.Fatalf("duplicate delegated task: %s, %s, %v", id, retry, err)
	}
	child, err := db.Claim(t.Context(), target.ID)
	if err != nil || child.ID != id {
		t.Fatalf("delegate did not use the target Bot queue: %+v %v", child, err)
	}
	if _, err := db.DelegateTask(child, parent.BotID, "循环派单"); !errors.Is(err, ErrConflict) {
		t.Fatalf("cycle was not rejected: %v", err)
	}
	if _, err := db.CompleteChat(child.ID, child.Version, "已复核"); err != nil {
		t.Fatal(err)
	}
	result, err := db.DelegatedTask(t.Context(), parent.ID, child.ID)
	if err != nil || result.Reply != "已复核" || result.State != "succeeded" {
		t.Fatalf("unexpected child result: %+v %v", result, err)
	}
	exchanges, err := db.BotExchanges(parent.ID)
	if err != nil || len(exchanges) != 1 || exchanges[0].Reply != result.Reply || exchanges[0].State != result.State {
		t.Fatalf("result not linked to the parent: %+v %v", exchanges, err)
	}
}
