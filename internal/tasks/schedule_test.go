package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"bothub/internal/browser"
	"bothub/internal/store"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

const scheduledReportGoal = "读取工作区的 notes.md，把重点整理成 summary.md 发给我。"

type scheduledReportModel struct{}

func (m scheduledReportModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	available := map[string]bool{}
	for _, info := range tools {
		available[info.Name] = true
		if strings.HasPrefix(info.Name, "host_") || info.Name == scheduleToolName || info.Name == "ask_other_bot" {
			return nil, fmt.Errorf("scheduled task exposed %s", info.Name)
		}
	}
	if !available["read_workspace_text"] || !available["attach_text_file"] {
		return nil, errors.New("scheduled task is missing workspace and delivery tools")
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
		case schema.System:
			hasScheduleContext = hasScheduleContext || strings.Contains(message.Content, "当前是 Botora 定时任务")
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
	db, err := store.Open(t.TempDir())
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

func TestScheduledToolsUseAnonymousPublicBrowser(t *testing.T) {
	a := newTestAssistant(t)
	a.restricted, a.interactive = true, true
	a.s.browser = new(browser.Manager)
	a.r.opt.WorkspaceProfiles = new(browser.Profiles)
	a.r.opt.LoginProfiles = new(browser.Profiles)
	a.r.opt.LoginURL = "https://example.org/login"
	a.r.opt.LoginReadURL = "https://example.org/public"
	a.r.opt.LoginReadSelector = "main"
	tools := testToolsMap(t, a)
	for _, name := range []string{"search_public_web", "open_public_page", "inspect_public_page", "scroll_public_page", "deliver_public_result"} {
		if tools[name] == nil {
			t.Fatalf("scheduled task missing %s", name)
		}
	}
	for _, name := range []string{"open_browser_workspace", "request_human_login", "list_saved_public_pages", "request_user_input", scheduleToolName} {
		if tools[name] != nil {
			t.Fatalf("scheduled task exposed %s", name)
		}
	}
	if result, err := tools["open_public_page"].InvokableRun(t.Context(), `{"target":"https://127.0.0.1/"}`); err != nil || !strings.Contains(result, "只可打开") || a.group != nil {
		t.Fatal("scheduled browser accepted a private target", result, err)
	}
}

func TestSchedulerDeliversOneTimeReminderWithoutModel(t *testing.T) {
	db, err := store.Open(t.TempDir())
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
