package store

import (
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

func TestRoutineHistoryBackfilledFromPriorSchema(t *testing.T) {
	dir := t.TempDir()
	old := createHistoricalSchema(t, filepath.Join(dir, dbFilename), 30)
	execMigrationFixture(t, old, `INSERT INTO bots(id,name,workspace) VALUES('b1','旧 Bot','workspace');
INSERT INTO tasks(id,bot_id,client_request_id,goal,state,version,run_id,message,created_at,updated_at)
  VALUES('old-task','b1','internal:routine:old-routine:2026-10-05T09:00:00Z','检查','succeeded',3,'old-run','已完成','2026-10-05T09:00:00Z','2026-10-05T09:00:01Z');
INSERT INTO routines(id,bot_id,name,goal,site,zone,wall_time,enabled,next_at,last_task)
  VALUES('old-routine','b1','历史例程','检查','','UTC','09:00',1,1791277200,'old-task');`)
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	runs, err := db.RoutineRuns("b1", "old-routine", 0)
	want := time.Date(2026, 10, 5, 9, 0, 0, 0, time.UTC).Unix()
	if err != nil || len(runs) != 1 || runs[0].ScheduledAt != want || runs[0].TaskID != "old-task" || runs[0].State != "succeeded" {
		t.Fatalf("routine history was not preserved by migration: %+v %v", runs, err)
	}
}

func TestRoutineRetryBackoffHistoryAndNotification(t *testing.T) {
	dir := t.TempDir()
	db, err := openWithTestBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	at := time.Date(2026, 10, 5, 9, 0, 0, 0, time.UTC)
	r, err := db.AddRoutine(Routine{BotID: "b1", Name: "巡检", Goal: "读取状态", Schedule: ScheduleOnce, RunAt: at.Add(time.Minute).Unix()}, at)
	if err != nil {
		t.Fatal(err)
	}
	at = at.Add(time.Minute)
	if err := db.FireRoutines(at, false); err != nil {
		t.Fatal(err)
	}
	task, err := db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	for want := 2; want <= 3; want++ {
		queued, retry, err := db.RetryRoutineTask(task.ID, task.Version, "模型暂不可用", at)
		if err != nil || !retry || queued.ID != task.ID || queued.RunID != "" || queued.State != "queued" {
			t.Fatalf("retry attempt %d was not queued: %+v %v %v", want, queued, retry, err)
		}
		if want == 2 {
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			db, err = Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			if err := db.Recover(); err != nil {
				t.Fatal(err)
			}
		}
		history, err := db.RoutineRuns("b1", r.ID, 0)
		if err != nil || len(history) != 1 || history[0].Attempts != want || history[0].RetryAt < at.Add(time.Duration(5<<(want-2))*time.Second).Unix() {
			t.Fatalf("retry not persisted: %+v %v", history, err)
		}
		at = time.Unix(history[0].RetryAt, 0)
		if err := db.FireRoutines(at.Add(-time.Second), false); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Claim(t.Context(), "b1"); !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("retry claim escaped backoff: %v", err)
		}
		oldRun := task.RunID
		if err := db.FireRoutines(at, false); err != nil {
			t.Fatal(err)
		}
		task, err = db.Claim(t.Context(), "b1")
		if err != nil || task.ID != queued.ID || task.RunID == oldRun {
			t.Fatalf("retry attempt %d was not reclaimed: %+v %v", want, task, err)
		}
	}
	if _, retry, err := db.RetryRoutineTask(task.ID, task.Version, "模型暂不可用", at); err != nil || retry {
		t.Fatalf("exhausted retry budget: %v %v", retry, err)
	}
	if _, err := db.Transition(task.ID, task.Version, "failed", "最终执行失败"); err != nil {
		t.Fatal(err)
	}
	if err := db.FireRoutines(at.Add(time.Hour), false); err != nil {
		t.Fatal(err)
	}
	runs, err := db.RoutineRuns("b1", r.ID, 0)
	if err != nil || len(runs) != 1 || runs[0].State != "failed" || runs[0].Attempts != 3 || runs[0].RetryAt != 0 {
		t.Fatalf("unexpected terminal run: %+v %v", runs, err)
	}
	if _, err := db.RoutineRuns("b2", r.ID, 0); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("routine history escaped Bot scope: %v", err)
	}
	if earlier, err := db.RoutineRuns("b1", r.ID, runs[0].ScheduledAt); err != nil || len(earlier) != 0 {
		t.Fatalf("history cursor duplicated a run: %+v %v", earlier, err)
	}
	var failures, retries int
	events, err := db.Events(task.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		switch e.Type {
		case "routine_failed":
			failures++
		case "routine_retry":
			retries++
		}
	}
	if failures != 1 || retries != 2 {
		t.Fatalf("unexpected routine events: %+v", events)
	}
}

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
