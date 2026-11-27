package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"bothub/internal/store"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

const reminderRequestText = "创建一个定时任务，30秒后提醒我任务完毕"

type scheduleModel struct{}

func (m scheduleModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	var present bool
	for _, tool := range tools {
		if tool.Name == scheduleToolName {
			present = true
		}
		if strings.HasPrefix(tool.Name, "host_") || tool.Name == "get_host_status" {
			return nil, fmt.Errorf("native scheduling exposed host tool %s", tool.Name)
		}
	}
	if !present {
		return nil, errors.New("missing Botora schedule tool")
	}
	return m, nil
}

func (m scheduleModel) Stream(ctx context.Context, messages []*schema.Message, options ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	result, err := m.Generate(ctx, messages, options...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{result}), nil
}

func (m scheduleModel) Generate(_ context.Context, messages []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	var hasPrompt, hasPolicy bool
	var receipts []string
	for _, message := range messages {
		switch message.Role {
		case schema.User:
			hasPrompt = hasPrompt || message.Content == reminderRequestText
		case schema.System:
			hasPolicy = hasPolicy || strings.Contains(message.Content, scheduleToolName) && strings.Contains(message.Content, "默认指 Botora")
		case schema.Tool:
			var result struct {
				ID      string `json:"id"`
				Next    string `json:"next_at"`
				SavedIn string `json:"saved_in"`
			}
			if err := json.Unmarshal([]byte(message.Content), &result); err != nil ||
				result.ID == "" || result.Next == "" || !strings.HasPrefix(result.SavedIn, "Botora") {
				return nil, fmt.Errorf("invalid persisted schedule receipt: %s", message.Content)
			}
			receipts = append(receipts, result.ID)
		}
	}
	if !hasPrompt || !hasPolicy {
		return nil, errors.New("missing natural-language request or Botora schedule policy")
	}
	if len(receipts) >= 2 {
		if receipts[0] != receipts[1] {
			return nil, errors.New("replayed tool call created a second schedule")
		}
		return schema.AssistantMessage("已在 Botora 创建 30 秒后的提醒。", nil), nil
	}
	return schema.AssistantMessage("", []schema.ToolCall{{
		ID: fmt.Sprintf("schedule-%d", len(receipts)), Type: "function",
		Function: schema.FunctionCall{
			Name: scheduleToolName, Arguments: `{"name":"任务完毕","goal":"任务完毕","kind":"reminder","schedule":"once","delay_seconds":30}`,
		},
	}}), nil
}

func TestDirectChatCreatesAndDeliversNativeSchedule(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.UpdateBotHostControl("b1", store.HostControlFull); err != nil {
		t.Fatal(err)
	}
	service := New(t.Context(), db, nil, Options{ProductionModel: scheduleModel{}, Interval: 10 * time.Millisecond})
	defer service.Close()
	start := time.Now().Unix()
	task, err := service.SubmitMessage("b1", "native-schedule-test", reminderRequestText, true, "")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	poll := time.NewTicker(20 * time.Millisecond)
	defer poll.Stop()
	for {
		task, err = db.Task(task.ID)
		if err != nil || task.State == "failed" {
			t.Fatalf("chat task failed: %+v %v", task, err)
		}
		if task.State == "succeeded" {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("chat task did not finish: %+v", task)
		case <-poll.C:
		}
	}
	list, err := db.Routines("b1")
	if err != nil || len(list) != 1 {
		t.Fatalf("expected a single persisted schedule: %+v %v", list, err)
	}
	item := list[0]
	if item.Kind != store.RoutineReminder || item.Schedule != store.ScheduleOnce ||
		item.Goal != "任务完毕" || item.Next < start+30 || item.Next > time.Now().Unix()+31 {
		t.Fatalf("wrong reminder: %+v", item)
	}
	if err := service.ApplySettings(Options{}, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	for _, instant := range []int64{item.Next - 1, item.Next, item.Next + 1} {
		if err := db.FireAvailableRoutines(time.Unix(instant, 0), service.ChatEnabled(), false); err != nil {
			t.Fatal(err)
		}
	}
	conversation, err := db.Conversation("b1", 0)
	if err != nil || len(conversation.Turns) != 2 {
		t.Fatalf("expected original turn and single reminder: %+v %v", conversation, err)
	}
	turn := conversation.Turns[1]
	if turn.Reply != "任务完毕" || !turn.PromptDeleted || turn.Prompt != "" || turn.State != "succeeded" {
		t.Fatalf("reminder did not arrive in the Bot's direct conversation: %+v", turn)
	}
	list, err = db.Routines("b1")
	if err != nil || len(list) != 1 || list[0].Enabled || list[0].Last != turn.TaskID {
		t.Fatalf("one-time reminder is not marked complete: %+v %v", list, err)
	}
}

func TestNativeScheduleRequestsUseToolEnabledQueue(t *testing.T) {
	a := newTestAssistant(t)
	a.s.active = map[string]*run{a.r.t.ID: a.r}
	for i, prompt := range []string{reminderRequestText, "提醒我 30 秒后关火", "请帮我 30 秒后提醒我取文件"} {
		queued, err := a.s.SubmitMessage("b1", fmt.Sprintf("queued-reminder-%d", i), prompt, true, "")
		if err != nil || queued.State != "queued" || a.r.gen != 1 {
			t.Fatalf("request %q was routed into an active task's tool-free interjection: %+v %v", prompt, queued, err)
		}
	}
	for text, want := range map[string]bool{
		"麻烦帮我过五分钟提醒我关火":                 true,
		"提醒我下周一早上例会":                    true,
		"请 新建 一个 Botora 里的定时任务":         true,
		"请帮我每天 9 点提醒我喝水":                true,
		"remind me in 30 seconds":       true,
		"请在 Windows 任务计划程序创建计划任务":       false,
		"创建一个定时任务，30秒后提醒我下班。另外，看看本地文件。": false,
		"如何创建定时任务？":                     false,
		"请帮我打包本地文件":                     false,
	} {
		if got := nativeScheduleRequest(text); got != want {
			t.Errorf("nativeScheduleRequest(%q) = %v, want %v", text, got, want)
		}
	}
}
