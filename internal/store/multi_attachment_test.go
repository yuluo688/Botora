package store

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"testing"
)

func TestAttachmentMigrationAndAtomicCommit(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.SubmitChat("b1", "legacy", "old", ""); err != nil {
		t.Fatal(err)
	}
	job, err := s.Claim(context.Background(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.FinishAssistant(job.ID, job.Version, "old reply", BrowseReceipt{}, "", "", nil, nil, &ChatAttachment{Name: "old.txt", Data: []byte("old")}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.Exec(`DROP TABLE chat_attachment_extras; PRAGMA user_version=16`); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	file, err := s.ChatAttachmentAt("b1", job.ID, 0)
	if err != nil || !bytes.Equal(file.Data, []byte("old")) {
		t.Fatal(file, err)
	}
	if _, err = s.SubmitChat("b1", "atomic", "new", ""); err != nil {
		t.Fatal(err)
	}
	job, err = s.Claim(context.Background(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.FinishAssistant(job.ID, job.Version, "reply", BrowseReceipt{}, "", "", nil, nil, &ChatAttachment{Name: "valid.txt", Data: []byte("valid")}, &ChatAttachment{Name: "../invalid", Data: []byte("invalid")})
	if !errors.Is(err, ErrConflict) {
		t.Fatal("expected invalid file rejection", err)
	}
	if _, err = s.ChatAttachmentAt("b1", job.ID, 0); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("partial attachment committed", err)
	}
	thread, err := s.Conversation("b1", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, turn := range thread.Turns {
		if turn.TaskID == job.ID && turn.Reply != "" {
			t.Fatal("partial reply committed", turn)
		}
	}
	if _, err = s.FinishAssistant(job.ID, job.Version, "reply", BrowseReceipt{}, "", "", nil, nil, &ChatAttachment{Name: "one.txt", Data: []byte("1")}, &ChatAttachment{Name: "two.txt", Data: []byte("2")}); err != nil {
		t.Fatal(err)
	}
	thread, err = s.Conversation("b1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(thread.Turns) != 2 || len(thread.Turns[1].Attachments) != 2 || thread.Turns[1].Attachments[1].Name != "two.txt" {
		t.Fatal("incorrect metadata", thread)
	}
	files, err := s.TaskAttachmentInfos(t.Context(), "b1", job.ID)
	if err != nil || len(files) != 2 || files[0].Position != 0 || files[1].Position != 1 || files[1].Name != "two.txt" {
		t.Fatal("incorrect task attachments", files, err)
	}
	if err := s.DeleteChatMessage("b1", job.ID, "assistant"); err != nil {
		t.Fatal(err)
	}
	files, err = s.TaskAttachmentInfos(t.Context(), "b1", job.ID)
	if err != nil || len(files) != 0 {
		t.Fatal("deleted reply attachment metadata visible in task detail", files, err)
	}
	t.Log("schema 16 legacy attachment preserved; invalid second attachment rolls back reply and first file; two-file commit succeeds")
}
