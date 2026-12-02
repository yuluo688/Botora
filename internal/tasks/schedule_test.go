package tasks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"botora/internal/browser"
	"botora/internal/platform"
	"botora/internal/store"
	"botora/internal/teststore"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

const scheduledReportGoal = "读取工作区的 notes.md，把重点整理成 summary.md 发给我。"

type scheduledReportModel struct{}

func (m scheduledReportModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	available := map[string]bool{}
	for _, info := range tools {
		available[info.Name] = true
	}
	for _, name := range []string{"read_workspace_text", "attach_text_file", "host_exec", "request_user_input", scheduleToolName, listScheduleToolName} {
		if !available[name] {
			return nil, fmt.Errorf("scheduled task is missing %s", name)
		}
	}
	return m, nil
}

func (m scheduledReportModel) Stream(ctx context.Context, messages []*schema.Message, options ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	result, err := m.Generate(ctx, messages, options...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{result}), nil
}

func (m scheduledReportModel) Generate(_ context.Context, messages []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	var hasGoal, hasScheduleContext bool
	var receipts []*schema.Message
	for _, message := range messages {
		switch message.Role {
		case schema.User:
			hasGoal = hasGoal || message.Content == scheduledReportGoal
			hasScheduleContext = hasScheduleContext || (strings.Contains(message.Content, "<runtime>") && strings.Contains(message.Content, "当前是 Botora 定时任务"))
		case schema.Tool:
			receipts = append(receipts, message)
		}
	}
	if !hasGoal || !hasScheduleContext {
		return nil, errors.New("missing scheduled work instructions")
	}
	var call schema.FunctionCall
	switch len(receipts) {
	case 0:
		call = schema.FunctionCall{Name: "read_workspace_text", Arguments: `{"path":"notes.md"}`}
	case 1:
		var result struct {
			Content string `json:"content"`
		}
		if err := json.Unmarshal([]byte(receipts[0].Content), &result); err != nil || result.Content != "本周已完成排期。" {
			return nil, fmt.Errorf("workspace document was not read: %s", receipts[0].Content)
		}
		call = schema.FunctionCall{Name: "attach_text_file", Arguments: `{"name":"summary.md","content":"# 摘要\n本周已完成排期。"}`}
	default:
		if !strings.Contains(receipts[1].Content, `"prepared_for_reply":true`) {
			return nil, fmt.Errorf("report attachment was not prepared: %s", receipts[1].Content)
		}
		return schema.AssistantMessage("已附上工作区报告摘要。", nil), nil
	}
	return schema.AssistantMessage("", []schema.ToolCall{{ID: fmt.Sprintf("report-%d", len(receipts)), Type: "function", Function: call}}), nil
}

func TestScheduledPromptReadsWorkspaceAndDeliversReport(t *testing.T) {
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.UpdateBotHostControl("b1", store.HostControlFull); err != nil {
		t.Fatal(err)
	}
	if err := db.UploadWorkspaceFile("b1", "notes.md", []byte("本周已完成排期。")); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	routine, err := db.AddRoutineWithDelay(store.Routine{BotID: "b1", Name: "整理周报", Goal: scheduledReportGoal, Schedule: store.ScheduleOnce}, now, 30)
	if err != nil {
		t.Fatal(err)
	}
	service := New(t.Context(), db, nil, Options{ProductionModel: scheduledReportModel{}})
	defer service.Close()
	if err := db.FireAvailableRoutines(time.Unix(routine.Next, 0), true, false); err != nil {
		t.Fatal(err)
	}
	items, err := db.Routines("b1")
	if err != nil || len(items) != 1 || items[0].Last == "" || items[0].Enabled {
		t.Fatal("scheduled work was not queued", items, err)
	}
	taskID := items[0].Last
	timer := time.NewTimer(6 * time.Second)
	defer timer.Stop()
	for {
		changed := db.EventSignal()
		task, err := db.Task(taskID)
		if err != nil || task.State == "failed" {
			t.Fatal("scheduled work failed", task, err)
		}
		if task.State == "succeeded" {
			attachment, err := db.ChatAttachment("b1", taskID)
			if err != nil || attachment.Name != "summary.md" || string(attachment.Data) != "# 摘要\n本周已完成排期。" {
				t.Fatal("scheduled work did not deliver an actual Markdown file", attachment, err)
			}
			return
		}
		select {
		case <-changed:
		case <-timer.C:
			t.Fatal("scheduler did not finish the free-form task", task)
		}
	}
}

func TestScheduledToolsUseWorkspaceBrowser(t *testing.T) {
	a := newTestAssistant(t)
	a.s.browser = new(browser.Manager)
	profiles, err := browser.NewDirectWorkspaceProfiles(t.Context(), t.TempDir(), "", "unused", a.s.browser)
	if err != nil {
		t.Fatal(err)
	}
	defer profiles.Close()
	a.r.opt.WorkspaceProfiles = profiles
	a.r.opt.LoginProfiles = new(browser.Profiles)
	a.r.opt.LoginURL = "https://example.org/login"
	a.r.opt.LoginReadURL = "https://example.org/public"
	a.r.opt.LoginReadSelector = "main"
	tools := testToolsMap(t, a)
	for _, name := range []string{"search_public_web", "open_browser_workspace", "inspect_browser_workspace", "scroll_browser_workspace", "capture_browser_workspace", "request_browser_takeover", "request_user_input", "evaluate_browser_workspace", "type_browser_workspace", "host_exec", scheduleToolName, listScheduleToolName} {
		if tools[name] == nil {
			t.Fatalf("scheduled task missing %s", name)
		}
	}
	for _, name := range []string{"open_public_page", "inspect_public_page", "capture_public_screenshot", "request_human_login", "list_saved_public_pages", savedLoginTool} {
		if tools[name] != nil {
			t.Fatalf("scheduled task exposed %s", name)
		}
	}
	if result, err := tools["open_browser_workspace"].InvokableRun(t.Context(), `{"target":"file:///secret"}`); err != nil || !strings.Contains(result, "HTTP 或 HTTPS") || a.group != nil {
		t.Fatal("scheduled browser accepted a non-web target", result, err)
	}
}

type scheduledWorkspaceModel struct{ address string }

func (m scheduledWorkspaceModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	available := map[string]bool{}
	for _, info := range tools {
		available[info.Name] = true
	}
	if !available["open_browser_workspace"] || !available["capture_browser_workspace"] || available["open_public_page"] {
		return nil, errors.New("scheduled browser tools are not routed to the Bot workspace")
	}
	return m, nil
}

func (m scheduledWorkspaceModel) Stream(ctx context.Context, messages []*schema.Message, options ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	result, err := m.Generate(ctx, messages, options...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{result}), nil
}

func (m scheduledWorkspaceModel) Generate(_ context.Context, messages []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	var replies []string
	for _, message := range messages {
		if message.Role == schema.Tool {
			replies = append(replies, message.Content)
		}
	}
	var call schema.FunctionCall
	switch len(replies) {
	case 0:
		call = schema.FunctionCall{Name: "open_browser_workspace", Arguments: fmt.Sprintf(`{"target":%q}`, m.address)}
	case 1:
		if !strings.Contains(replies[0], "scheduled workspace fixture") {
			return nil, fmt.Errorf("workspace page was not observed: %s", replies[0])
		}
		call = schema.FunctionCall{Name: "capture_browser_workspace", Arguments: `{}`}
	default:
		if !strings.Contains(replies[1], `"captured":true`) {
			return nil, fmt.Errorf("workspace screenshot was not attached: %s", replies[1])
		}
		return schema.AssistantMessage("已附上浏览器截图。", nil), nil
	}
	return schema.AssistantMessage("", []schema.ToolCall{{ID: fmt.Sprintf("workspace-%d", len(replies)), Type: "function", Function: call}}), nil
}

func TestScheduledWorkspaceBrowserDeliversScreenshot(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("requires Chromium")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 25*time.Second)
	defer cancel()
	exe, err := platform.BrowserPath(os.Getenv("BOTORA_BROWSER_EXECUTABLE"))
	if err != nil {
		t.Fatal(err)
	}
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><title>scheduled workspace fixture</title><main>scheduled workspace fixture</main>`)
	}))
	defer page.Close()
	dir := t.TempDir()
	db, err := teststore.OpenWithBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.EnsureBotWorkspace("b1"); err != nil {
		t.Fatal(err)
	}
	manager := browser.New(ctx, exe, "unused", time.Second)
	defer manager.Close()
	profiles, err := browser.NewDirectWorkspaceProfiles(ctx, dir, exe, "unused", manager)
	if err != nil {
		t.Fatal(err)
	}
	defer profiles.Close()
	now := time.Now()
	routine, err := db.AddRoutineWithDelay(store.Routine{BotID: "b1", Name: "网页截图", Goal: "打开 " + page.URL + " 并附上截图", Schedule: store.ScheduleOnce}, now, 30)
	if err != nil {
		t.Fatal(err)
	}
	service := New(ctx, db, manager, Options{ProductionModel: scheduledWorkspaceModel{page.URL}, WorkspaceProfiles: profiles})
	defer service.Close()
	if err := db.FireAvailableRoutines(time.Unix(routine.Next, 0), true, true); err != nil {
		t.Fatal(err)
	}
	items, err := db.Routines("b1")
	if err != nil || len(items) != 1 || items[0].Last == "" {
		t.Fatal("scheduled work was not queued", items, err)
	}
	id := items[0].Last
	for {
		changed := db.EventSignal()
		task, err := db.Task(id)
		if err != nil || task.State == "failed" || task.State == "interrupted" {
			t.Fatal("scheduled workspace browsing failed", task, err)
		}
		if task.State == "succeeded" {
			break
		}
		select {
		case <-changed:
		case <-ctx.Done():
			t.Fatal("scheduled browser did not finish", task)
		}
	}
	info, err := db.ScreenshotInfo(id)
	if err != nil || info == nil || !info.Workspace || !strings.HasPrefix(info.URL, page.URL) {
		t.Fatal("missing workspace screenshot record", info, err)
	}
	data, err := db.ScreenshotJPEG("b1", id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := jpeg.DecodeConfig(bytes.NewReader(data)); err != nil {
		t.Fatal("saved workspace screenshot is not a JPEG", err)
	}
}

func TestSchedulerDeliversOneTimeReminderWithoutModel(t *testing.T) {
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := New(t.Context(), db, nil, Options{})
	defer service.Close()
	at := time.Now()
	routine, err := db.AddRoutineWithDelay(store.Routine{
		BotID: "b1", Name: "测试提醒", Goal: "任务完毕",
		Kind: store.RoutineReminder, Schedule: store.ScheduleOnce,
	}, at, 1)
	if err != nil {
		t.Fatal(err)
	}

	timer := time.NewTimer(6 * time.Second)
	defer timer.Stop()
	for {
		changed := db.EventSignal()
		items, err := db.Routines("b1")
		if err != nil || len(items) != 1 || items[0].ID != routine.ID {
			t.Fatal("scheduled reminder missing", items, err)
		}
		if items[0].Last != "" {
			reply, err := db.ChatReply(items[0].Last)
			if err != nil || reply != "任务完毕" || items[0].Enabled {
				t.Fatal("scheduled reminder did not complete", items[0], reply, err)
			}
			return
		}
		select {
		case <-changed:
		case <-timer.C:
			t.Fatal("scheduler did not deliver the reminder")
		}
	}
}
