package store

import (
	"database/sql"
	"errors"
	"testing"
	"time"
)

func finishedChat(t *testing.T, db *Store, bot, key string) Task {
	t.Helper()
	if _, err := db.SubmitChat(bot, key, "original "+key, ""); err != nil {
		t.Fatal(err)
	}
	r, err := db.Claim(t.Context(), bot)
	if err != nil {
		t.Fatal(err)
	}
	done, err := db.CompleteChat(r.ID, r.Version, "artifact "+key)
	if err != nil {
		t.Fatal(err)
	}
	return done
}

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
	if _, err = db.SaveMemory("b1", "偏好"); err != nil {
		t.Fatal(err)
	}
	parent := finishedChat(t, db, "b1", "parent")
	child, err := db.Handoff(parent.ID, "b2", "核对结果")
	if err != nil {
		t.Fatal(err)
	}
	again, err := db.Handoff(parent.ID, "b2", "核对结果")
	if err != nil || child.ID != again.ID {
		t.Fatal("duplicated handoff", err)
	}
	if _, err = db.Handoff(parent.ID, "b3", "also hand off"); !errors.Is(err, ErrConflict) {
		t.Fatal(err)
	}
	artifact, err := db.HandoffSource(child.ID)
	if err != nil || artifact != "artifact parent" {
		t.Fatal("wrong artifact", err)
	}
	parentID, _, err := db.HandoffLinks(child.ID)
	if err != nil || parentID != parent.ID {
		t.Fatal("missing parent", err)
	}
	child, err = db.Claim(t.Context(), "b2")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.CompleteChat(child.ID, child.Version, "reviewed"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Handoff(child.ID, "b1", "cycle"); !errors.Is(err, ErrConflict) {
		t.Fatal("nested handoff allowed", err)
	}
	if _, err = db.SubmitChat("b1", "internal:handoff:"+parent.ID, "collision", ""); !errors.Is(err, ErrConflict) {
		t.Fatal("reserved keys accepted", err)
	}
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
	if memory, err := db.Memory("b1"); err != nil || memory != "偏好" {
		t.Fatal("lost memory", err)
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
	if err := db.FireAvailableRoutines(at.Add(31*time.Second), false, false); err != nil {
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

func TestSavePublicBrowseAsCheckedRoutine(t *testing.T) {
	db, err := openWithTestBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const start = "https://github.com/topics"
	job, err := db.SubmitChat("b1", "original", "read public topics", start)
	if err != nil {
		t.Fatal(err)
	}
	job, err = db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	const observed = "https://github.com/topics/go"
	if _, err = db.CompleteBrowse(job.ID, job.Version, "结果", observed); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 1, 1, 0, 59, 0, 0, time.UTC)
	if _, err = db.AddRoutine(Routine{BotID: "b2", Name: "wrong bot", Zone: "UTC", At: "01:00", Source: job.ID}, at); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("wrong Bot permitted", err)
	}
	r, err := db.AddRoutine(Routine{BotID: "b1", Name: "topics", Zone: "UTC", At: "01:00", Source: job.ID}, at)
	if err != nil || r.Site != start || r.Expected != observed || r.Goal != job.Goal {
		t.Fatal(r, err)
	}
	if err = db.FireRoutines(at.Add(time.Minute), true); err != nil {
		t.Fatal(err)
	}
	run, err := db.Claim(t.Context(), "b1")
	if err != nil || run.ID == job.ID || run.Kind != KindChatBrowse {
		t.Fatal(run, err)
	}
	if got, err := db.RoutineExpectation(run.ID); err != nil || got != observed {
		t.Fatal(got, err)
	}
}

func TestRetiredSiteRoutineIsSkippedAndLessonUsesVerifiedOrigin(t *testing.T) {
	db, err := openWithTestBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const start = "https://www.example.org/articles"
	job, err := db.StartLesson("b1", "source", start)
	if err != nil {
		t.Fatal(err)
	}
	steps := `[{"from":"` + start + `","to":"` + start + `","action":"down"}]`
	if _, err := db.db.Exec(`INSERT INTO lessons VALUES(?,?)`, job.ID, steps); err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.Exec(`UPDATE tasks SET site='old-site' WHERE id=?`, job.ID); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 1, 1, 1, 0, 0, 0, time.UTC)
	if _, err := db.db.Exec(`INSERT INTO routines(id,name,bot_id,goal,site,zone,wall_time,enabled,next_at,lesson_task) VALUES
		('old','old preview','b1','old goal','old-site','UTC','01:00',1,?,NULL),
		('replay','old lesson','b1','replay goal','old-site','UTC','01:00',1,?,?)`, at.Unix(), at.Unix(), job.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.FireRoutines(at, true); err != nil {
		t.Fatal(err)
	}
	routines, err := db.Routines("b1")
	if err != nil || len(routines) != 1 || routines[0].ID != "replay" || routines[0].Last == "" {
		t.Fatal(routines, err)
	}
	run, err := db.Task(routines[0].Last)
	if err != nil || run.Site != start || run.Kind != KindChatBrowse {
		t.Fatal(run, err)
	}
	var last string
	if err := db.db.QueryRow(`SELECT COALESCE(last_task,'') FROM routines WHERE id='old'`).Scan(&last); err != nil || last != "" {
		t.Fatal("retired schedule changed or dispatched", last, err)
	}
	if replay, err := db.TestLesson(job.ID, "manual"); err != nil || replay.Site != start {
		t.Fatal(replay, err)
	}
}

func TestPublicationFencing(t *testing.T) {
	db, err := openWithTestBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	addSampleBots(t, db)
	first := finishedChat(t, db, "b1", "first")
	second := finishedChat(t, db, "b2", "second")
	p, err := db.DraftPublication(first.ID, "118", "text")
	if err != nil {
		t.Fatal(err)
	}
	unchanged, err := db.DraftPublication(first.ID, "118", "text")
	if err != nil || unchanged.ID != p.ID {
		t.Fatal("draft retry duplicated", err)
	}
	q, err := db.DraftPublication(second.ID, "118", "second")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now()
	if _, err = db.ClaimPublication("118", at); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("no approval needed", err)
	}
	if _, err = db.ApprovePublication(p.ID, p.Version, "119", at); !errors.Is(err, ErrConflict) {
		t.Fatal("wrong account approved", err)
	}
	p, err = db.ApprovePublication(p.ID, p.Version, p.Account, at)
	if err != nil {
		t.Fatal(err)
	}
	edited, err := db.EditPublication(p.ID, p.Version, "changed")
	if err != nil || edited.State != "draft" {
		t.Fatal("edit did not invalidate approval", err)
	}
	if _, err = db.ApprovePublication(p.ID, p.Version, p.Account, at); !errors.Is(err, ErrConflict) {
		t.Fatal("stale version accepted", err)
	}
	if _, err = db.ApprovePublication(edited.ID, edited.Version, edited.Account, at); err != nil {
		t.Fatal(err)
	}
	sending, err := db.ClaimPublication("118", at)
	if err != nil || sending.ID != p.ID {
		t.Fatal("incorrect claim", err)
	}
	if _, err = db.ApprovePublication(q.ID, q.Version, q.Account, at); err != nil {
		t.Fatal(err)
	}
	if _, err = db.ClaimPublication("118", at); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("parallel X claim allowed", err)
	}
	if err = db.Recover(); err != nil {
		t.Fatal(err)
	}
	p, err = db.Publication(p.ID)
	if err != nil || p.State != "unknown" {
		t.Fatal(p, err)
	}
	q, err = db.Publication(q.ID)
	if err != nil || q.State != "draft" {
		t.Fatal(q, err)
	}
	if _, err = db.ApprovePublication(q.ID, q.Version, q.Account, at); !errors.Is(err, ErrConflict) {
		t.Fatal("ambiguous post did not fence account", err)
	}
	if _, err = db.RecordPublication(p, "published", "verified", "210", 0); err != nil {
		t.Fatal(err)
	}
	if _, err = db.ApprovePublication(q.ID, q.Version, q.Account, at); err != nil {
		t.Fatal(err)
	}
	q, err = db.ClaimPublication("118", at)
	if err != nil {
		t.Fatal(err)
	}
	q, err = db.RecordPublication(q, "rejected", "limit", "", at.Add(time.Minute).Unix())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.ApprovePublication(q.ID, q.Version, q.Account, at); !errors.Is(err, ErrConflict) {
		t.Fatal("ignored X cooling window", err)
	}
}

func TestDeleteMemory(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	b, err := db.CreateBot("mem-del", "记忆助手", "测试记忆删除", DefaultBotAppearance())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SaveMemory(b.ID, "回复尽量简短"); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteMemory(b.ID); err != nil {
		t.Fatal("delete memory failed:", err)
	}
	got, err := db.Memory(b.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got != "" {
		t.Fatalf("expected empty memory after delete, got %q", got)
	}
	if err := db.DeleteMemory("missing-bot"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected ErrNoRows for missing bot, got %v", err)
	}
	if _, err := db.ArchiveBot(b.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := db.DeleteMemory(b.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected ErrNoRows for archived bot, got %v", err)
	}
}
