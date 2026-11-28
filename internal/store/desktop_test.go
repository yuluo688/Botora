package store

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"testing"
)

func TestDesktopArtifactFencedAndKeptOutOfChat(t *testing.T) {
	db, err := openWithTestBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.CreateBot("editor", "Editor", ""); err != nil {
		t.Fatal(err)
	}
	task, err := db.SubmitDesktop("b2", "one", "draft a memo")
	if err != nil {
		t.Fatal(err)
	}
	retry, err := db.SubmitDesktop("b2", "one", "draft a memo")
	if err != nil || task.ID != retry.ID || retry.Kind != KindDesktop {
		t.Fatal(task, retry, err)
	}
	task, err = db.Claim(t.Context(), "b2")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.CompleteDesktop(task.ID, task.Version, "not yet"); !errors.Is(err, ErrConflict) {
		t.Fatal("accepted early result", err)
	}
	task, err = db.Transition(task.ID, task.Version, "pausing", "returned")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.CompleteDesktop(task.ID, task.Version-1, "stale result"); !errors.Is(err, ErrConflict) {
		t.Fatal("accepted stale result", err)
	}
	const text = "已审阅的中文文本\n"
	task, err = db.CompleteDesktop(task.ID, task.Version, text)
	if err != nil || task.State != "succeeded" {
		t.Fatal(task, err)
	}
	note, err := db.DesktopNote(task.ID)
	if err != nil || note.Text != text || note.SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(text))) {
		t.Fatal(note, err)
	}
	thread, err := db.Conversation("b2", 0)
	if err != nil || len(thread.Turns) != 0 {
		t.Fatal("desktop content entered the model thread", thread, err)
	}
}

func TestChatDesktopSavesVerifiedArtifactAndReply(t *testing.T) {
	db, err := openWithTestBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const goal = "在隔离编辑器写一份说明"
	task, err := db.SubmitChatDesktop("b1", "editor-key", goal)
	if err != nil {
		t.Fatal(err)
	}
	retry, err := db.SubmitChatDesktop("b1", "editor-key", goal)
	if err != nil || retry.ID != task.ID || !retry.IsChat() {
		t.Fatal(task, retry, err)
	}
	task, err = db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CompleteDesktop(task.ID, task.Version-1, "stale"); !errors.Is(err, ErrConflict) {
		t.Fatal("accepted out-of-date completion", err)
	}
	if _, err := db.CompleteChat(task.ID, task.Version, "未回读的模型回复"); !errors.Is(err, ErrConflict) {
		t.Fatal("text reply must not complete an editor task", err)
	}
	const content = "这是编辑器中的内容，不会复制到聊天历史。"
	task, err = db.CompleteDesktop(task.ID, task.Version, content)
	if err != nil || task.State != "succeeded" {
		t.Fatal(task, err)
	}
	note, err := db.DesktopNote(task.ID)
	if err != nil || note.Text != content {
		t.Fatal(note, err)
	}
	thread, err := db.Conversation("b1", 0)
	if err != nil || len(thread.Turns) != 1 || thread.Turns[0].Kind != KindDesktop || thread.Turns[0].Reply == "" || thread.Turns[0].Reply == content {
		t.Fatal(thread, err)
	}
}
