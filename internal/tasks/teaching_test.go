package tasks

import (
	"context"
	"errors"
	"testing"
	"time"

	"botora/internal/browser"
	"botora/internal/store"
	"botora/internal/teststore"
)

const lessonStart = "https://github.com/topics"
const lessonTarget = "https://github.com/topics/go"

type lessonFixture struct {
	view  browser.PublicView
	opens int
}

func (f *lessonFixture) Inspect(context.Context) (browser.PublicView, error) { return f.view, nil }
func (f *lessonFixture) ResetLesson(ctx context.Context) (browser.PublicView, error) {
	return f.Open(ctx, lessonStart)
}
func (f *lessonFixture) Open(_ context.Context, url string) (browser.PublicView, error) {
	f.opens++
	f.view = browser.PublicView{URL: url}
	if url == lessonStart {
		f.view.Links = []browser.PublicLink{{URL: lessonTarget, Label: "Go"}}
	}
	return f.view, nil
}
func (f *lessonFixture) Scroll(_ context.Context, down bool) (browser.PublicView, error) {
	if down {
		f.view.ScrollY += 620
	} else {
		f.view.ScrollY = max(0, f.view.ScrollY-620)
	}
	return f.view, nil
}

type layoutFixture struct {
	lessonFixture
	wantDown bool
	ready    func()
}

func (f *layoutFixture) WaitScrollLayout(_ context.Context, down bool) error {
	if f.wantDown != down || f.ready == nil {
		return errors.New("wrong direction or layout did not become ready")
	}
	f.ready()
	return nil
}

func TestLessonRechecksPageAfterWaitingForScrollableLayout(t *testing.T) {
	step := store.LessonStep{From: lessonStart, To: lessonStart, Action: "down"}
	f := &layoutFixture{lessonFixture: lessonFixture{view: browser.PublicView{URL: lessonStart}}, wantDown: true}
	if _, err := performLessonStep(t.Context(), f, step); err == nil || f.view.ScrollY != 0 {
		t.Fatal("attempted to scroll without a ready layout", err)
	}
	f.ready = func() { f.view.URL = lessonTarget }
	if _, err := performLessonStep(t.Context(), f, step); err == nil || f.view.ScrollY != 0 {
		t.Fatal("attempted to scroll after the page changed during the wait", err)
	}
	f.view.URL = lessonStart
	f.ready = func() {}
	if got, err := performLessonStep(t.Context(), f, step); err != nil || got.ScrollY != 620 {
		t.Fatal("did not execute exactly one checked step", got, err)
	}
}

func TestTeachingRequiresCurrentLeaseAndReplaysCheckedActions(t *testing.T) {
	dir := t.TempDir()
	db, err := teststore.OpenWithBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	source, err := db.StartLesson("b1", "source", lessonStart)
	if err != nil {
		t.Fatal(err)
	}
	repeated, err := db.StartLesson("b1", "source", lessonStart)
	if err != nil || repeated.ID != source.ID || repeated.Kind != store.KindLesson {
		t.Fatal("dedicated task not idempotent", repeated, err)
	}
	if thread, err := db.Conversation("b1", 0); err != nil || len(thread.Turns) != 0 {
		t.Fatal("manual teaching entered the model thread", thread, err)
	}
	source, err = db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	source, err = db.Transition(source.ID, source.Version, "manual", "human")
	if err != nil {
		t.Fatal(err)
	}
	page := &lessonFixture{}
	r := &run{t: source, ctx: t.Context(), public: page}
	l := &lease{r: r, owner: "session", token: "token", conn: &Control{ctx: t.Context()}}
	svc := &Service{db: db, active: map[string]*run{source.ID: r}, lease: l}
	do := func(action, target string) LessonPanel {
		t.Helper()
		p, err := svc.Teach(t.Context(), source.ID, "session", "token", source.Version, action, target)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if _, err := svc.Teach(t.Context(), source.ID, "session", "stale", source.Version, "start", ""); !errors.Is(err, ErrControl) || page.opens != 0 {
		t.Fatal("stale control accepted", err)
	}
	if p := do("start", ""); !p.Recording || len(p.Links) != 1 || p.URL != lessonStart {
		t.Fatal(p)
	}
	if p := do("open", lessonTarget); p.URL != lessonTarget || len(p.Steps) != 1 {
		t.Fatal(p)
	}
	if p := do("down", ""); len(p.Steps) != 2 {
		t.Fatal(p)
	}
	if p := do("save", ""); p.Recording {
		t.Fatal(p)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	svc.db = db
	if err = db.Recover(); err != nil {
		t.Fatal(err)
	}
	lesson, err := db.TestLesson(source.ID, "same")
	if err != nil {
		t.Fatal(err)
	}
	retry, err := db.TestLesson(source.ID, "same")
	if err != nil || lesson.ID != retry.ID {
		t.Fatal("not idempotent", err)
	}
	lesson, err = db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	steps, err := db.LessonRun(lesson.ID)
	if err != nil || len(steps) != 2 {
		t.Fatal(steps, err)
	}
	initial, _ := page.Open(t.Context(), lessonStart)
	replay := &run{t: lesson, ctx: t.Context()}
	svc.replayLesson(replay, page, initial, steps)
	if replay.t.State != "succeeded" || page.view.URL != lessonTarget || page.view.ScrollY != 620 {
		t.Fatal(replay.t, page.view)
	}
	at := time.Date(2026, 1, 1, 0, 59, 0, 0, time.UTC)
	if _, err = db.AddRoutine(store.Routine{BotID: "b2", Name: "wrong Bot", Zone: "UTC", At: "01:00", Lesson: source.ID}, at); err == nil {
		t.Fatal("lesson crossed Bots")
	}
	if _, err = db.AddRoutine(store.Routine{BotID: "b1", Name: "check", Zone: "UTC", At: "01:00", Lesson: source.ID}, at); err != nil {
		t.Fatal(err)
	}
	if err = db.FireRoutines(at.Add(time.Minute), true); err != nil {
		t.Fatal(err)
	}
	routine, err := db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	steps, err = db.LessonRun(routine.ID)
	if err != nil || len(steps) != 2 {
		t.Fatal(steps, err)
	}
	changed := &lessonFixture{view: browser.PublicView{URL: lessonStart}} // Link no longer present.
	replay = &run{t: routine, ctx: t.Context()}
	svc.replayLesson(replay, changed, changed.view, steps)
	if replay.t.State != "failed" || changed.opens != 0 {
		t.Fatal("continued without current link", replay.t)
	}
}
