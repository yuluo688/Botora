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

func TestActiveAndQueuedSteerLifecycle(t *testing.T) {
	dir := t.TempDir()
	db, err := openWithTestBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if _, err := db.SubmitChat("b1", "steer-root", "打开网页并完成任务", ""); err != nil {
		t.Fatal(err)
	}
	root, err := db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.BeginAssistantAction(root.ID, root.RunID, "fp-1", "click_browser_workspace"); err != nil {
		t.Fatal(err)
	}
	if err := db.CompleteAssistantAction(root.ID, root.RunID, "fp-1"); err != nil {
		t.Fatal(err)
	}
	waiting, err := db.RecordBrowserHelp(root.ID, root.Version, "请先拖动滑块验证", AssistantCheckpoint{})
	if err != nil {
		t.Fatal(err)
	}

	t2, settled1, created, err := db.SubmitActiveSteer("b1", "steer-1", "你自己看看是真的没有", waiting, root.ID)
	if err != nil || !created || t2.State != "running" || t2.RunID != root.RunID || settled1.State != "succeeded" || settled1.Notice != "请先拖动滑块验证" {
		t.Fatalf("SubmitActiveSteer unexpected: t2=%+v settled=%+v created=%v err=%v", t2, settled1, created, err)
	}
	cp, _, err := db.AssistantCheckpoint(t2.ID)
	if err != nil || !cp.JournalStarted || cp.AwaitBrowser || !cp.Receipts["fp-1"].Completed {
		t.Fatalf("checkpoint did not migrate cleanly: %+v err=%v", cp, err)
	}
	// Idempotent retry on active steer must not re-settle or fail.
	retryT2, _, created, err := db.SubmitActiveSteer("b1", "steer-1", "你自己看看是真的没有", waiting, root.ID)
	if err != nil || created || retryT2.ID != t2.ID {
		t.Fatalf("idempotent retry failed: %+v created=%v err=%v", retryT2, created, err)
	}

	manual, err := db.Transition(t2.ID, t2.Version, "manual", "人工控制中")
	if err != nil {
		t.Fatal(err)
	}
	q1, created, err := db.SubmitQueuedSteer("b1", "queued-1", "先点左侧菜单", manual, root.ID)
	if err != nil || !created || q1.State != "queued" || q1.Message != "等待交还控制权后继续" {
		t.Fatalf("SubmitQueuedSteer q1 failed: %+v created=%v err=%v", q1, created, err)
	}
	q2, created, err := db.SubmitQueuedSteer("b1", "queued-2", "再点保存按钮", manual, root.ID)
	if err != nil || !created || q2.State != "queued" {
		t.Fatalf("SubmitQueuedSteer q2 failed: %+v created=%v err=%v", q2, created, err)
	}
	resumed, err := db.Transition(manual.ID, manual.Version, "running", "交还后继续")
	if err != nil {
		t.Fatal(err)
	}
	promoted, ok, err := db.PromotePendingSteers(resumed, root.ID)
	if err != nil || !ok || promoted.ID != q2.ID || promoted.State != "running" || promoted.RunID != root.RunID {
		t.Fatalf("PromotePendingSteers failed: %+v ok=%v err=%v", promoted, ok, err)
	}
	settledT2, _ := db.Task(t2.ID)
	settledQ1, _ := db.Task(q1.ID)
	if settledT2.State != "succeeded" || settledQ1.State != "succeeded" {
		t.Fatalf("older steer turns not settled: t2=%s q1=%s", settledT2.State, settledQ1.State)
	}
	if _, err := db.FinishAssistant(promoted.ID, promoted.Version, "已完成全部任务", BrowseReceipt{}, "", "", nil); err != nil {
		t.Fatal(err)
	}

	// Next standalone turn must see root (with notice), t2, q1, and promoted reply in ChatContext.
	next, err := db.SubmitChat("b1", "after-steer", "总结一下", "")
	if err != nil {
		t.Fatal(err)
	}
	_, turns, _, err := db.ChatContext(next)
	if err != nil || len(turns) != 4 {
		t.Fatalf("expected 4 turns in ChatContext, got %d: %+v err=%v", len(turns), turns, err)
	}
	if turns[0].Notice != "请先拖动滑块验证" || turns[1].Prompt != "你自己看看是真的没有" || turns[2].Prompt != "先点左侧菜单" || turns[3].Reply != "已完成全部任务" {
		t.Fatalf("unexpected ChatContext turns: %+v", turns)
	}

	// Orphaned queued steer linked to an interrupted manual turn is interrupted on Recover().
	claimedNext, err := db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	manualNext, err := db.Transition(claimedNext.ID, claimedNext.Version, "manual", "接管中")
	if err != nil {
		t.Fatal(err)
	}
	orphan, _, err := db.SubmitQueuedSteer("b1", "orphan-q", "交还后再点", manualNext, claimedNext.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Recover(); err != nil {
		t.Fatal(err)
	}
	reloadedOrphan, err := db.Task(orphan.ID)
	if err != nil || reloadedOrphan.State != "interrupted" {
		t.Fatalf("expected orphaned queued steer interrupted on Recover, got %+v err=%v", reloadedOrphan, err)
	}
}

func TestSteerPendingUserInputSupersedesNonApprovalAndBlocksApproval(t *testing.T) {
	db, err := openWithTestBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if _, err := db.SubmitChat("b1", "login-root", "登录华为云", ""); err != nil {
		t.Fatal(err)
	}
	root, err := db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	waiting, err := db.RequestAssistantInput(root.ID, root.Version, UserInputPrompt{
		PromptID: "p-phone",
		Title:    "提供华为云登录手机号",
		Fields:   []UserInputField{{Name: "phone", Label: "手机号", Type: "text", Required: true}},
	}, AssistantCheckpoint{})
	if err != nil || waiting.State != "waiting_user" || waiting.PendingInput == nil {
		t.Fatalf("RequestAssistantInput failed: %+v %v", waiting, err)
	}

	steered, settled, created, err := db.SubmitActiveSteer("b1", "steer-password", "改为手机号加密码", waiting, root.ID)
	if err != nil || !created || steered.State != "running" || settled.State != "succeeded" {
		t.Fatalf("SubmitActiveSteer on pending input failed: steered=%+v settled=%+v created=%v err=%v", steered, settled, created, err)
	}
	if settled.PendingInput != nil || settled.InputReceipt == nil || settled.InputReceipt.Title != "提供华为云登录手机号" || settled.InputReceipt.CustomText != "已改由后续消息继续" {
		t.Fatalf("pending input receipt not recorded cleanly: %+v", settled)
	}
	cp, _, err := db.AssistantCheckpoint(steered.ID)
	if err != nil || cp.PromptID != "" || !cp.JournalStarted {
		t.Fatalf("migrated checkpoint kept stale prompt id: %+v err=%v", cp, err)
	}
	if _, err := db.FinishAssistant(steered.ID, steered.Version, "已切换为密码登录", BrowseReceipt{}, "", "", nil); err != nil {
		t.Fatal(err)
	}

	// Approval / confirmation cards must never be bypassed by SubmitActiveSteer or SubmitPersistedWaitingSteer.
	if _, err := db.SubmitChat("b1", "approval-root", "删除文件", ""); err != nil {
		t.Fatal(err)
	}
	approvalTask, err := db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	approvalWaiting, err := db.RequestAssistantInput(approvalTask.ID, approvalTask.Version, UserInputPrompt{
		PromptID:     "p-approve",
		Title:        "确认删除",
		Confirmation: true,
		Options:      []UserInputOption{{ID: "approve", Label: "允许"}, {ID: "deny", Label: "拒绝"}},
	}, AssistantCheckpoint{ApprovalHash: "hash-1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := db.SubmitActiveSteer("b1", "bypass-active", "直接执行", approvalWaiting, approvalTask.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict when steering approval card, got %v", err)
	}
	if _, _, _, handled, _, err := db.SubmitPersistedWaitingSteer("b1", "bypass-persisted", "直接执行"); err != nil || handled {
		t.Fatalf("expected persisted steer to ignore approval card, handled=%v err=%v", handled, err)
	}
	if _, err := db.Transition(approvalWaiting.ID, approvalWaiting.Version, "cancelled", "清理测试任务"); err != nil {
		t.Fatal(err)
	}

	// Persisted non-approval waiting_user task can be resumed via SubmitPersistedWaitingSteer.
	if _, err := db.SubmitChat("b1", "persisted-root", "继续登录", ""); err != nil {
		t.Fatal(err)
	}
	pTask, err := db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	pWaiting, err := db.RequestAssistantInput(pTask.ID, pTask.Version, UserInputPrompt{
		PromptID: "p-sms",
		Title:    "输入短信验证码",
		Fields:   []UserInputField{{Name: "code", Label: "验证码", Type: "text", Required: true}},
	}, AssistantCheckpoint{})
	if err != nil {
		t.Fatal(err)
	}
	nextTask, resumedID, title, handled, created, err := db.SubmitPersistedWaitingSteer("b1", "persisted-steer", "改用密码登录")
	if err != nil || !handled || !created || resumedID != nextTask.ID || title != "输入短信验证码" || nextTask.State != "queued" {
		t.Fatalf("SubmitPersistedWaitingSteer unexpected: task=%+v resumed=%q title=%q handled=%v created=%v err=%v", nextTask, resumedID, title, handled, created, err)
	}
	again, _, _, handledAgain, createdAgain, err := db.SubmitPersistedWaitingSteer("b1", "persisted-steer", "改用密码登录")
	if err != nil || !handledAgain || createdAgain || again.ID != nextTask.ID {
		t.Fatalf("idempotent persisted steer retry failed: %+v handled=%v created=%v err=%v", again, handledAgain, createdAgain, err)
	}
	pSettled, err := db.Task(pWaiting.ID)
	if err != nil || pSettled.State != "succeeded" || pSettled.PendingInput != nil || pSettled.InputReceipt == nil {
		t.Fatalf("persisted parent not settled cleanly: %+v err=%v", pSettled, err)
	}
	nextCP, nextResume, err := db.AssistantCheckpoint(nextTask.ID)
	if err != nil || !nextResume || nextCP.PromptID != "" || !nextCP.JournalStarted {
		t.Fatalf("migrated persisted checkpoint unexpected: %+v resume=%v err=%v", nextCP, nextResume, err)
	}
	claimed, err := db.Claim(t.Context(), "b1")
	if err != nil || claimed.ID != nextTask.ID {
		t.Fatalf("expected queued steered task to be immediately claimable, got %+v err=%v", claimed, err)
	}
}
