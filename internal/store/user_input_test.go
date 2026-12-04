package store

import (
	"fmt"
	"strings"
	"testing"
)

func TestUserInputPromptRedactionAndBotModelPersistence(t *testing.T) {
	db, err := openWithTestBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Verify per-bot model binding persists cleanly.
	updatedBot, err := db.UpdateBotModel("b1", "prov_main", "gpt-5.4")
	if err != nil {
		t.Fatal(err)
	}
	if updatedBot.ModelProviderID != "prov_main" || updatedBot.ModelID != "gpt-5.4" {
		t.Fatalf("unexpected bot model: %+v", updatedBot)
	}
	bots, err := db.Bots()
	if err != nil || len(bots) == 0 || bots[0].ModelProviderID != "prov_main" || bots[0].ModelID != "gpt-5.4" {
		t.Fatalf("Bots() did not persist model selection: %+v %v", bots, err)
	}

	task, err := db.SubmitMessage("b1", "", "ui-card-test", "登录测试站点", nil, nil, true, "")
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := db.Claim(t.Context(), "b1")
	if err != nil || claimed.ID != task.ID {
		t.Fatal(claimed, err)
	}
	if strings.Contains(claimed.Message, "已领取") {
		t.Fatalf("expected non-robotic claim message without 已领取, got %q", claimed.Message)
	}
	if _, err := db.RecordAssistantNotice(claimed.ID, claimed.Version, "我先核对账号和登录方式。", false); err != nil {
		t.Fatal(err)
	}
	claimed, err = db.Task(claimed.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.RecordAssistantNotice(claimed.ID, claimed.Version, "当前需要你选择登录方式并填写凭据。", false); err != nil {
		t.Fatal(err)
	}
	claimed, err = db.Task(claimed.ID)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 12; i++ {
		if err := db.Event(claimed.ID, "tool_step", fmt.Sprintf("执行步骤 %02d", i)); err != nil {
			t.Fatal(err)
		}
	}

	prompt := UserInputPrompt{
		PromptID:    "prompt-1",
		Title:       "请选择登录方式并填写密码",
		Description: "站点需要身份验证",
		AllowCustom: true,
		Options: []UserInputOption{
			{ID: "A", Label: "使用账号密码登录"},
			{ID: "B", Label: "改用扫码登录"},
		},
		Fields: []UserInputField{
			{Name: "username", Label: "账号", Type: "text", Required: true},
			{Name: "password", Label: "密码", Type: "password", Required: true},
		},
	}
	waiting, err := db.RequestUserInput(claimed.ID, claimed.Version, prompt)
	if err != nil {
		t.Fatal(err)
	}
	if waiting.State != "waiting_user" || waiting.PendingInput == nil || waiting.PendingInput.PromptID != "prompt-1" {
		t.Fatalf("expected waiting_user with prompt, got %+v", waiting)
	}

	const rawSecret = "SuperSecret!998"
	resumed, _, receipt, err := db.SubmitUserInput(waiting.ID, waiting.Version, UserInputSubmission{
		PromptID:        "prompt-1",
		SelectedOptions: []string{"A"},
		CustomText:      "尽快处理",
		Values: map[string]string{
			"username": "alice",
			"password": rawSecret,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if resumed.State != "running" || resumed.PendingInput != nil {
		t.Fatalf("expected resumed running state, got %+v", resumed)
	}
	if len(receipt.SelectedLabels) != 1 || receipt.SelectedLabels[0] != "使用账号密码登录" {
		t.Fatalf("unexpected selected labels: %+v", receipt)
	}

	// Ensure raw password is NEVER persisted in task_events or conversation!
	evts, err := db.Events(claimed.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range evts {
		if strings.Contains(ev.Message, rawSecret) {
			t.Fatalf("raw password leaked into task_events row %d: %s", ev.ID, ev.Message)
		}
	}

	if _, err := db.CompleteChat(resumed.ID, resumed.Version, "已完成登录并保存结果。"); err != nil {
		t.Fatal(err)
	}
	conv, err := db.Conversation("b1", 0)
	if err != nil || len(conv.Turns) != 1 {
		t.Fatalf("unexpected conversation: %+v %v", conv, err)
	}
	turn := conv.Turns[0]
	if turn.InputReceipt == nil || len(turn.InputReceipt.Fields) != 2 || !turn.InputReceipt.Fields[1].Masked || turn.InputReceipt.Fields[1].Value == rawSecret {
		t.Fatalf("expected redacted receipt on completed turn, got %+v", turn.InputReceipt)
	}
	if len(turn.Steps) < 12 {
		t.Fatalf("expected inline steps (>8) retained on completed turn, got %d", len(turn.Steps))
	}
	if len(turn.Notices) != 3 || turn.Notices[0] != "我先核对账号和登录方式。" || turn.Notices[1] != "当前需要你选择登录方式并填写凭据。" || turn.Notices[2] != prompt.Title {
		t.Fatalf("expected stacked conversational notices preserved chronologically, got %+v", turn.Notices)
	}
}
