package agent

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"botora/internal/skill"
	"botora/internal/store"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

type nativeScriptModel struct {
	turns []*schema.Message
	idx   atomic.Int32
}

func (m *nativeScriptModel) WithTools(_ []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return m, nil
}

func (m *nativeScriptModel) Generate(_ context.Context, _ []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	i := int(m.idx.Add(1) - 1)
	if i >= len(m.turns) {
		return schema.AssistantMessage("done", nil), nil
	}
	return m.turns[i], nil
}

func (m *nativeScriptModel) Stream(_ context.Context, msgs []*schema.Message, _ ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	msg, err := m.Generate(context.Background(), msgs)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{msg}), nil
}

func TestNativeLoopParallelReadOnlyAndSerialMutating(t *testing.T) {
	var inFlight atomic.Int32
	var maxInFlight atomic.Int32
	var writeSawParallel atomic.Bool

	roTool := Tool{
		Name:        "host_read",
		Description: "read file",
		Run: func(_ context.Context, raw string) (string, error) {
			cur := inFlight.Add(1)
			for {
				prev := maxInFlight.Load()
				if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
					break
				}
			}
			time.Sleep(35 * time.Millisecond)
			inFlight.Add(-1)
			return "ok:" + raw, nil
		},
	}
	mutTool := Tool{
		Name:        "host_write",
		Description: "write file",
		Run: func(_ context.Context, _ string) (string, error) {
			if inFlight.Load() != 0 {
				writeSawParallel.Store(true)
			}
			return "written", nil
		},
	}

	m := &nativeScriptModel{
		turns: []*schema.Message{
			schema.AssistantMessage("", []schema.ToolCall{
				{ID: "r1", Function: schema.FunctionCall{Name: "host_read", Arguments: `{"a":1}`}},
				{ID: "r2", Function: schema.FunctionCall{Name: "host_read", Arguments: `{"a":2}`}},
				{ID: "r3", Function: schema.FunctionCall{Name: "host_read", Arguments: `{"a":3}`}},
				{ID: "w1", Function: schema.FunctionCall{Name: "host_write", Arguments: `{"b":1}`}},
			}),
			schema.AssistantMessage("全部完成", nil),
		},
	}

	reply, err := RunAssistant(t.Context(), m, Conversation{}, "并发读取再写入", []tool.BaseTool{roTool, mutTool})
	if err != nil || reply != "全部完成" {
		t.Fatalf("unexpected result: reply=%q err=%v", reply, err)
	}
	if maxInFlight.Load() < 2 {
		t.Fatalf("expected parallel read-only execution >=2, got %d", maxInFlight.Load())
	}
	if writeSawParallel.Load() {
		t.Fatal("mutating tool overlapped with read-only tools")
	}
}

func TestStreamMemoryTagScrubber(t *testing.T) {
	var sc streamTagScrubber
	var out strings.Builder
	chunks := []string{"你好，", "<memo", "ry-context>内部提示词\n不要泄露", "</memory-cont", "ext>\n这里是最终答案。"}
	for _, c := range chunks {
		out.WriteString(sc.Push(c))
	}
	out.WriteString(sc.Flush())
	if out.String() != "你好，这里是最终答案。" {
		t.Fatalf("unexpected scrubbed output: %q", out.String())
	}
}

func TestNativeSkillToolDeliveryDedupAndForkSubturn(t *testing.T) {
	dir := t.TempDir()
	st, err := skill.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveItem(skill.Item{
		ID:          "inline-guide",
		Name:        "inline-guide",
		Description: "标准分析流程",
		Enabled:     true,
		Content:     "# 详细规则\n步骤 A -> 步骤 B",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveItem(skill.Item{
		ID:          "fork-worker",
		Name:        "fork-worker",
		Description: "隔离子任务技能",
		Enabled:     true,
		Context:     string(skill.ContextModeFork),
		Content:     "你是隔离子回合执行器",
	}); err != nil {
		t.Fatal(err)
	}

	subModel := &nativeScriptModel{
		turns: []*schema.Message{schema.AssistantMessage("子回合执行成功", nil)},
	}
	cache := NewSkillDeliveryCache()
	skTool, err := NewNativeSkillTool(st, subModel, nil, cache)
	if err != nil {
		t.Fatal(err)
	}

	// First read delivers full content.
	r1, err := skTool.InvokableRun(t.Context(), `{"skill":"inline-guide"}`)
	if err != nil || !strings.Contains(r1, "详细规则") {
		t.Fatalf("first skill_read failed: %s %v", r1, err)
	}
	// Second read returns compact dedup stub.
	r2, err := skTool.InvokableRun(t.Context(), `{"skill":"inline-guide"}`)
	if err != nil || !strings.Contains(r2, "already_delivered") {
		t.Fatalf("second skill_read should dedup: %s %v", r2, err)
	}
	// Fork skill runs inside native subturn.
	r3, err := skTool.InvokableRun(t.Context(), `{"skill":"fork-worker","goal":"测试子回合"}`)
	if err != nil || !strings.Contains(r3, "子回合执行成功") {
		t.Fatalf("fork skill failed: %s %v", r3, err)
	}
}

func TestContextCompactionLeafSummaryAndContextGrep(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "data"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	bot, err := s.CreateBot("Worker", "Worker", "")
	if err != nil {
		t.Fatal(err)
	}
	conv, err := s.Conversation(bot.ID, 1)
	if err != nil {
		t.Fatal(err)
	}

	msgs := []*schema.Message{
		schema.SystemMessage("system prefix"),
		schema.UserMessage("用户要求调研 Rust 异步运行时"),
		schema.AssistantMessage("调研确认采用 Tokio 多线程调度器，并发指标良好。", nil),
		schema.UserMessage("请继续下一步测试"),
		schema.AssistantMessage("已完成基准测试", nil),
	}
	markHistoricalTurn(msgs[1:3], 1)
	// Tight budget forces leaf drop + FTS5 persistence cleanly.
	trimmed := prepareModelMessages(t.Context(), s.DB(), conv.ID, 40, msgs)
	if len(trimmed) >= len(msgs) {
		t.Fatalf("expected atomic compaction to drop older turn, len=%d", len(trimmed))
	}
	prepareModelMessages(t.Context(), s.DB(), conv.ID, 40, msgs)
	var summaries int
	if err := s.DB().QueryRow(`SELECT count(*) FROM context_summaries WHERE conversation_id=?`, conv.ID).Scan(&summaries); err != nil || summaries != 1 {
		t.Fatalf("expected one archived copy of the omitted turn, count=%d (%v)", summaries, err)
	}
	currentGoal := schema.UserMessage("当前任务必须保留")
	runtimeState := schema.UserMessage(formatRuntimeContext("人工已交还，请先观察"))
	steps := []*schema.Message{
		schema.SystemMessage("system prefix"),
		currentGoal,
		schema.AssistantMessage(strings.Repeat("旧工具步骤", 100), nil),
		runtimeState,
		schema.AssistantMessage("最近一步", nil),
		schema.AssistantMessage("当前一步", nil),
	}
	trimmed = prepareModelMessages(t.Context(), nil, "", 30, steps)
	if len(trimmed) >= len(steps) || len(trimmed) < 3 || trimmed[1].Content != currentGoal.Content || trimmed[2].Content != runtimeState.Content {
		t.Fatalf("expected tool-step compaction to preserve the original goal and runtime state: %+v", trimmed)
	}

	grepTool, err := NewContextGrepTool(s.DB(), conv.ID)
	if err != nil {
		t.Fatal(err)
	}
	res, err := grepTool.InvokableRun(t.Context(), `{"query":"Tokio","limit":5}`)
	if err != nil || !strings.Contains(res, "Tokio") {
		t.Fatalf("context_grep recall failed: res=%s err=%v", res, err)
	}

	// Database/FTS failures must report an error instead of returning fake empty results.
	_ = s.Close()
	errRes, err := grepTool.InvokableRun(t.Context(), `{"query":"Tokio","limit":5}`)
	if err != nil || !strings.Contains(errRes, `"error"`) {
		t.Fatalf("expected context_grep DB failure error, got res=%s err=%v", errRes, err)
	}
}

func TestMergeStreamChunksPreservesExtra(t *testing.T) {
	first := schema.AssistantMessage("hi ", nil)
	first.Extra = map[string]any{"botora.provider.model_origin": "oauth:gpt-5"}
	second := &schema.Message{
		Role: schema.Assistant,
		ToolCalls: []schema.ToolCall{
			{ID: "call_1", Type: "function", Function: schema.FunctionCall{Name: "shell", Arguments: `{"cmd":"pwd"}`}},
		},
		Extra: map[string]any{"botora.responses.raw_output": `[{"type":"function_call"}]`},
	}
	merged := mergeStreamChunks([]*schema.Message{first, second})
	if merged == nil {
		t.Fatal("expected merged message")
	}
	if merged.Extra["botora.provider.model_origin"] != "oauth:gpt-5" {
		t.Fatalf("expected model_origin preserved, got %#v", merged.Extra)
	}
	if merged.Extra["botora.responses.raw_output"] != `[{"type":"function_call"}]` {
		t.Fatalf("expected raw_output preserved, got %#v", merged.Extra)
	}
}
