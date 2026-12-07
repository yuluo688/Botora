package tasks

import (
	"errors"
	"strings"
	"testing"
	"time"

	"botora/internal/agent"
	"botora/internal/browser"
	"botora/internal/sites"
	"botora/internal/teststore"
	"github.com/cloudwego/eino/components/tool"
)

func newTestAssistant(t *testing.T) *assistantRun {
	t.Helper()
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.SubmitChat("b1", "source", "原始目标", ""); err != nil {
		t.Fatal(err)
	}
	task, err := db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	return &assistantRun{s: &Service{db: db}, r: &run{t: task, ctx: t.Context(), gen: 1, opt: &Options{}}, goal: task.Goal, allowed: make(map[string]sites.Site)}
}

func TestExplicitVisitRetryScope(t *testing.T) {
	for _, tc := range []struct {
		goal string
		want bool
	}{
		{"请打开 https://example.org/ 并读取标题", true},
		{"Visit https://example.org/ and read its title", true},
		{"解释 https://example.org/ 是什么意思", false},
		{"创建一个定时任务，每天打开 https://example.org/ 并整理更新", false},
		{"不要打开 https://example.org/，只解释网址", false},
		{"请打开 https://example.org/ 和 https://example.com/", false},
		{"打开 https://127.0.0.1/", false},
	} {
		if got := explicitVisit(tc.goal); got != tc.want {
			t.Errorf("explicitVisit(%q) = %v, want %v", tc.goal, got, tc.want)
		}
	}
}

func TestAssistantToolsRejectUnobservedTargetAndLateGeneration(t *testing.T) {
	a := newTestAssistant(t)
	profiles, err := browser.NewDirectWorkspaceProfiles(t.Context(), t.TempDir(), "", "unused", new(browser.Manager))
	if err != nil {
		t.Fatal(err)
	}
	defer profiles.Close()
	a.r.opt.WorkspaceProfiles = profiles
	tools := make(map[string]tool.InvokableTool)
	for _, base := range a.tools(1) {
		info, err := base.Info(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		tools[info.Name] = base.(tool.InvokableTool)
	}
	if got, err := tools["open_browser_workspace"].InvokableRun(t.Context(), `{"target":"file:///secret"}`); err != nil || !strings.Contains(got, "HTTP 或 HTTPS") {
		t.Fatal(got, err)
	}
	if got, err := tools["search_public_web"].InvokableRun(t.Context(), `{"query":"原始目标","index":"bing"}`); err != nil || !strings.Contains(got, "整条用户消息") || a.searches != 0 {
		t.Fatal(got, err)
	}
	a.r.gen++
	if _, err := tools["report_blocked"].InvokableRun(t.Context(), `{"reason":"unsupported","message":"过期工具调用"}`); err != errFenced || a.blocked != "" {
		t.Fatal(err)
	}
	if a.s.finishAssistantGeneration(a, 1, "过期回复", nil) || a.r.t.State != "running" {
		t.Fatal("late generation changed the task", a.r.t)
	}
}

func TestInteractiveAssistantUsesOneBrowserToolFamily(t *testing.T) {
	a := newTestAssistant(t)
	a.s.browser = new(browser.Manager)
	a.r.opt.WorkspaceProfiles = new(browser.Profiles)
	names := map[string]bool{}
	for _, base := range a.tools(1) {
		info, err := base.Info(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		names[info.Name] = true
	}
	for _, name := range []string{"open_browser_workspace", "inspect_browser_workspace", "capture_browser_workspace", "request_browser_takeover", "request_browser_login"} {
		if !names[name] {
			t.Errorf("missing unified tool %s", name)
		}
	}
	for _, name := range []string{"open_public_page", "inspect_public_page", "capture_public_screenshot", "reopen_saved_public_page", "request_human_login", "upload_browser_workspace"} {
		if names[name] {
			t.Errorf("unexpected browser tool exposed: %s", name)
		}
	}
}

func TestWorkspaceResumeRequiresFreshObservation(t *testing.T) {
	a := newTestAssistant(t)
	a.s.browser = new(browser.Manager)
	a.r.opt.WorkspaceProfiles = new(browser.Profiles)
	a.workspaceNeedsInspection = true
	tools := map[string]tool.InvokableTool{}
	for _, base := range a.tools(1) {
		info, err := base.Info(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		tools[info.Name] = base.(tool.InvokableTool)
	}
	for _, name := range []string{"open_browser_workspace", "click_browser_workspace", "evaluate_browser_workspace", "close_browser_tab", "capture_browser_workspace", "request_browser_takeover", "request_browser_login", "try_browser_verification"} {
		out, err := tools[name].InvokableRun(t.Context(), `{}`)
		if err != nil || !strings.Contains(out, "先调用 inspect_browser_workspace") {
			t.Fatalf("%s not fenced: %s %v", name, out, err)
		}
	}
	out, err := tools["inspect_browser_workspace"].InvokableRun(t.Context(), `{}`)
	if err != nil || !strings.Contains(out, "请先打开") {
		t.Fatal("inspect should not be fenced", out, err)
	}
	// Once a fresh inspection has succeeded, another human request is allowed;
	// without a session here it reaches the ordinary missing-browser check.
	a.workspaceNeedsInspection = false
	for _, name := range []string{"request_browser_takeover", "request_browser_login"} {
		out, err = tools[name].InvokableRun(t.Context(), `{"reason":"credentials","message":"我需要你协助登录这一步。"}`)
		if err != nil || !strings.Contains(out, "请先打开 Bot 浏览器") {
			t.Fatalf("%s remained fenced after inspection: %s %v", name, out, err)
		}
	}
	out, err = tools["report_blocked"].InvokableRun(t.Context(), `{"reason":"access","message":"需要用户处理"}`)
	if err != nil || !strings.Contains(out, "blocked") {
		t.Fatal("report should remain available", out, err)
	}
}

func TestAssistantCanAnswerWithoutBrowseReceipt(t *testing.T) {
	a := newTestAssistant(t)
	profiles, err := browser.NewDirectWorkspaceProfiles(t.Context(), t.TempDir(), "", "unused", new(browser.Manager))
	if err != nil {
		t.Fatal(err)
	}
	defer profiles.Close()
	a.r.opt.WorkspaceProfiles = profiles
	if _, err := a.openWorkspace(t.Context(), browserWorkspaceOpenInput{Target: "file:///unavailable"}); err == nil {
		t.Fatal("unexpected navigation")
	}
	const reply = "没能打开网页。不过你也问了这个词的意思，我可以先解释。"
	if !a.s.finishAssistantGeneration(a, 1, reply, nil) || a.r.t.State != "succeeded" {
		t.Fatal(a.r.t)
	}
	if got, err := a.s.db.ChatReply(a.r.t.ID); err != nil || got != reply {
		t.Fatal(got, err)
	}
}

func TestAssistantDoesNotMarkUnverifiedWebOperationComplete(t *testing.T) {
	a := newTestAssistant(t)
	a.browserOpenAttempted = true
	const reply = "已核对网页。"
	if !a.s.finishAssistantGeneration(a, 1, reply, nil) || a.r.t.State != "failed" || !strings.Contains(a.r.t.Message, "未生成浏览回执") {
		t.Fatal(a.r.t)
	}
	if got, err := a.s.db.ChatReply(a.r.t.ID); err != nil || got != reply {
		t.Fatal(got, err)
	}
}

func TestAssistantClearsLiveAtomicallyWithCompletionAndTransition(t *testing.T) {
	a := newTestAssistant(t)
	a.s.active = map[string]*run{a.r.t.ID: a.r}
	a.publishLive(t.Context(), 1, agent.LiveOutput{Reset: true, Text: "流式输出文本"})
	turns, rev := a.s.LiveChatFeed(0)
	if len(turns) != 1 || turns[0].TaskID != a.r.t.ID || turns[0].Text != "流式输出文本" || rev == 0 {
		t.Fatalf("unexpected live feed while running: turns=%+v rev=%d", turns, rev)
	}

	const reply = "流式输出文本"
	if !a.s.finishAssistantGeneration(a, 1, reply, nil) || a.r.t.State != "succeeded" {
		t.Fatalf("finishAssistantGeneration did not succeed: %+v", a.r.t)
	}
	if a.r.live != nil {
		t.Fatalf("expected live output cleared after completion: %+v", a.r.live)
	}
	turns, nextRev := a.s.LiveChatFeed(rev)
	if len(turns) != 0 || nextRev == rev {
		t.Fatalf("expected empty live feed after completion: turns=%+v rev=%d->%d", turns, rev, nextRev)
	}

	a2 := newTestAssistant(t)
	a2.s.active = map[string]*run{a2.r.t.ID: a2.r}
	a2.publishLive(t.Context(), 1, agent.LiveOutput{Reset: true, Text: "暂停前的文本"})
	a2.s.mu.Lock()
	err := a2.s.change(a2.r, "pausing", "正在暂停")
	a2.s.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	if a2.r.live != nil {
		t.Fatalf("expected live output cleared when leaving running state: %+v", a2.r.live)
	}
}

func TestFinishAssistantGenerationWithAutoEvolutionDoesNotDeadlock(t *testing.T) {
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.SubmitChat("b1", "source", "触发失败以测试自动进化锁", ""); err != nil {
		t.Fatal(err)
	}
	task, err := db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}

	svc := New(t.Context(), db, nil, Options{
		ProductionModel: &stepTextMockModel{},
		AutoEvolution:   true,
	})
	t.Cleanup(svc.Close)

	r := &run{t: task, ctx: t.Context(), gen: 1, opt: svc.opt.Load()}
	a := &assistantRun{s: svc, r: r, goal: task.Goal, allowed: make(map[string]sites.Site)}

	done := make(chan bool, 1)
	go func() {
		done <- svc.finishAssistantGeneration(a, 1, "", errors.New("mock model failure"))
	}()
	select {
	case ok := <-done:
		if !ok || r.t.State != "failed" {
			t.Fatalf("unexpected result: ok=%v task=%+v", ok, r.t)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("finishAssistantGeneration deadlocked with AutoEvolution enabled")
	}

	if _, err := svc.Workspace("b1", "owner"); err != nil {
		t.Fatalf("Workspace failed after task finish: %v", err)
	}
	if active, manual := svc.UpdateActivity(); active != 0 || manual {
		t.Fatalf("unexpected UpdateActivity after task finish: active=%d manual=%v", active, manual)
	}
}
