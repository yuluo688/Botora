package store

import (
	"errors"
	"testing"
)

func TestResumingInterjectionIsAtomicAndIdempotent(t *testing.T) {
	db, err := openWithTestBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.SubmitChat("b1", "initial-help", "打开网页并登录", ""); err != nil {
		t.Fatal(err)
	}
	parent, err := db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"running", "manual"} {
		parent, err = db.Transition(parent.ID, parent.Version, state, "控制权状态")
		if err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := db.SubmitResumingInterjection("b1", "resume-"+state, "继续", parent); !errors.Is(err, ErrConflict) {
			t.Fatal("resumed a non-waiting task", state, err)
		}
	}
	parent, err = db.Transition(parent.ID, parent.Version, "waiting_user", "等待补充")
	if err != nil {
		t.Fatal(err)
	}
	stale := parent
	stale.Version--
	if _, _, _, err := db.SubmitResumingInterjection("b1", "resume-stale", "继续", stale); !errors.Is(err, ErrConflict) {
		t.Fatal("accepted stale task version", err)
	}
	if prompts, err := db.InterjectionPrompts(parent.ID); err != nil || len(prompts) != 0 {
		t.Fatal("failed resume persisted a message", prompts, err)
	}
	turn, resumed, created, err := db.SubmitResumingInterjection("b1", "resume-new", "请继续正常登录", parent)
	if err != nil || !created || resumed.State != "running" || resumed.Version != parent.Version+1 || resumed.RunID != parent.RunID {
		t.Fatal(turn, resumed, created, err)
	}
	if prompts, err := db.InterjectionPrompts(parent.ID); err != nil || len(prompts) != 1 || prompts[0] != turn.Goal {
		t.Fatal(prompts, err)
	}
	// The same HTTP request may be retried after the model asks for help again.
	waiting, err := db.Transition(parent.ID, resumed.Version, "waiting_user", "仍需人工验证")
	if err != nil {
		t.Fatal(err)
	}
	again, _, created, err := db.SubmitResumingInterjection("b1", "resume-new", turn.Goal, waiting)
	if err != nil || created || again.ID != turn.ID {
		t.Fatal(again, created, err)
	}
	current, err := db.Task(parent.ID)
	if err != nil || current.State != "waiting_user" || current.Version != waiting.Version {
		t.Fatal("duplicate request resumed parent again", current, err)
	}
}
