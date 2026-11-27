package tasks

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"bothub/internal/store"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

type factoryMockModel struct {
	step     *atomic.Int32
	hasTools bool
}

func (m factoryMockModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	m.hasTools = len(tools) > 0
	return m, nil
}

func (m factoryMockModel) Stream(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	reply, err := m.Generate(ctx, input, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{reply}), nil
}

func (m factoryMockModel) Generate(_ context.Context, input []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	hasTools := m.hasTools || len(model.GetCommonOptions(&model.Options{}, opts...).Tools) > 0
	if !hasTools {
		return schema.AssistantMessage(`{"role":"专注代码评审、重构优化与缺陷排查的专家助手。","greeting":"你好！我是代码审校员，擅长帮你发现代码隐患并给出简洁修改方案，随时把代码发给我吧。"}`, nil), nil
	}
	switch m.step.Add(1) {
	case 1:
		return schema.AssistantMessage("", []schema.ToolCall{{
			ID:       "call-bot",
			Type:     "function",
			Function: schema.FunctionCall{Name: createBotToolName, Arguments: `{"name":"代码审校员"}`},
		}}), nil
	case 2:
		return schema.AssistantMessage("", []schema.ToolCall{{
			ID:       "call-group",
			Type:     "function",
			Function: schema.FunctionCall{Name: createGroupToolName, Arguments: `{"name":"研发评审组","topic":"协作审校新需求","member_ids":["b1","b2"]}`},
		}}), nil
	default:
		var lastTool string
		for _, msg := range input {
			if msg.Role == schema.Tool {
				lastTool = msg.Content
			}
		}
		return schema.AssistantMessage("已为你创建新 Bot 并拉好群聊："+lastTool, nil), nil
	}
}

func TestBotCanCreateBotAndGroupWithAutoRoleRandomAppearanceAndWelcome(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	mock := factoryMockModel{step: &atomic.Int32{}}
	svc := New(t.Context(), db, nil, Options{ProductionModel: mock})
	defer svc.Close()

	task, err := svc.SubmitMessage("b1", "create-team-task", "帮我建一个叫代码审校员的新 Bot，再建个群聊一起协作", true, "")
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		current, err := db.Task(task.ID)
		if err != nil {
			t.Fatal(err)
		}
		if current.State == "succeeded" {
			break
		}
		if current.State == "failed" || current.State == "cancelled" || current.State == "interrupted" {
			events, _ := db.Events(task.ID, 0)
			t.Fatalf("task ended in unexpected state %q: %s (events=%+v)", current.State, current.Message, events)
		}
	}
	finalTask, err := db.Task(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if finalTask.State != "succeeded" {
		t.Fatalf("timed out waiting for task completion, state=%q msg=%s", finalTask.State, finalTask.Message)
	}
	b1Conv, err := db.Conversation("b1", 0)
	if err != nil || len(b1Conv.Turns) == 0 || !strings.Contains(b1Conv.Turns[len(b1Conv.Turns)-1].Reply, "已为你创建新 Bot 并拉好群聊") {
		t.Fatalf("unexpected b1 conversation: %+v err=%v", b1Conv, err)
	}

	b2, err := db.Bot("b2")
	if err != nil {
		t.Fatalf("expected created bot b2: %v", err)
	}
	if b2.Name != "代码审校员" || b2.Role != "专注代码评审、重构优化与缺陷排查的专家助手。" || !b2.Appearance.Valid() {
		t.Fatalf("unexpected b2 profile: %+v", b2)
	}
	conv, err := db.Conversation("b2", 0)
	if err != nil || len(conv.Turns) != 1 || conv.Turns[0].Prompt != "" || !strings.Contains(conv.Turns[0].Reply, "代码审校员") {
		t.Fatalf("expected b2 proactive welcome message, got %+v err=%v", conv, err)
	}

	groups, err := db.Groups()
	if err != nil || len(groups) != 1 || groups[0].Name != "研发评审组" || len(groups[0].MemberIDs) != 2 {
		t.Fatalf("expected created group with 2 members, got %+v err=%v", groups, err)
	}

	// Ensure bot cannot escalate privileges by passing host_control=full.
	a := &assistantRun{s: svc, r: &run{t: finalTask, ctx: t.Context(), opt: svc.opt.Load(), gen: 1}, runID: finalTask.ID, hostControl: store.HostControlStandard}
	_, err = a.runCreateBotTool(t.Context(), createBotToolInput{Name: "越权助手", HostControl: store.HostControlFull})
	if err == nil {
		t.Fatal("expected create_bot with host_control=full to be rejected")
	}

	// Ensure created Bot conversation JSON serialization keeps welcome message intact.
	if _, err := json.Marshal(conv); err != nil {
		t.Fatal(err)
	}
}
