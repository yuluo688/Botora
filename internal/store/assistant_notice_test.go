package store

import (
	"errors"
	"testing"
)

func TestAssistantNoticeRoundTripAndResume(t *testing.T) {
	dir := t.TempDir()
	db, err := openWithTestBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.SubmitChat("b1", "notice-parent", "请检查当前页面", ""); err != nil {
		t.Fatal(err)
	}
	parent, err := db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	progress := "我正在核对页面中的输入方式。" + ID()[:8]
	parent, err = db.RecordAssistantNotice(parent.ID, parent.Version, progress, false)
	if err != nil || parent.State != "running" || parent.Notice != progress {
		t.Fatal(parent, err)
	}
	if err := db.Event(parent.ID, "browser_action", "程序内部审计事件"); err != nil {
		t.Fatal(err)
	}
	thread, err := db.Conversation("b1", 0)
	if err != nil || len(thread.Turns) != 1 || thread.Turns[0].Notice != progress {
		t.Fatal("machine event replaced the model notice", thread, err)
	}
	if _, err := db.RecordAssistantNotice(parent.ID, parent.Version+1, "过期提示", true); !errors.Is(err, ErrConflict) {
		t.Fatal("stale notice accepted", err)
	}
	help := "我还缺少你收到的那条信息，补充后我会继续。" + ID()[:8]
	parent, err = db.RecordAssistantNotice(parent.ID, parent.Version, help, true)
	if err != nil || parent.State != "waiting_user" || parent.Notice != help || parent.Message != "" {
		t.Fatal(parent, err)
	}
	if _, err := db.RecordAssistantNotice(parent.ID, parent.Version, "暂停后不应继续发布", false); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := db.Task(parent.ID)
	if err != nil || loaded.Notice != help {
		t.Fatal("notice did not survive reopen", loaded, err)
	}
	_, resumed, created, err := db.SubmitResumingInterjection("b1", "notice-supplement", "已补充，请继续", loaded)
	if err != nil || !created || resumed.State != "running" || resumed.Notice != "" {
		t.Fatal("stale help notice survived resume", resumed, created, err)
	}
	thread, err = db.Conversation("b1", 0)
	if err != nil || thread.Turns[0].Notice != "" {
		t.Fatal(thread, err)
	}
}
