package store

import (
	"database/sql"
	"errors"
	"fmt"
	"testing"
	"time"
)

func TestUpdateAdmissionChecksQueueAndRejectsNewWork(t *testing.T) {
	db, err := openWithTestBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	queued, err := db.SubmitChat("b1", "before-update", "测试任务", "")
	if err != nil {
		t.Fatal(err)
	}
	if paused, err := db.PauseTaskAdmission(false); err != nil || paused {
		t.Fatalf("paused with queued work: %t %v", paused, err)
	}
	if _, err := db.Transition(queued.ID, queued.Version, "cancelled", "取消测试任务"); err != nil {
		t.Fatal(err)
	}
	if paused, err := db.PauseTaskAdmission(false); err != nil || !paused {
		t.Fatalf("could not pause idle store: %t %v", paused, err)
	}
	if _, err := db.SubmitChat("b1", "during-update", "测试任务", ""); !errors.Is(err, ErrUpdateInProgress) {
		t.Fatalf("new work crossed the update boundary: %v", err)
	}
	db.ResumeTaskAdmission()
	if _, err := db.SubmitChat("b1", "during-update", "测试任务", ""); err != nil {
		t.Fatal(err)
	}
}

func TestUnlimitedQueueAndRoutinesPerBot(t *testing.T) {
	db, err := openWithTestBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Previously capped at 20 queued tasks per Bot.
	for i := 1; i <= 25; i++ {
		key := fmt.Sprintf("queue-%d", i)
		if _, err := db.SubmitChat("b1", key, fmt.Sprintf("任务 %d", i), ""); err != nil {
			t.Fatalf("submit #%d failed unexpectedly: %v", i, err)
		}
	}
	// Previously capped at 8 routines per Bot.
	at := time.Date(2026, 11, 23, 8, 0, 0, 0, time.UTC)
	for i := 1; i <= 12; i++ {
		if _, err := db.AddRoutine(Routine{
			BotID: "b1",
			Name:  fmt.Sprintf("例程-%02d", i),
			Goal:  "检查更新",
			Zone:  "UTC",
			At:    "09:00",
		}, at); err != nil {
			t.Fatalf("routine #%d failed unexpectedly: %v", i, err)
		}
	}
	if _, err := db.AddRoutine(Routine{BotID: "b999", Name: "missing", Goal: "g", Zone: "UTC", At: "09:00"}, at); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected sql.ErrNoRows for missing bot, got %v", err)
	}
}

func TestStoreSignalsWakeOnSubmitEventAndTransition(t *testing.T) {
	db, err := openWithTestBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	taskSig := db.TaskSignal()
	eventSig := db.EventSignal()
	task, err := db.SubmitChat("b1", "sig-1", "你好", "")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-taskSig:
	case <-time.After(time.Second):
		t.Fatal("TaskSignal did not fire on SubmitChat")
	}
	select {
	case <-eventSig:
	case <-time.After(time.Second):
		t.Fatal("EventSignal did not fire on SubmitChat")
	}

	claimed, err := db.ClaimNext(t.Context(), nil)
	if err != nil || claimed.ID != task.ID {
		t.Fatalf("ClaimNext failed: %+v %v", claimed, err)
	}
	taskSig = db.TaskSignal()
	eventSig = db.EventSignal()
	if _, err := db.Transition(claimed.ID, claimed.Version, "succeeded", "done"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-taskSig:
	case <-time.After(time.Second):
		t.Fatal("TaskSignal did not fire on terminal transition")
	}
	select {
	case <-eventSig:
	case <-time.After(time.Second):
		t.Fatal("EventSignal did not fire on Transition")
	}
}
