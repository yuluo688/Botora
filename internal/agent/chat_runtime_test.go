package agent

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"botora/internal/i18n"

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
	if len(messages) != 2 || messages[0].Role != schema.User || messages[0].Content != "请人工接管并继续" || messages[1].Role != schema.User || !strings.Contains(messages[1].Content, "<runtime>") || !strings.Contains(messages[1].Content, "人工已交还，请先观察") {
		t.Fatalf("unexpected resumed message ordering: %+v", messages)
	}
	initial := (Conversation{Runtime: "首次尝试"}).messages("原始任务")
	if len(initial) != 2 || initial[0].Role != schema.User || !strings.Contains(initial[0].Content, "<runtime>") || !strings.Contains(initial[0].Content, "首次尝试") || initial[1].Role != schema.User || initial[1].Content != "原始任务" {
		t.Fatalf("initial message order changed: %+v", initial)
	}
}

type recordMessagesModel struct {
	seen  *[][]*schema.Message
	reply string
}

func (m recordMessagesModel) WithTools(_ []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return m, nil
}

func (m recordMessagesModel) Stream(ctx context.Context, messages []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	reply, err := m.Generate(ctx, messages, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{reply}), nil
}

func (m recordMessagesModel) Generate(_ context.Context, messages []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	*m.seen = append(*m.seen, append([]*schema.Message(nil), messages...))
	reply := m.reply
	if reply == "" {
		reply = "ok"
	}
	return schema.AssistantMessage(reply, nil), nil
}

func TestSingleSystemPromptAndCacheablePrefix(t *testing.T) {
	scheduleTool := Tool{Name: "create_botora_schedule", Description: "schedule", Run: func(context.Context, string) (string, error) { return `{}`, nil }}
	var recorded [][]*schema.Message
	baseConv := Conversation{
		Role:              "技术架构助手",
		Memory:            "输出精简要点",
		GroupSystemPrompt: "群聊「研发组」协作规则",
		OlderHistory:      true,
	}

	c1 := baseConv
	c1.Runtime = "第一轮状态"
	if _, err := RunAssistant(t.Context(), recordMessagesModel{seen: &recorded}, c1, "检查任务", []tool.BaseTool{scheduleTool}); err != nil {
		t.Fatalf("first RunAssistant failed: %v", err)
	}

	time.Sleep(1100 * time.Millisecond)

	c2 := baseConv
	c2.Runtime = "恢复后状态"
	c2.RuntimeAfterGoal = true
	if _, err := RunAssistant(t.Context(), recordMessagesModel{seen: &recorded}, c2, "检查任务", []tool.BaseTool{scheduleTool}); err != nil {
		t.Fatalf("second RunAssistant failed: %v", err)
	}

	if len(recorded) != 2 {
		t.Fatalf("expected 2 captured runs, got %d", len(recorded))
	}
	for i, msgs := range recorded {
		if len(msgs) < 3 || msgs[0].Role != schema.System {
			t.Fatalf("run %d missing single leading system prompt: %+v", i, msgs)
		}
		for j := 1; j < len(msgs); j++ {
			if msgs[j].Role == schema.System {
				t.Fatalf("run %d emitted unexpected extra system message at index %d: %+v", i, j, msgs[j])
			}
		}
		sys := msgs[0].Content
		for _, want := range []string{"技术架构助手", "输出精简要点", "群聊「研发组」协作规则", "read_older_conversation"} {
			if !strings.Contains(sys, want) {
				t.Fatalf("run %d system prompt missing %q", i, want)
			}
		}
		if strings.Contains(sys, "当前服务时间：") || strings.Contains(sys, "第一轮状态") || strings.Contains(sys, "恢复后状态") {
			t.Fatalf("run %d leaked dynamic runtime or timestamp into system prompt:\n%s", i, sys)
		}
		// Verify static-to-dynamic ordering inside system instruction.
		roleIdx := strings.Index(sys, "技术架构助手")
		memIdx := strings.Index(sys, "输出精简要点")
		groupIdx := strings.Index(sys, "群聊「研发组」协作规则")
		histIdx := strings.Index(sys, "read_older_conversation")
		if !(roleIdx < memIdx && memIdx < groupIdx && groupIdx < histIdx) {
			t.Fatalf("unexpected system section order: role=%d mem=%d group=%d hist=%d", roleIdx, memIdx, groupIdx, histIdx)
		}
	}
	if recorded[0][0].Content != recorded[1][0].Content {
		t.Fatalf("system prefix changed across time/runtime, breaking KV cache:\n--- run 0 ---\n%s\n--- run 1 ---\n%s", recorded[0][0].Content, recorded[1][0].Content)
	}
	// Run 0 (!RuntimeAfterGoal): runtime before goal.
	if !strings.Contains(recorded[0][1].Content, "<runtime>") || !strings.Contains(recorded[0][1].Content, "当前服务时间：") || !strings.Contains(recorded[0][1].Content, "第一轮状态") || recorded[0][2].Content != "检查任务" {
		t.Fatalf("unexpected !RuntimeAfterGoal messages: %+v", recorded[0])
	}
	// Run 1 (RuntimeAfterGoal): runtime after goal.
	if recorded[1][1].Content != "检查任务" || !strings.Contains(recorded[1][2].Content, "<runtime>") || !strings.Contains(recorded[1][2].Content, "当前服务时间：") || !strings.Contains(recorded[1][2].Content, "恢复后状态") {
		t.Fatalf("unexpected RuntimeAfterGoal messages: %+v", recorded[1])
	}
}

func TestNativeLoopPreservesLiteralBracesInSystemInstruction(t *testing.T) {
	var recorded [][]*schema.Message
	instruction := `包含字面量 JSON {"key": "value"} 和未闭合 {brace`
	reply, err := execute(
		t.Context(),
		recordMessagesModel{seen: &recorded},
		nil,
		[]*schema.Message{schema.UserMessage("你好")},
		2,
		instruction,
	)
	if err != nil {
		t.Fatalf("native loop failed with literal braces: %v", err)
	}
	if reply != "ok" || len(recorded) != 1 || recorded[0][0].Content != instruction {
		t.Fatalf("literal braces instruction altered or missing: reply=%q recorded=%+v", reply, recorded)
	}
}

func TestBuiltInBrowserDefaultPolicyWithHostControl(t *testing.T) {
	noop := func(context.Context, string) (string, error) { return `{}`, nil }
	hostTools := []tool.BaseTool{
		Tool{Name: "get_host_status", Description: "status", Run: noop},
		Tool{Name: "host_launch", Description: "launch", Run: noop},
		Tool{Name: "request_host_takeover", Description: "host takeover", Run: noop},
	}

	var withBrowser [][]*schema.Message
	bothTools := append(append([]tool.BaseTool(nil), hostTools...),
		Tool{Name: "open_browser_workspace", Description: "open", Run: noop},
		Tool{Name: "request_browser_takeover", Description: "browser takeover", Run: noop},
	)
	if _, err := RunAssistant(t.Context(), recordMessagesModel{seen: &withBrowser}, Conversation{}, "打开网页登录", bothTools); err != nil {
		t.Fatalf("RunAssistant with both browser and host tools failed: %v", err)
	}
	if len(withBrowser) != 1 {
		t.Fatalf("expected 1 call, got %d", len(withBrowser))
	}
	bothSys := withBrowser[0][0].Content
	for _, want := range []string{
		"默认用 Bot 内置浏览器",
		"open_browser_workspace",
		"request_browser_takeover",
		"勿用宿主机工具启动或操控电脑桌面浏览器",
		"网页任务和网页接管勿改用电脑桌面浏览器或 request_host_takeover",
	} {
		if !strings.Contains(bothSys, want) {
			t.Fatalf("system prompt missing %q:\n%s", want, bothSys)
		}
	}

	var hostOnly [][]*schema.Message
	if _, err := RunAssistant(t.Context(), recordMessagesModel{seen: &hostOnly}, Conversation{}, "启动桌面软件", hostTools); err != nil {
		t.Fatalf("RunAssistant host-only failed: %v", err)
	}
	if len(hostOnly) != 1 {
		t.Fatalf("expected 1 host-only call, got %d", len(hostOnly))
	}
	hostSys := hostOnly[0][0].Content
	if strings.Contains(hostSys, "默认用 Bot 内置浏览器") || strings.Contains(hostSys, "request_browser_takeover") {
		t.Fatalf("host-only prompt unexpectedly referenced built-in browser tools:\n%s", hostSys)
	}
}

func TestLocaleRuntimeHintPreservesSystemPromptPrefix(t *testing.T) {
	conv := Conversation{
		Role:   "Architecture Assistant",
		Memory: "Concise replies",
	}
	locales := []struct {
		loc  i18n.Locale
		hint string
		lang string
	}{
		{i18n.ZhCN, "默认回复语言：简体中文（zh-CN）", "Simplified Chinese (zh-CN / 简体中文)"},
		{i18n.ZhTW, "默認回覆語言：繁體中文（zh-TW）", "Traditional Chinese (zh-TW / 繁體中文)"},
		{i18n.En, "Default reply language: English (en)", "English (en)"},
		{i18n.Ja, "既定の返信言語：日本語（ja）", "Japanese (ja / 日本語)"},
	}

	var chatSystemPrefix string
	var assistantSystemPrefix string
	for _, tc := range locales {
		ctx := i18n.WithLocale(t.Context(), tc.loc)

		var chatMsgs [][]*schema.Message
		if _, err := RunChat(ctx, recordMessagesModel{seen: &chatMsgs}, conv, "Check status"); err != nil {
			t.Fatalf("RunChat(%s) failed: %v", tc.loc, err)
		}
		if len(chatMsgs) != 1 || len(chatMsgs[0]) < 2 {
			t.Fatalf("RunChat(%s) unexpected messages: %+v", tc.loc, chatMsgs)
		}
		if chatSystemPrefix == "" {
			chatSystemPrefix = chatMsgs[0][0].Content
		} else if chatMsgs[0][0].Content != chatSystemPrefix {
			t.Fatalf("RunChat(%s) altered static system prompt prefix", tc.loc)
		}
		if !strings.Contains(chatMsgs[0][1].Content, tc.hint) {
			t.Fatalf("RunChat(%s) runtime missing hint %q in %q", tc.loc, tc.hint, chatMsgs[0][1].Content)
		}

		var assistantMsgs [][]*schema.Message
		if _, err := RunAssistant(ctx, recordMessagesModel{seen: &assistantMsgs}, conv, "Check status", nil); err != nil {
			t.Fatalf("RunAssistant(%s) failed: %v", tc.loc, err)
		}
		if len(assistantMsgs) != 1 || len(assistantMsgs[0]) < 2 {
			t.Fatalf("RunAssistant(%s) unexpected messages: %+v", tc.loc, assistantMsgs)
		}
		if assistantSystemPrefix == "" {
			assistantSystemPrefix = assistantMsgs[0][0].Content
		} else if assistantMsgs[0][0].Content != assistantSystemPrefix {
			t.Fatalf("RunAssistant(%s) altered static system prompt prefix", tc.loc)
		}
		if !strings.Contains(assistantMsgs[0][1].Content, tc.hint) {
			t.Fatalf("RunAssistant(%s) runtime missing hint %q in %q", tc.loc, tc.hint, assistantMsgs[0][1].Content)
		}

		var draftMsgs [][]*schema.Message
		draftModel := recordMessagesModel{seen: &draftMsgs, reply: `{"role":"Helper role","greeting":"Hello!"}`}
		draft, err := GenerateBotProfile(ctx, draftModel, "Alpha", "")
		if err != nil {
			t.Fatalf("GenerateBotProfile(%s) failed: %v", tc.loc, err)
		}
		if draft.Role != "Helper role" || draft.Greeting != "Hello!" {
			t.Fatalf("GenerateBotProfile(%s) unexpected draft: %+v", tc.loc, draft)
		}
		if len(draftMsgs) != 1 || len(draftMsgs[0]) < 2 || !strings.Contains(draftMsgs[0][1].Content, tc.lang) {
			t.Fatalf("GenerateBotProfile(%s) missing default_language %q in %+v", tc.loc, tc.lang, draftMsgs)
		}
	}
}
