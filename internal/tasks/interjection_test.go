package tasks

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

type interjectionModel struct{ seen chan string }

type overlappingInterjectionModel struct {
	started chan struct{}
	release chan struct{}
	second  chan []*schema.Message
}

func (m *overlappingInterjectionModel) WithTools(_ []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return m, nil
}
func (m *overlappingInterjectionModel) Generate(ctx context.Context, msgs []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	if lastInterjectionUserMessage(msgs) == "那换成蓝色" {
		m.second <- msgs
		return schema.AssistantMessage("好，改成蓝色", nil), nil
	}
	select {
	case m.started <- struct{}{}:
	default:
	}
	select {
	case <-m.release:
		return schema.AssistantMessage("收到第一个要求", nil), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
func (m *overlappingInterjectionModel) Stream(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	out, err := m.Generate(ctx, msgs, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{out}), nil
}

func TestOverlappingInterjectionsIncludeEarlierUserMessage(t *testing.T) {
	a := newTestAssistant(t)
	m := &overlappingInterjectionModel{started: make(chan struct{}, 1), release: make(chan struct{}), second: make(chan []*schema.Message, 1)}
	a.s.ctx = t.Context()
	a.s.active = map[string]*run{a.r.t.ID: a.r}
	a.r.opt.ProductionModel = m
	a.r.workspaceWeb = true
	parent, err := a.s.db.Transition(a.r.t.ID, a.r.t.Version, "manual", "人工控制")
	if err != nil {
		t.Fatal(err)
	}
	a.r.t = parent
	defer func() { close(m.release); a.s.wg.Wait() }()
	first, err := a.s.SubmitMessage("b1", "overlap-first", "请把标题改成红色", true, "")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-m.started:
	case <-time.After(5 * time.Second):
		t.Fatal("first reply did not start")
	}
	if _, err = a.s.SubmitMessage("b1", "overlap-second", "那换成蓝色", true, ""); err != nil {
		t.Fatal(err)
	}
	select {
	case msgs := <-m.second:
		found := false
		for _, msg := range msgs {
			if msg.Role == schema.User && msg.Content == "请把标题改成红色" {
				found = true
			}
			if msg.Content == "收到第一个要求" {
				t.Fatal("unfinished reply included")
			}
		}
		if !found || lastInterjectionUserMessage(msgs) != "那换成蓝色" {
			t.Fatalf("missing ordered user context: %+v", msgs)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("second reply did not start")
	}
	current, err := a.s.db.Task(first.ID)
	if err != nil || current.State != "running" {
		t.Fatalf("first reply not pending: %+v %v", current, err)
	}
	t.Log("second interjection received earlier pending user message as a user turn, without an invented assistant reply")
}

func TestCancelInterjectionKeepsParentRunning(t *testing.T) {
	a := newTestAssistant(t)
	m := &overlappingInterjectionModel{started: make(chan struct{}, 1), release: make(chan struct{})}
	a.s.ctx = t.Context()
	a.s.active = map[string]*run{a.r.t.ID: a.r}
	a.r.opt.ProductionModel = m
	defer func() { close(m.release); a.s.wg.Wait() }()
	interjection, err := a.s.SubmitMessage("b1", "cancel-interjection", "暂时补充", true, "")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-m.started:
	case <-time.After(5 * time.Second):
		t.Fatal("interjection model did not start")
	}
	if a.s.Usage().ActiveTasks != 2 {
		t.Fatal("interjection was not counted as active")
	}
	cancelled, err := a.s.Cancel(interjection.ID, interjection.Version)
	if err != nil || cancelled.State != "cancelled" {
		t.Fatal(cancelled, err)
	}
	a.s.wg.Wait()
	parent, err := a.s.db.Task(a.r.t.ID)
	if err != nil || parent.State != "running" || a.s.Usage().ActiveTasks != 1 {
		t.Fatal(parent, err)
	}
}

func lastInterjectionUserMessage(msgs []*schema.Message) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == schema.User {
			return msgs[i].Content
		}
	}
	return ""
}

func TestWorkspaceHelpMessageResumesOnlyWithoutHumanControl(t *testing.T) {
	for _, tc := range []struct {
		name, state string
		claimed     bool
		resume      bool
	}{
		{"waiting_without_takeover", "waiting_user", false, true},
		{"takeover_entering_gate", "waiting_user", true, false},
		{"manual_connected", "manual", true, false},
		{"manual_disconnected", "manual", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newTestAssistant(t)
			m := &interjectionModel{seen: make(chan string, 1)}
			a.s.ctx = t.Context()
			a.s.active = map[string]*run{a.r.t.ID: a.r}
			a.r.opt.ProductionModel = m
			a.r.workspaceWeb = true
			a.r.wake = make(chan struct{}, 1)
			parent, err := a.s.db.Transition(a.r.t.ID, a.r.t.Version, tc.state, "等待帮助")
			if err != nil {
				t.Fatal(err)
			}
			a.r.t = parent
			if tc.claimed {
				a.s.lease = &lease{r: a.r}
			}
			step, cancel := context.WithCancel(t.Context())
			defer cancel()
			a.r.stepCancel = cancel
			turn, err := a.s.SubmitMessage("b1", "help-message", "我没有接管浏览器，请使用已有信息继续", true, "")
			if err != nil {
				t.Fatal(err)
			}
			a.s.wg.Wait()
			current, err := a.s.db.Task(parent.ID)
			if err != nil {
				t.Fatal(err)
			}
			seen := <-m.seen
			wantGen := uint64(1)
			if tc.resume {
				wantGen = 2
				if current.State != "running" || current.Version != parent.Version+1 || a.r.gen != 2 || step.Err() == nil || len(a.r.wake) != 1 {
					t.Fatalf("waiting task did not resume: %+v generation=%d", current, a.r.gen)
				}
				if !strings.Contains(seen, "浏览器控制权属于 Bot") || strings.Contains(seen, "须等待交还") {
					t.Fatal("incorrect ownership context:", seen)
				}
			} else if current.State != parent.State || current.Version != parent.Version || a.r.gen != 1 || step.Err() != nil || len(a.r.wake) != 0 {
				t.Fatalf("human control was resumed: %+v generation=%d", current, a.r.gen)
			}
			if !tc.resume && !strings.Contains(seen, "Bot 的网页操作须等待交还") {
				t.Fatal("manual ownership missing:", seen)
			}
			again, err := a.s.SubmitMessage("b1", "help-message", turn.Goal, true, "")
			if err != nil || again.ID != turn.ID || a.r.gen != wantGen {
				t.Fatal("retry changed generation", again, err)
			}
		})
	}
}

func TestInterjectionRuntimeUsesCurrentOwnership(t *testing.T) {
	a := newTestAssistant(t)
	a.s.active = map[string]*run{a.r.t.ID: a.r}
	a.r.t.State = "waiting_user"
	before := a.s.interjectionRuntime("b1", a.r.t.ID, a.r.t.Goal)
	if !strings.Contains(before, "用户尚未接管浏览器，无须交还") || strings.Contains(before, "须等待交还") {
		t.Fatal(before)
	}
	a.r.t.State = "manual"
	if got := a.s.interjectionRuntime("b1", a.r.t.ID, a.r.t.Goal); !strings.Contains(got, "Bot 的网页操作须等待交还") {
		t.Fatal(got)
	}
	a.r.t.State = "running"
	if got := a.s.interjectionRuntime("b1", a.r.t.ID, a.r.t.Goal); !strings.Contains(got, "浏览器控制权属于 Bot") || strings.Contains(got, "须等待交还") {
		t.Fatal(got)
	}
	a.r.t.State = "succeeded"
	if got := a.s.interjectionRuntime("b1", a.r.t.ID, a.r.t.Goal); !strings.Contains(got, "原任务当前已停止执行") {
		t.Fatal(got)
	}
	a.s.idleControl = a.r
	if got := a.s.interjectionRuntime("b2", "", ""); strings.Contains(got, "空闲浏览器仍处于人工控制状态") {
		t.Fatal("another Bot's control was attributed to this reply:", got)
	}
}

func TestWaitingWorkspaceChatContinuesWithSupplement(t *testing.T) {
	a := newTestAssistant(t)
	m := &interruptedChatModel{started: make(chan struct{}, 1), continued: make(chan string, 1)}
	a.s.ctx = t.Context()
	a.s.active = map[string]*run{a.r.t.ID: a.r}
	a.r.opt.ProductionModel = m
	a.r.workspaceWeb = true
	a.r.wake = make(chan struct{}, 1)
	a.r.ctx, a.r.cancel = context.WithCancel(t.Context())
	defer a.r.cancel()
	parent, err := a.s.db.Transition(a.r.t.ID, a.r.t.Version, "waiting_user", "等待补充信息")
	if err != nil {
		t.Fatal(err)
	}
	a.r.t = parent
	done := make(chan struct{})
	go func() { defer close(done); a.s.chat(a.r, parent) }()
	if _, err := a.s.SubmitMessage("b1", "waiting-supplement", "我没有接管，请使用已提供的信息继续", true, ""); err != nil {
		t.Fatal(err)
	}
	select {
	case text := <-m.continued:
		if !strings.Contains(text, "当前浏览器控制权属于 Bot") || !strings.Contains(text, "我没有接管，请使用已提供的信息继续") || strings.Contains(text, "人工已在本任务中交还同一浏览器") {
			t.Fatal("resume lost supplementary message or invented a handback:", text)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("waiting task did not continue")
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("resumed task did not finish")
	}
	a.s.wg.Wait()
	current, err := a.s.db.Task(parent.ID)
	if err != nil || current.State != "succeeded" {
		t.Fatal(current, err)
	}
	if a.r.workspaceHandbacks != 0 {
		t.Fatal("supplement invented a human handback")
	}
}

func (m *interjectionModel) WithTools(_ []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return m, nil
}

type interruptedChatModel struct {
	started   chan struct{}
	continued chan string
}

func (m *interruptedChatModel) WithTools(_ []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return m, nil
}
func (m *interruptedChatModel) Generate(ctx context.Context, msgs []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	var all strings.Builder
	for _, msg := range msgs {
		all.WriteString(msg.Content)
		all.WriteByte('\n')
	}
	text := all.String()
	if strings.Contains(text, "当前插话回复没有工具") {
		return schema.AssistantMessage("收到插话", nil), nil
	}
	if strings.Contains(text, "执行期间用户补充了以下消息") {
		m.continued <- text
		return schema.AssistantMessage("已根据新要求继续", nil), nil
	}
	select {
	case m.started <- struct{}{}:
	default:
	}
	<-ctx.Done()
	return nil, ctx.Err()
}
func (m *interruptedChatModel) Stream(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	out, err := m.Generate(ctx, msgs, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{out}), nil
}
func (m *interjectionModel) Generate(_ context.Context, msgs []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	var all strings.Builder
	for _, msg := range msgs {
		all.WriteString(msg.Content)
		all.WriteByte('\n')
	}
	m.seen <- all.String()
	return schema.AssistantMessage("收到，交还后继续", nil), nil
}
func (m *interjectionModel) Stream(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	out, err := m.Generate(ctx, msgs, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{out}), nil
}

func TestInterjectionWhileBrowserManuallyControlled(t *testing.T) {
	a := newTestAssistant(t)
	m := &interjectionModel{seen: make(chan string, 1)}
	a.s.ctx = t.Context()
	a.s.active = map[string]*run{a.r.t.ID: a.r}
	a.r.opt.ProductionModel = m
	a.r.workspaceWeb = true
	parent, err := a.s.db.Transition(a.r.t.ID, a.r.t.Version, "manual", "人工控制")
	if err != nil {
		t.Fatal(err)
	}
	a.r.t = parent
	turn, err := a.s.SubmitMessage("b1", "interjection-1", "之后打开第二页", true, "")
	if err != nil || turn.State != "running" {
		t.Fatal(turn, err)
	}
	select {
	case seen := <-m.seen:
		if !strings.Contains(seen, "原始目标") || !strings.Contains(seen, "之后打开第二页") {
			t.Fatal(seen)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no reply")
	}
	a.s.wg.Wait()
	finished, err := a.s.db.Task(turn.ID)
	if err != nil || finished.State != "succeeded" {
		t.Fatal(finished, err)
	}
	prompts, err := a.s.db.InterjectionPrompts(parent.ID)
	if err != nil || len(prompts) != 1 || prompts[0] != "之后打开第二页" {
		t.Fatal(prompts, err)
	}
	again, err := a.s.SubmitMessage("b1", "interjection-1", "之后打开第二页", true, "")
	if err != nil || again.ID != turn.ID {
		t.Fatal(again, err)
	}
	unchanged, err := a.s.db.Task(parent.ID)
	if err != nil || unchanged.State != "manual" || unchanged.Version != parent.Version {
		t.Fatal(unchanged, err)
	}
}

func TestInterjectionInterruptsRunningGeneration(t *testing.T) {
	a := newTestAssistant(t)
	m := &interjectionModel{seen: make(chan string, 1)}
	a.s.ctx = t.Context()
	a.s.active = map[string]*run{a.r.t.ID: a.r}
	a.r.opt.ProductionModel = m
	a.r.wake = make(chan struct{}, 1)
	step, cancel := context.WithCancel(t.Context())
	a.r.stepCancel = cancel
	turn, err := a.s.SubmitMessage("b1", "running-interjection", "改用第二个结果", true, "")
	if err != nil || turn.State != "running" {
		t.Fatal(turn, err)
	}
	if step.Err() == nil || a.r.gen != 2 {
		t.Fatal("old generation not cancelled and fenced")
	}
	a.s.wg.Wait()
	finished, err := a.s.db.Task(turn.ID)
	if err != nil || finished.State != "succeeded" {
		t.Fatal(finished, err)
	}
	prompts, err := a.s.db.InterjectionPrompts(a.r.t.ID)
	if err != nil || len(prompts) != 1 || prompts[0] != "改用第二个结果" {
		t.Fatal(prompts, err)
	}
	parent, err := a.s.db.Task(a.r.t.ID)
	if err != nil || parent.State != "running" {
		t.Fatal(parent, err)
	}
}

func TestIdleManualControlAllowsChatWithoutBrowserActions(t *testing.T) {
	a := newTestAssistant(t)
	m := &interjectionModel{seen: make(chan string, 1)}
	a.s.ctx = t.Context()
	a.s.active = map[string]*run{}
	a.s.idleControl = &run{t: a.r.t, workspaceWeb: true, opt: &Options{ProductionModel: m}}
	turn, err := a.s.SubmitMessage("b1", "idle-interjection", "现在能操作吗", true, "")
	if err != nil || turn.State != "running" {
		t.Fatal(turn, err)
	}
	a.s.wg.Wait()
	select {
	case seen := <-m.seen:
		if !strings.Contains(seen, "没有浏览器工具") {
			t.Fatal(seen)
		}
	default:
		t.Fatal("no response")
	}
	finished, err := a.s.db.Task(turn.ID)
	if err != nil || finished.State != "succeeded" {
		t.Fatal(finished, err)
	}
}

func TestRunningChatContinuesWithInterjection(t *testing.T) {
	a := newTestAssistant(t)
	m := &interruptedChatModel{started: make(chan struct{}, 1), continued: make(chan string, 1)}
	a.s.ctx = t.Context()
	a.s.active = map[string]*run{a.r.t.ID: a.r}
	a.r.opt.ProductionModel = m
	a.r.ctx, a.r.cancel = context.WithCancel(t.Context())
	defer a.r.cancel()
	a.r.wake = make(chan struct{}, 1)
	done := make(chan struct{})
	go func() { defer close(done); a.s.chat(a.r, a.r.t) }()
	select {
	case <-m.started:
	case <-time.After(5 * time.Second):
		t.Fatal("initial generation did not start")
	}
	turn, err := a.s.SubmitMessage("b1", "live-followup", "改用第二个结果", true, "")
	if err != nil || turn.State != "running" {
		t.Fatal(turn, err)
	}
	select {
	case text := <-m.continued:
		if !strings.Contains(text, "改用第二个结果") {
			t.Fatal(text)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("parent did not resume with interjection")
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("parent did not finish")
	}
	a.s.wg.Wait()
	parent, err := a.s.db.Task(a.r.t.ID)
	if err != nil || parent.State != "succeeded" {
		t.Fatal(parent, err)
	}
}

func TestWorkspaceInterjectionDoesNotInventHandback(t *testing.T) {
	for _, priorHandbacks := range []int{0, 2} {
		t.Run(fmt.Sprintf("prior_%d", priorHandbacks), func(t *testing.T) {
			a := newTestAssistant(t)
			m := &interruptedChatModel{started: make(chan struct{}, 1), continued: make(chan string, 1)}
			a.s.ctx = t.Context()
			a.s.active = map[string]*run{a.r.t.ID: a.r}
			a.r.opt.ProductionModel = m
			a.r.workspaceWeb = true
			a.r.workspaceHandbacks = priorHandbacks
			a.r.ctx, a.r.cancel = context.WithCancel(t.Context())
			defer a.r.cancel()
			a.r.wake = make(chan struct{}, 1)
			done := make(chan struct{})
			go func() { defer close(done); a.s.chat(a.r, a.r.t) }()
			select {
			case <-m.started:
			case <-time.After(5 * time.Second):
				t.Fatal("initial model did not start")
			}
			if _, err := a.s.SubmitMessage("b1", "workspace-interjection", "请核对当前状态", true, ""); err != nil {
				t.Fatal(err)
			}
			select {
			case text := <-m.continued:
				if !strings.Contains(text, "这不表示发生了人工接管或交还") || strings.Contains(text, "人工已在本任务中交还同一浏览器") {
					t.Fatal("incorrect restart context:", text)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("model did not continue")
			}
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("task did not finish")
			}
			a.s.wg.Wait()
		})
	}
}
