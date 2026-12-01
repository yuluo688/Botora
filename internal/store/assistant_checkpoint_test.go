package store

import "testing"

func TestBrowserHelpReturnsToQueueAfterInterruptedHandoff(t *testing.T) {
	db, err := openWithTestBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.SubmitChat("b1", "browser-help", "查看网页并等待我确认", ""); err != nil {
		t.Fatal(err)
	}
	task, err := db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	task, err = db.RecordBrowserHelp(task.ID, task.Version, "请核对页面。", AssistantCheckpoint{
		Actions: map[string]string{"example-fingerprint": "click_browser_workspace"},
	})
	if err != nil || task.State != "waiting_user" {
		t.Fatalf("expected browser help pause: %+v %v", task, err)
	}
	task, err = db.Transition(task.ID, task.Version, "manual", "人工浏览")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Recover(); err != nil {
		t.Fatal(err)
	}
	resumed, err := db.Claim(t.Context(), "b1")
	if err != nil || resumed.ID != task.ID || resumed.State != "running" {
		t.Fatalf("browser task was not reclaimed: %+v %v", resumed, err)
	}
	saved, valid, err := db.AssistantCheckpoint(task.ID)
	if err != nil || !valid || !saved.AwaitBrowser || saved.Actions["example-fingerprint"] != "click_browser_workspace" {
		t.Fatalf("browser checkpoint was not recovered: %+v %t %v", saved, valid, err)
	}
}

func TestRecoveryKeepsUnconfirmedActionAndFencesOldAssistantClaim(t *testing.T) {
	db, err := openWithTestBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	addSampleBots(t, db)
	for _, bot := range []string{"b1", "b2"} {
		if _, err := db.SubmitChat(bot, "recover-"+bot, "追加一条工作区记录", ""); err != nil {
			t.Fatal(err)
		}
	}
	current, err := db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.BeginAssistantAction(current.ID, current.RunID, "unconfirmed", "host_write"); err != nil {
		t.Fatal(err)
	}
	old, err := db.Claim(t.Context(), "b2")
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a task already running while upgrading from the old version.
	if _, err := db.db.Exec(`DELETE FROM assistant_checkpoints WHERE task_id=?`, old.ID); err != nil {
		t.Fatal(err)
	}
	if err := db.Recover(); err != nil {
		t.Fatal(err)
	}
	requeued, err := db.Task(current.ID)
	if err != nil || requeued.State != "queued" {
		t.Fatalf("journaled task was not queued: %+v %v", requeued, err)
	}
	previous, err := db.Task(old.ID)
	if err != nil || previous.State != "interrupted" {
		t.Fatalf("untracked historical task could be replayed: %+v %v", previous, err)
	}
	resumed, err := db.Claim(t.Context(), "b1")
	if err != nil || resumed.ID != current.ID || resumed.RunID == current.RunID {
		t.Fatalf("incorrect recovery claim: %+v %v", resumed, err)
	}
	if err := db.CompleteAssistantAction(current.ID, current.RunID, "unconfirmed"); err != nil {
		t.Fatal(err)
	}
	checkpoint, valid, err := db.AssistantCheckpoint(resumed.ID)
	receipt, ok := checkpoint.Receipts["unconfirmed"]
	if err != nil || !valid || !ok || receipt.Completed || receipt.Tool != "host_write" {
		t.Fatalf("stale run changed an unconfirmed receipt: %+v %v %v", checkpoint, valid, err)
	}
}
