package tasks

import (
	"context"
	"strings"
	"testing"

	"botora/internal/browser"
	"botora/internal/mcp"
	"botora/internal/skill"
	"botora/internal/store"
)

type stubMCPCatalog struct{}

func (stubMCPCatalog) MCPServers() []mcp.ServerConfig { return nil }
func (stubMCPCatalog) InstallMCP(context.Context, store.Task, mcp.ServerConfig) error {
	return nil
}

func TestRegisteredBuiltinToolsDeclarePolicies(t *testing.T) {
	_, db, _, a := newHostTestRun(t, store.HostControlStandard)
	opt := *a.r.opt
	opt.MCPCatalog = stubMCPCatalog{}
	opt.Skills = &skill.Store{}
	opt.WorkspaceProfiles = &browser.Profiles{}
	a.r.opt = &opt
	a.isGroup = true
	a.olderBefore = 1

	assertAllRegisteredDeclared := func(label string) {
		t.Helper()
		seen := map[string]bool{}
		for _, base := range a.tools(a.r.gen) {
			info, err := base.Info(t.Context())
			if err != nil {
				t.Fatalf("%s tool Info(): %v", label, err)
			}
			seen[info.Name] = true
			if strings.HasPrefix(info.Name, "mcp__") {
				continue
			}
			if _, ok := toolPolicies[info.Name]; !ok {
				t.Errorf("%s tool %q missing from toolPolicies", label, info.Name)
			}
		}
		if a.isGroup {
			for _, forbidden := range []string{"ask_other_bot", "delegate_to_bot", "get_delegated_task"} {
				if seen[forbidden] {
					t.Errorf("%s group run unexpectedly exposed private cross-bot tool %q", label, forbidden)
				}
			}
			if !seen["end_group_discussion"] {
				t.Errorf("%s group run missing end_group_discussion", label)
			}
		}
	}

	assertAllRegisteredDeclared("workspace")

	if _, err := db.Bot(a.r.t.BotID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateBot("peer-bot", "协作成员", "协助测试"); err != nil {
		t.Fatal(err)
	}
	assertAllRegisteredDeclared("group-with-peer")
}

func TestGatedToolUnifiedWaitingObservationAndStepNotice(t *testing.T) {
	_, db, r, a := newHostTestRun(t, store.HostControlStandard)
	opt := *a.r.opt
	opt.WorkspaceProfiles = &browser.Profiles{}
	a.r.opt = &opt

	if err := db.UploadWorkspaceFile(r.t.BotID, "readme.txt", []byte("hello world")); err != nil {
		t.Fatal(err)
	}
	tools := testToolsMap(t, a)

	// 1. report_task_progress must not consume call quota, while read_workspace_text
	//    must increment call quota and emit tool_step.
	if out, err := tools["report_task_progress"].InvokableRun(t.Context(), `{"message":"正在检查文件"}`); err != nil || !strings.Contains(out, `"published":true`) {
		t.Fatalf("report_task_progress failed: out=%s err=%v", out, err)
	}
	if a.calls != 0 {
		t.Fatalf("report_task_progress should not increment calls, got %d", a.calls)
	}
	if out, err := tools["read_workspace_text"].InvokableRun(t.Context(), `{"path":"readme.txt"}`); err != nil || !strings.Contains(out, "hello world") {
		t.Fatalf("read_workspace_text failed: out=%s err=%v", out, err)
	}
	if a.calls != 1 {
		t.Fatalf("expected 1 call after read_workspace_text, got %d", a.calls)
	}
	events, err := db.Events(r.t.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	foundNotice := false
	for _, ev := range events {
		if ev.Type == "tool_step" && ev.Message == "已读取工作区文本" {
			foundNotice = true
			break
		}
	}
	if !foundNotice {
		t.Fatalf("expected read_workspace_text tool_step event, got %+v", events)
	}

	// 2. needsObservedPage must fence browser mutating/handoff tools until observed.
	a.workspaceNeedsInspection = true
	if out, err := tools["click_browser_workspace"].InvokableRun(t.Context(), `{"observation_id":"o1","x":"1","y":"1"}`); err != nil || !strings.Contains(out, "inspect_browser_workspace") {
		t.Fatalf("click_browser_workspace should require observation first: out=%s err=%v", out, err)
	}
	a.workspaceNeedsInspection = false

	// 3. waiting_user must block non-readonly tools uniformly across map & typed tools
	//    while allowing read-only tools from toolPolicies.
	r.t.State = "waiting_user"
	r.t.PendingInput = &store.UserInputPrompt{PromptID: "p1", Title: "请确认"}
	if out, err := tools["attach_text_file"].InvokableRun(t.Context(), `{"name":"a.txt","content":"hi"}`); err != nil || !strings.Contains(out, errTaskWaiting.Error()) {
		t.Fatalf("attach_text_file should be blocked while waiting: out=%s err=%v", out, err)
	}
	if out, err := tools["host_write"].InvokableRun(t.Context(), `{"path":"x.txt","content":"hi"}`); err != nil || !strings.Contains(out, errTaskWaiting.Error()) {
		t.Fatalf("host_write should be blocked while waiting: out=%s err=%v", out, err)
	}
	if out, err := tools["list_workspace_files"].InvokableRun(t.Context(), `{"path":""}`); err != nil || !strings.Contains(out, "readme.txt") {
		t.Fatalf("list_workspace_files should remain allowed while waiting: out=%s err=%v", out, err)
	}
	if out, err := tools[listScheduleToolName].InvokableRun(t.Context(), `{}`); err != nil || !strings.Contains(out, `"schedules":[]`) {
		t.Fatalf("%s should remain allowed while waiting: out=%s err=%v", listScheduleToolName, out, err)
	}
	// Empty string arguments for zero-arg and optional-arg map tools should work seamlessly.
	if out, err := tools["list_workspace_files"].InvokableRun(t.Context(), ``); err != nil || !strings.Contains(out, "readme.txt") {
		t.Fatalf("list_workspace_files with empty raw failed: out=%s err=%v", out, err)
	}
	if out, err := tools["list_collaborator_bots"].InvokableRun(t.Context(), `  `); err != nil || !strings.Contains(out, `"self_bot_id"`) {
		t.Fatalf("list_collaborator_bots with blank raw failed: out=%s err=%v", out, err)
	}

	// Numeric coordinates and omitted optional parameters should not fail input decoding.
	r.t.State = "running"
	r.t.PendingInput = nil
	if out, err := tools["click_browser_workspace"].InvokableRun(t.Context(), `{"observation_id":"o1","x":12,"y":34}`); err != nil || !strings.Contains(out, "请先打开 Bot 浏览器") {
		t.Fatalf("click_browser_workspace with numeric coords failed decoding: out=%s err=%v", out, err)
	}
	if out, err := tools["pointer_browser_workspace"].InvokableRun(t.Context(), `{"action":"move","x":10,"y":20}`); err != nil || !strings.Contains(out, "请先打开 Bot 浏览器") {
		t.Fatalf("pointer_browser_workspace without optional end_x/end_y failed decoding: out=%s err=%v", out, err)
	}
	if out, err := tools["handle_browser_dialog"].InvokableRun(t.Context(), `{"action":"accept"}`); err != nil || !strings.Contains(out, "请先打开 Bot 浏览器") {
		t.Fatalf("handle_browser_dialog without optional text failed decoding: out=%s err=%v", out, err)
	}
}
