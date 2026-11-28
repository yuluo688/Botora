package store

import (
	"testing"
	"time"
)

func TestOnceReminderDeliversWithoutModelAfterMissedTick(t *testing.T) {
	db, err := openWithTestBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	at := time.Date(2026, 10, 5, 9, 0, 0, 0, time.UTC)
	routine, err := db.AddRoutine(Routine{
		BotID: "b1", Name: "任务完毕提醒", Goal: "任务完毕",
		Kind: RoutineReminder, Schedule: ScheduleOnce, RunAt: at.Add(30 * time.Second).Unix(),
	}, at)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.FireAvailableRoutines(at.Add(29*time.Second), false, false); err != nil {
		t.Fatal(err)
	}
	conversation, err := db.Conversation("b1", 0)
	if err != nil || len(conversation.Turns) != 0 {
		t.Fatal("reminder delivered before it was due", conversation, err)
	}
	for _, tick := range []time.Time{at.Add(3 * time.Minute), at.Add(4 * time.Minute)} {
		if err := db.FireAvailableRoutines(tick, false, false); err != nil {
			t.Fatal(err)
		}
	}
	conversation, err = db.Conversation("b1", 0)
	if err != nil || len(conversation.Turns) != 1 {
		t.Fatal("expected one delivered reminder", conversation, err)
	}
	turn := conversation.Turns[0]
	if turn.Prompt != "" || !turn.PromptDeleted || turn.Reply != "任务完毕" || turn.State != "succeeded" {
		t.Fatalf("unexpected reminder %+v", turn)
	}
	events, err := db.Events(turn.TaskID, 0)
	if err != nil || len(events) != 3 || events[1].Type != "routine_reminder" || events[1].Message != turn.Reply {
		t.Fatal("missing reminder notification", events, err)
	}
	routines, err := db.Routines("b1")
	if err != nil || len(routines) != 1 || routines[0].ID != routine.ID ||
		routines[0].Enabled || routines[0].Next != 0 || routines[0].Last != turn.TaskID {
		t.Fatal("one-time reminder was not completed", routines, err)
	}
	chat, err := db.SubmitChat("b1", "ask-after-delivery", "后续问题", "")
	if err != nil {
		t.Fatal(err)
	}
	_, history, _, err := db.ChatContext(chat)
	if err != nil || len(history) != 0 {
		t.Fatal("internal reminder leaked into model history", history, err)
	}
}

func TestOnceRoutineWaitsForAvailableCapabilities(t *testing.T) {
	db, err := openWithTestBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const page = "https://www.example.org/"
	if _, err := db.SubmitChat("b1", "source", "总结公开网页", page); err != nil {
		t.Fatal(err)
	}
	source, err := db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CompleteBrowse(source.ID, source.Version, "已核对网页", page); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 10, 5, 9, 0, 0, 0, time.UTC)
	routine, err := db.AddRoutine(Routine{
		BotID: "b1", Name: "公开站点摘要", Source: source.ID,
		Kind: RoutineBot, Schedule: ScheduleOnce, RunAt: at.Add(30 * time.Second).Unix(),
	}, at)
	if err != nil {
		t.Fatal(err)
	}
	for _, caps := range [][2]bool{{false, true}, {true, false}} {
		if err := db.FireAvailableRoutines(at.Add(time.Minute), caps[0], caps[1]); err != nil {
			t.Fatal(err)
		}
		list, err := db.Routines("b1")
		if err != nil || len(list) != 1 || !list[0].Enabled || list[0].Next != routine.Next || list[0].Last != "" {
			t.Fatal("unavailable routine should stay pending", list, err)
		}
	}
	if err := db.FireAvailableRoutines(at.Add(10*time.Minute), true, true); err != nil {
		t.Fatal(err)
	}
	list, err := db.Routines("b1")
	if err != nil || len(list) != 1 || list[0].Enabled || list[0].Last == "" {
		t.Fatal("available routine did not enqueue", list, err)
	}
	run, err := db.Task(list[0].Last)
	if err != nil || run.State != "queued" || run.Site != routine.Site || run.Kind != KindChatBrowse {
		t.Fatal("unexpected queued task", run, err)
	}
	events, err := db.Events(run.ID, 0)
	if err != nil || len(events) != 2 || events[1].Type != "routine_triggered" {
		t.Fatal("missing routine dispatch event", events, err)
	}
}
