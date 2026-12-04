package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"botora/internal/host"
	"botora/internal/store"
	"botora/internal/teststore"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

type delegateTestModel struct {
	tools map[string]bool
}

func (m delegateTestModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	m.tools = make(map[string]bool)
	for _, info := range tools {
		m.tools[info.Name] = true
	}
	return m, nil
}

func (m delegateTestModel) Stream(ctx context.Context, messages []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	reply, err := m.Generate(ctx, messages, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{reply}), nil
}

func (m delegateTestModel) Generate(_ context.Context, messages []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	if tools := model.GetCommonOptions(&model.Options{}, opts...).Tools; len(tools) > 0 {
		m.tools = make(map[string]bool)
		for _, info := range tools {
			m.tools[info.Name] = true
		}
	}
	var delegated bool
	var approved bool
	var result string
	for _, msg := range messages {
		delegated = delegated || (msg.Role == schema.User && strings.Contains(msg.Content, "的委派任务"))
		approved = approved || (msg.Role == schema.User && strings.Contains(msg.Content, "<runtime>") && strings.Contains(msg.Content, "用户已批准"))
		if msg.Role == schema.Tool {
			result = msg.Content
		}
	}
	call := func(id, name, args string) *schema.Message {
		return schema.AssistantMessage("", []schema.ToolCall{{
			ID: id, Type: "function", Function: schema.FunctionCall{Name: name, Arguments: args},
		}})
	}
	if delegated {
		if !m.tools["host_write"] || !m.tools["request_user_input"] {
			return nil, errors.New("delegate did not get the target Bot's configured tools")
		}
		if result == "" {
			return call("delegate-file", "host_write", `{"path":"report.txt","mode":"create_only","content":"子任务的报告"}`), nil
		}
		if strings.Contains(result, `"error"`) {
			return nil, errors.New(result)
		}
		return schema.AssistantMessage("子任务已交付", nil), nil
	}
	if m.tools["host_write"] || !m.tools["delegate_to_bot"] {
		return nil, errors.New("delegation unexpectedly modified the parent permission")
	}
	if strings.Contains(result, `"task_id"`) {
		return schema.AssistantMessage("已提交经批准的委派任务。", nil), nil
	}
	const args = `{"bot_id":"b2","goal":"在工作区创建报告"}`
	if approved {
		return call("delegate-approved", "delegate_to_bot", args), nil
	}
	if result != "" {
		return schema.AssistantMessage("等待确认", nil), nil
	}
	return call("delegate-request", "delegate_to_bot", args), nil
}

func TestDelegationWaitsForApprovalAndUsesTargetBotTools(t *testing.T) {
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	second, err := db.CreateBot("worker", "撰稿助手", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpdateBotHostControl("b1", store.HostControlOff); err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpdateBotHostControl(second.ID, store.HostControlFull); err != nil {
		t.Fatal(err)
	}
	resources := NewResources(func(context.Context) host.Resources {
		return resourceSample(0.25, 0, 800)
	})
	svc := New(t.Context(), db, nil, Options{ProductionModel: delegateTestModel{}, Resources: resources})
	defer svc.Close()
	parent, err := svc.SubmitMessage("b1", "", "delegation", "把写报告委派给撰稿助手", nil, nil, true, "")
	if err != nil {
		t.Fatal(err)
	}
	waiting := waitAssistantState(t, db, parent.ID, "waiting_user")
	if waiting.PendingInput == nil || !strings.Contains(waiting.PendingInput.Description, "在工作区创建报告") {
		t.Fatalf("missing exact delegated goal: %+v", waiting.PendingInput)
	}
	if _, err := db.ExistingDelegation(parent.ID, second.ID, "在工作区创建报告"); err == nil {
		t.Fatal("delegated task was created before approval")
	}
	if _, err := svc.SubmitTaskInput(parent.ID, waiting.Version, store.UserInputSubmission{
		PromptID: waiting.PendingInput.PromptID, SelectedOptions: []string{"approve"},
	}); err != nil {
		t.Fatal(err)
	}
	waitAssistantState(t, db, parent.ID, "succeeded")
	child, err := db.ExistingDelegation(parent.ID, second.ID, "在工作区创建报告")
	if err != nil {
		t.Fatal(err)
	}
	waitAssistantState(t, db, child, "succeeded")
	file, err := db.DownloadWorkspaceFile(second.ID, "report.txt")
	if err != nil || string(file) != "子任务的报告" {
		t.Fatalf("target Bot did not create its file: %q %v", file, err)
	}
	exchanges, err := db.BotExchanges(parent.ID)
	if err != nil || len(exchanges) != 1 || exchanges[0].ChildTaskID != child || exchanges[0].Reply != "子任务已交付" {
		t.Fatalf("parent did not receive the task result: %+v %v", exchanges, err)
	}
}

type parallelFanoutTestModel struct {
	targetArg string
	arrived   *atomic.Int32
}

func (m parallelFanoutTestModel) WithTools(_ []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return m, nil
}

func (m parallelFanoutTestModel) Stream(ctx context.Context, messages []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	reply, err := m.Generate(ctx, messages, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{reply}), nil
}

func (m parallelFanoutTestModel) Generate(ctx context.Context, messages []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	var allText, toolResult string
	for _, msg := range messages {
		allText += msg.Content + "\n"
		if msg.Role == schema.Tool {
			toolResult = msg.Content
		}
	}
	if strings.Contains(allText, "同事 Bot") {
		if strings.Contains(allText, "分析系统边界") {
			// Exercise a multi-step tool call inside the parallel sub-bot to ensure
			// nested runs do not deadlock parent LiveOutput/gate locks.
			if toolResult == "" {
				m.arrived.Add(1)
				return schema.AssistantMessage("", []schema.ToolCall{{
					ID: "sub-list", Type: "function", Function: schema.FunctionCall{Name: "list_workspace_files", Arguments: `{"path":""}`},
				}}), nil
			}
			deadline := time.Now().Add(800 * time.Millisecond)
			for m.arrived.Load() < 2 && time.Now().Before(deadline) {
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(5 * time.Millisecond):
				}
			}
			if m.arrived.Load() < 2 {
				return nil, errors.New("expected concurrent collaborator execution")
			}
			return schema.AssistantMessage("架构结论：建议分层解耦", nil), nil
		}
		m.arrived.Add(1)
		deadline := time.Now().Add(800 * time.Millisecond)
		for m.arrived.Load() < 2 && time.Now().Before(deadline) {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(5 * time.Millisecond):
			}
		}
		if m.arrived.Load() < 2 {
			return nil, errors.New("expected concurrent collaborator execution")
		}
		return schema.AssistantMessage("性能结论：内存占用稳定", nil), nil
	}
	if toolResult != "" {
		return schema.AssistantMessage("汇总答复："+toolResult, nil), nil
	}
	raw, _ := json.Marshal(map[string]string{
		"bot_id":  m.targetArg,
		"message": "评估当前架构与内存",
	})
	return schema.AssistantMessage("", []schema.ToolCall{{
		ID: "fanout-1", Type: "function", Function: schema.FunctionCall{Name: "ask_other_bot", Arguments: string(raw)},
	}}), nil
}

func TestParallelAskOtherBotFanout(t *testing.T) {
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	b2, err := db.CreateBot("arch", "架构专家", "分析系统边界")
	if err != nil {
		t.Fatal(err)
	}
	b3, err := db.CreateBot("perf", "性能专家", "分析 2C2G 开销")
	if err != nil {
		t.Fatal(err)
	}
	var arrived atomic.Int32
	svc := New(t.Context(), db, nil, Options{
		ProductionModel: parallelFanoutTestModel{
			targetArg: b2.ID + "," + b3.ID,
			arrived:   &arrived,
		},
	})
	defer svc.Close()

	task, err := svc.SubmitMessage("b1", "", "fanout", "请协同两位专家一起评估", nil, nil, true, "")
	if err != nil {
		t.Fatal(err)
	}
	waitAssistantState(t, db, task.ID, "succeeded")
	conv, err := db.Conversation("b1", 0)
	if err != nil || len(conv.Turns) == 0 {
		t.Fatalf("missing conversation turn: %v", err)
	}
	reply := conv.Turns[len(conv.Turns)-1].Reply
	if !strings.Contains(reply, "架构结论") || !strings.Contains(reply, "性能结论") {
		t.Fatalf("unexpected synthesized reply: %q", reply)
	}
	exchanges, err := db.BotExchanges(task.ID)
	if err != nil || len(exchanges) != 2 {
		t.Fatalf("expected 2 parallel exchanges, got %+v err=%v", exchanges, err)
	}
}

type fanoutLimitModel struct {
	gateObserved *atomic.Bool
	rGate        *sync.Mutex
}

func (m fanoutLimitModel) WithTools([]*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return m, nil
}

func (m fanoutLimitModel) Stream(ctx context.Context, messages []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	msg, err := m.Generate(ctx, messages, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{msg}), nil
}

func (m fanoutLimitModel) Generate(_ context.Context, _ []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	if m.rGate != nil && m.gateObserved != nil {
		if m.rGate.TryLock() {
			m.gateObserved.Store(true)
			m.rGate.Unlock()
		}
	}
	return schema.AssistantMessage("专家答复", nil), nil
}

func TestAskOtherBotUpgradedLimitsSharedBudgetAndGateRelease(t *testing.T) {
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	var botIDs []string
	for i := 0; i < 9; i++ {
		b, cerr := db.CreateBot(fmt.Sprintf("exp-%d", i), fmt.Sprintf("专家%d", i), "领域分析")
		if cerr != nil {
			t.Fatal(cerr)
		}
		botIDs = append(botIDs, b.ID)
	}

	// Seed and claim parent task before starting svc so dispatch() does not race with db.Claim.
	parentTask, err := db.SubmitMessage("b1", "owner", "collab-parent", "协同测试", nil, nil, true, "")
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := db.Claim(t.Context(), "b1")
	if err != nil || claimed.ID != parentTask.ID {
		t.Fatalf("claim failed: %v", err)
	}

	svc := New(t.Context(), db, nil, Options{ProductionModel: fanoutLimitModel{}})
	defer svc.Close()

	var gateUnlocked atomic.Bool
	r := &run{t: claimed, ctx: t.Context()}
	r.opt = &Options{ProductionModel: fanoutLimitModel{gateObserved: &gateUnlocked, rGate: &r.gate}}
	a := &assistantRun{
		s:             svc,
		r:             r,
		runID:         claimed.RunID,
		botChain:      []string{"b1"},
		consultBudget: new(atomic.Int32),
	}

	// 1. 9 parallel targets must fail; 8 parallel targets must succeed without holding r.gate.
	if _, err := a.askOtherBot(t.Context(), map[string]string{
		"bot_id":  strings.Join(botIDs, ","),
		"message": "超出上限测试",
	}); err == nil || !strings.Contains(err.Error(), "8") {
		t.Fatalf("expected 9-bot fanout error, got %v", err)
	}
	res8, err := a.askOtherBot(t.Context(), map[string]string{
		"bot_id":  strings.Join(botIDs[:8], ","),
		"message": "8路并行测试",
	})
	if err != nil {
		t.Fatalf("8-bot fanout failed: %v", err)
	}
	if !gateUnlocked.Load() {
		t.Fatal("r.gate remained locked while askOtherBot executed remote consults")
	}
	rawRes, _ := json.Marshal(res8)
	var decoded struct {
		Results []map[string]any `json:"results"`
	}
	if err := json.Unmarshal(rawRes, &decoded); err != nil || len(decoded.Results) != 8 {
		t.Fatalf("expected 8 parallel results, got %s err=%v", rawRes, err)
	}
	ex, err := db.BotExchanges(claimed.ID)
	if err != nil || len(ex) != 8 {
		t.Fatalf("expected 8 recorded exchanges, got %d err=%v", len(ex), err)
	}

	// 2. Depth 5: consultToolsForBot exposes ask_other_bot at nextChain len 4, hides it at len 5.
	toolsD4 := a.consultToolsForBot(t.Context(), store.Bot{ID: botIDs[0]}, []string{"b1", botIDs[0], botIDs[1], botIDs[2]})
	hasAskD4 := false
	for _, tl := range toolsD4 {
		if info, _ := tl.Info(t.Context()); info != nil && info.Name == "ask_other_bot" {
			hasAskD4 = true
		}
	}
	if !hasAskD4 {
		t.Fatal("expected ask_other_bot to remain available at chain length 4 (allows 5th hop)")
	}
	toolsD5 := a.consultToolsForBot(t.Context(), store.Bot{ID: botIDs[0]}, []string{"b1", botIDs[0], botIDs[1], botIDs[2], botIDs[3]})
	for _, tl := range toolsD5 {
		if info, _ := tl.Info(t.Context()); info != nil && info.Name == "ask_other_bot" {
			t.Fatal("ask_other_bot should not be exposed at depth 5")
		}
	}

	// 3. Shared budget 16 across hops: root used 8, sub uses 8 -> 17th must be rejected!
	sub := &assistantRun{
		s:             svc,
		r:             &run{t: store.Task{ID: claimed.ID, BotID: botIDs[0]}, opt: r.opt, ctx: t.Context()},
		botChain:      []string{"b1", botIDs[0]},
		consultBudget: a.consultBudget,
		isSubConsult:  true,
	}
	subTargets := []string{botIDs[1], botIDs[2], botIDs[3], botIDs[4], botIDs[5], botIDs[6], botIDs[7], botIDs[8]}
	if _, err := sub.askOtherBot(t.Context(), map[string]string{
		"bot_id":  strings.Join(subTargets, ","),
		"message": "共享配额耗尽",
	}); err != nil {
		t.Fatalf("sub 8-bot consult within shared 16 budget failed: %v", err)
	}
	if _, err := sub.askOtherBot(t.Context(), map[string]string{
		"bot_id":  botIDs[1],
		"message": "超出全局16次预算",
	}); err == nil || !strings.Contains(err.Error(), "上限") {
		t.Fatalf("expected shared 16-budget exhaustion error, got %v", err)
	}
}
