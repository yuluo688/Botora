package store

import (
	"errors"
	"testing"
	"time"
)

func TestAssistantReceiptAndRetryAcrossSettingsChanges(t *testing.T) {
	db, err := openWithTestBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const goal = "去看看公开文章，保存一份笔记"
	const address = "https://example.org/articles/42"
	initial, err := db.SubmitMessage("b1", "", "initial", goal, nil, nil, true, "")
	if err != nil {
		t.Fatal(err)
	}
	job, err := db.Claim(t.Context(), "b1")
	if err != nil || initial.ID != job.ID {
		t.Fatal(job, err)
	}
	if _, err = db.FinishAssistant(job.ID, job.Version+1, "旧回复", "", nil); !errors.Is(err, ErrConflict) {
		t.Fatal("incorrect version accepted", err)
	}
	if _, err = db.FinishAssistant(job.ID, job.Version, "已完成", "", nil); err != nil {
		t.Fatal(err)
	}
	if got, err := db.SubmitMessage("b1", "", "initial", goal, nil, nil, false, ""); err != nil || got.ID != job.ID || got.Kind != KindChat || got.State != "succeeded" || got.Site != "" {
		t.Fatal(got, err)
	}
	if got, err := db.SubmitChat("b1", "initial", goal, ""); err != nil || got.ID != job.ID {
		t.Fatal(got, err)
	}
	if _, err := db.SubmitMessage("b1", "", "initial", "不同消息", nil, nil, true, ""); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	at := time.Date(2026, 1, 1, 0, 59, 0, 0, time.UTC)
	r, err := db.AddRoutine(Routine{BotID: "b1", Name: "public", Goal: goal, Zone: "UTC", At: "01:00"}, at)
	if err != nil || r.Goal != goal {
		t.Fatal(r, err)
	}
	if err := db.FireRoutines(at.Add(time.Minute), true); err != nil {
		t.Fatal(err)
	}
	replay, err := db.Claim(t.Context(), "b1")
	if err != nil || replay.Kind != KindChat {
		t.Fatal(replay, err)
	}
	standalone, err := db.SubmitMessage("b1", "", "literal", address, nil, nil, false, address)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := db.SubmitMessage("b1", "", "literal", address, nil, nil, true, ""); err != nil || got.ID != standalone.ID || !got.IsChatOpen() {
		t.Fatal(got, err)
	}
}
