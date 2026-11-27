package agent

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

type segmentedModel struct{}

func (m segmentedModel) WithTools(_ []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return m, nil
}

func (m segmentedModel) Generate(_ context.Context, messages []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	calls := 0
	for _, message := range messages {
		if message.Role == schema.Tool {
			calls++
		}
	}
	if calls >= 130 {
		return schema.AssistantMessage("任务已完成", nil), nil
	}
	return schema.AssistantMessage("", []schema.ToolCall{{
		ID: fmt.Sprintf("step-%d", calls), Type: "function",
		Function: schema.FunctionCall{Name: "record_step", Arguments: `{}`},
	}}), nil
}

func (m segmentedModel) Stream(ctx context.Context, messages []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	reply, err := m.Generate(ctx, messages, opts...)
	return schema.StreamReaderFromArray([]*schema.Message{reply}), err
}

func TestAssistantContinuesWithCompletedToolExchanges(t *testing.T) {
	var calls atomic.Int32
	record := Tool{Name: "record_step", Run: func(context.Context, string) (string, error) {
		calls.Add(1)
		return `{"ok":true}`, nil
	}}
	reply, err := RunAssistant(t.Context(), segmentedModel{}, Conversation{}, "完成所有步骤", []tool.BaseTool{record})
	if err != nil || reply != "任务已完成" || calls.Load() != 130 {
		t.Fatalf("segmented task did not complete exactly once per step: reply=%q calls=%d err=%v", reply, calls.Load(), err)
	}
}

func TestRuntimeFollowsOriginalGoal(t *testing.T) {
	messages := (Conversation{Runtime: "人工已交还，请先观察", RuntimeAfterGoal: true}).messages("请人工接管并继续")
	if len(messages) != 2 || messages[0].Role != schema.User || messages[0].Content != "请人工接管并继续" || messages[1].Role != schema.System || messages[1].Content != "人工已交还，请先观察" {
		t.Fatalf("unexpected resumed message ordering: %+v", messages)
	}
	initial := (Conversation{Runtime: "首次尝试"}).messages("原始任务")
	if len(initial) != 2 || initial[0].Role != schema.System || initial[1].Role != schema.User {
		t.Fatalf("initial message order changed: %+v", initial)
	}
}
