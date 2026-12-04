package store

import (
	"errors"
	"testing"
	"time"
)

func addSampleBots(t *testing.T, db *Store) {
	t.Helper()
	for _, name := range []string{"Second", "Third"} {
		if _, err := db.CreateBot(name, name, ""); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPersistentWorkflowLimitsAndRecovery(t *testing.T) {
	dir := t.TempDir()
	db, err := openWithTestBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	addSampleBots(t, db)
	at := time.Date(2026, 1, 1, 0, 58, 0, 0, time.UTC)
	r, err := db.AddRoutine(Routine{BotID: "b3", Name: "每日总结", Goal: "总结重点", Zone: "Asia/Shanghai", At: "09:00"}, at)
	if err != nil || r.Next != at.Add(2*time.Minute).Unix() {
		t.Fatal(r, err)
	}
	if err = db.FireRoutines(at.Add(2*time.Minute), false); err != nil {
		t.Fatal(err)
	}
	if err = db.FireRoutines(at.Add(2*time.Minute+time.Second), false); err != nil {
		t.Fatal(err)
	}
	turn, err := db.Conversation("b3", 0)
	if err != nil || len(turn.Turns) != 1 {
		t.Fatal("scheduler duplicated a task", turn, err)
	}
	if err = db.FireRoutines(at.Add(24*time.Hour+2*time.Minute), false); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Recover(); err != nil {
		t.Fatal(err)
	}
	items, err := db.Routines("b3")
	if err != nil || len(items) != 1 || items[0].Last != turn.Turns[0].TaskID || items[0].Next != at.Add(24*time.Hour+2*time.Minute).Unix() {
		t.Fatal("missed occurrence was not left pending during the previous run", items, err)
	}
	if err = db.FireRoutines(at.Add(48*time.Hour+5*time.Minute), false); err != nil {
		t.Fatal(err)
	}
	turn, err = db.Conversation("b3", 0)
	if err != nil || len(turn.Turns) != 1 {
		t.Fatal("scheduler overlapped a pending occurrence with the active run", turn, err)
	}
	active, err := db.Claim(t.Context(), "b3")
	if err != nil || active.ID != items[0].Last {
		t.Fatal(active, err)
	}
	if _, err := db.CompleteChat(active.ID, active.Version, "总结完成"); err != nil {
		t.Fatal(err)
	}
	if err := db.FireRoutines(at.Add(48*time.Hour+5*time.Minute), false); err != nil {
		t.Fatal(err)
	}
	if err := db.FireRoutines(at.Add(48*time.Hour+6*time.Minute), false); err != nil {
		t.Fatal(err)
	}
	runs, err := db.RoutineRuns("b3", r.ID, 0)
	if err != nil || len(runs) != 2 || runs[0].ScheduledAt != items[0].Next || runs[0].State != "queued" || runs[1].State != "succeeded" {
		t.Fatal("scheduler did not coalesce missed occurrences after the preceding run finished", runs, err)
	}
}

func TestRoutineDST(t *testing.T) {
	r := Routine{Zone: "America/New_York", At: "01:30"}
	between := time.Date(2026, 11, 1, 6, 0, 0, 0, time.UTC)
	if next, err := r.nextAfter(between); err != nil || next != time.Date(2026, 11, 2, 6, 30, 0, 0, time.UTC).Unix() {
		t.Fatal("fall back repeated a day", next, err)
	}
	r.At = "02:30"
	before := time.Date(2026, 3, 8, 0, 0, 0, 0, time.UTC)
	if next, err := r.nextAfter(before); err != nil || next != time.Date(2026, 3, 9, 6, 30, 0, 0, time.UTC).Unix() {
		t.Fatal("spring gap handling", next, err)
	}
	r.Schedule = ScheduleWeekly
	r.Weekdays = []int{int(time.Sunday)}
	if next, err := r.nextAfter(before); err != nil || next != time.Date(2026, 3, 15, 6, 30, 0, 0, time.UTC).Unix() {
		t.Fatal("weekly spring gap handling", next, err)
	}
}

func TestRecurringRoutineFieldsAndIntervalPhase(t *testing.T) {
	db, err := openWithTestBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	at := time.Date(2026, 11, 27, 9, 0, 0, 0, time.UTC)
	weekly := Routine{BotID: "b1", Name: "周末提醒", Goal: "周末计划", Kind: RoutineReminder,
		Schedule: ScheduleWeekly, At: "18:00", Zone: "Asia/Shanghai", Weekdays: []int{6, 0}}
	if saved, err := db.AddRoutine(weekly, at); err != nil || len(saved.Weekdays) != 2 || saved.Weekdays[0] != 0 || saved.Next != at.Add(25*time.Hour).Unix() {
		t.Fatal("weekly trigger or canonical weekdays incorrect", saved, err)
	}
	weekly.Weekdays = []int{1, 1}
	if _, err := db.AddRoutine(weekly, at); !errors.Is(err, ErrSchedule) {
		t.Fatal("duplicate weekdays accepted", err)
	}
	interval, err := db.AddRoutine(Routine{BotID: "b1", Name: "按间隔提醒", Goal: "复查", Kind: RoutineReminder,
		Schedule: ScheduleInterval, IntervalSeconds: 10}, at)
	if err != nil || interval.Next != at.Add(10*time.Second).Unix() {
		t.Fatal("wrong initial interval", interval, err)
	}
	if err := db.FireAvailableRoutines(at.Add(31*time.Second), false); err != nil {
		t.Fatal(err)
	}
	items, err := db.Routines("b1")
	if err != nil || len(items) != 2 {
		t.Fatal("routines list missing rows", items, err)
	}
	for _, item := range items {
		if item.ID == interval.ID && (item.Next != at.Add(40*time.Second).Unix() || item.Last == "") {
			t.Fatal("interval did not retain its phase", item)
		}
	}
}
