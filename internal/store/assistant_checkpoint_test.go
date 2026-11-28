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
