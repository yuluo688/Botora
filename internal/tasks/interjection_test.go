package tasks

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"botora/internal/store"
	"botora/internal/teststore"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

type interjectionModel struct{ seen chan string }

type toolOnlyStrictModel struct {
	seen        chan string
	toolLessHit atomic.Int32
}

func (m *toolOnlyStrictModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	if len(tools) == 0 {
		m.toolLessHit.Add(1)
	}
	return m, nil
}
func (m *toolOnlyStrictModel) Generate(_ context.Context, msgs []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	var all strings.Builder
	for _, msg := range msgs {
		all.WriteString(msg.Content)
		all.WriteByte('\n')
	}
	if m.seen != nil {
		m.seen <- all.String()
	}
	return schema.AssistantMessage("已按补充消息完成", nil), nil
}
func (m *toolOnlyStrictModel) Stream(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	out, err := m.Generate(ctx, msgs, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{out}), nil
}

func TestOverlappingManualSteersPromoteNewestWithOrderedContext(t *testing.T) {
	a := newTestAssistant(t)
	m := &toolOnlyStrictModel{seen: make(chan string, 1)}
	a.s.ctx = t.Context()
	a.s.active = map[string]*run{a.r.t.ID: a.r}
	a.r.opt.ProductionModel = m
	a.r.workspaceWeb = true
	a.r.wake = make(chan struct{}, 1)
	a.r.ctx, a.r.cancel = context.WithCancel(t.Context())
	defer a.r.cancel()

	parent, err := a.s.db.Transition(a.r.t.ID, a.r.t.Version, "manual", "人工控制")
	if err != nil {
		t.Fatal(err)
	}
	a.r.t = parent
	done := make(chan struct{})
	go func() { defer close(done); a.s.chat(a.r, parent) }()

	first, err := a.s.SubmitMessage("b1", "", "overlap-first", "请把标题改成红色", nil, nil, true, "")
	if err != nil || first.State != "queued" {
		t.Fatalf("first manual steer unexpected: %+v %v", first, err)
	}
	second, err := a.s.SubmitMessage("b1", "", "overlap-second", "那换成蓝色", nil, nil, true, "")
	if err != nil || second.State != "queued" {
		t.Fatalf("second manual steer unexpected: %+v %v", second, err)
	}
	if m.toolLessHit.Load() != 0 {
		t.Fatal("tool-less interjection model was unexpectedly invoked")
	}

	// Simulate handback returning control to the Bot.
	a.s.mu.Lock()
	if err := a.s.change(a.r, "running", "人工已交还"); err != nil {
		a.s.mu.Unlock()
		t.Fatal(err)
	}
	a.r.workspaceHandbacks++
	a.r.gen++
	a.s.mu.Unlock()

	select {
	case seen := <-m.seen:
		idx1 := strings.Index(seen, "- 请把标题改成红色")
		idx2 := strings.Index(seen, "- 那换成蓝色")
		if idx1 < 0 || idx2 < 0 || idx1 > idx2 {
			t.Fatalf("ordered steer prompts missing from resumed model input: %s", seen)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("resumed task did not invoke main model")
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("resumed task did not finish")
	}
	a.s.wg.Wait()
	if m.toolLessHit.Load() != 0 {
		t.Fatal("tool-less interjection model was unexpectedly invoked after handback")
	}
	settledParent, _ := a.s.db.Task(parent.ID)
	settledFirst, _ := a.s.db.Task(first.ID)
	finishedSecond, _ := a.s.db.Task(second.ID)
	if settledParent.State != "succeeded" || settledFirst.State != "succeeded" || finishedSecond.State != "succeeded" {
		t.Fatalf("unexpected states: parent=%s first=%s second=%s", settledParent.State, settledFirst.State, finishedSecond.State)
	}
}

func TestCancelQueuedSteerKeepsParentAndCancelParentCleansSteers(t *testing.T) {
	a := newTestAssistant(t)
	m := &toolOnlyStrictModel{}
	a.s.ctx = t.Context()
	a.s.active = map[string]*run{a.r.t.ID: a.r}
	a.r.opt.ProductionModel = m
	a.r.workspaceWeb = true
	a.r.ctx, a.r.cancel = context.WithCancel(t.Context())
	defer a.r.cancel()

	parent, err := a.s.db.Transition(a.r.t.ID, a.r.t.Version, "manual", "人工控制")
	if err != nil {
		t.Fatal(err)
	}
	a.r.t = parent

	queued1, err := a.s.SubmitMessage("b1", "", "cancel-steer-1", "暂时补充1", nil, nil, true, "")
	if err != nil || queued1.State != "queued" {
		t.Fatal(queued1, err)
	}
	queued2, err := a.s.SubmitMessage("b1", "", "cancel-steer-2", "暂时补充2", nil, nil, true, "")
	if err != nil || queued2.State != "queued" {
		t.Fatal(queued2, err)
	}
	if a.s.Usage().ActiveTasks != 1 {
		t.Fatalf("expected only 1 active task (no parallel tool-less run), got %d", a.s.Usage().ActiveTasks)
	}
	cancelled, err := a.s.Cancel(queued1.ID, queued1.Version)
	if err != nil || cancelled.State != "cancelled" {
		t.Fatal(cancelled, err)
	}
	prompts, err := a.s.db.InterjectionPrompts(parent.ID)
	if err != nil || len(prompts) != 1 || prompts[0] != "暂时补充2" {
		t.Fatalf("cancelled steer not excluded: %v %v", prompts, err)
	}
	curParent, err := a.s.db.Task(parent.ID)
	if err != nil || curParent.State != "manual" {
		t.Fatal(curParent, err)
	}

	if _, err := a.s.Cancel(curParent.ID, curParent.Version); err != nil {
		t.Fatal(err)
	}
	curQueued2, err := a.s.db.Task(queued2.ID)
	if err != nil || curQueued2.State != "cancelled" {
		t.Fatalf("cancelling parent did not cancel remaining queued steer: %+v %v", curQueued2, err)
	}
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
			m := &toolOnlyStrictModel{seen: make(chan string, 1)}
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
			turn, err := a.s.SubmitMessage("b1", "", "help-message", "我没有接管浏览器，请使用已有信息继续", nil, nil, true, "")
			if err != nil {
				t.Fatal(err)
			}
			a.s.wg.Wait()
			if m.toolLessHit.Load() != 0 {
				t.Fatal("tool-less interjection model was unexpectedly invoked")
			}
			currentParent, err := a.s.db.Task(parent.ID)
			if err != nil {
				t.Fatal(err)
			}
			wantGen := uint64(1)
			if tc.resume {
				wantGen = 2
				if currentParent.State != "succeeded" || turn.State != "running" || a.r.t.ID != turn.ID || a.s.active[turn.ID] != a.r || a.r.gen != 2 || step.Err() == nil || len(a.r.wake) != 1 {
					t.Fatalf("waiting task did not adopt steer cleanly: parent=%+v turn=%+v active=%+v gen=%d", currentParent, turn, a.r.t, a.r.gen)
				}
			} else if currentParent.State != parent.State || currentParent.Version != parent.Version || turn.State != "queued" || a.r.t.ID != parent.ID || a.r.gen != 1 || step.Err() != nil || len(a.r.wake) != 0 {
				t.Fatalf("human control was resumed: parent=%+v turn=%+v gen=%d", currentParent, turn, a.r.gen)
			}
			again, err := a.s.SubmitMessage("b1", "", "help-message", turn.Goal, nil, nil, true, "")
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
	if !strings.Contains(before, "无须交还") || strings.Contains(before, "须等待交还") {
		t.Fatal(before)
	}
	a.r.t.State = "manual"
	if got := a.s.interjectionRuntime("b1", a.r.t.ID, a.r.t.Goal); !strings.Contains(got, "网页操作须等待交还") {
		t.Fatal(got)
	}
	a.r.t.State = "running"
	if got := a.s.interjectionRuntime("b1", a.r.t.ID, a.r.t.Goal); !strings.Contains(got, "浏览器控制权属于 Bot") || strings.Contains(got, "须等待交还") {
		t.Fatal(got)
	}
	a.r.t.State = "succeeded"
	if got := a.s.interjectionRuntime("b1", a.r.t.ID, a.r.t.Goal); !strings.Contains(got, "当前任务已停止执行") {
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
	turn, err := a.s.SubmitMessage("b1", "", "waiting-supplement", "我没有接管，请使用已提供的信息继续", nil, nil, true, "")
	if err != nil || turn.State != "running" {
		t.Fatal(turn, err)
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
	if m.toolLessHit.Load() != 0 {
		t.Fatal("tool-less interjection model was unexpectedly invoked")
	}
	settledParent, err := a.s.db.Task(parent.ID)
	if err != nil || settledParent.State != "succeeded" {
		t.Fatal(settledParent, err)
	}
	currentTurn, err := a.s.db.Task(turn.ID)
	if err != nil || currentTurn.State != "succeeded" {
		t.Fatal(currentTurn, err)
	}
	if a.r.workspaceHandbacks != 0 {
		t.Fatal("supplement invented a human handback")
	}
}

func (m *interjectionModel) WithTools(_ []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return m, nil
}

type interruptedChatModel struct {
	started     chan struct{}
	continued   chan string
	toolLessHit atomic.Int32
}

func (m *interruptedChatModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	if len(tools) == 0 {
		m.toolLessHit.Add(1)
	}
	return m, nil
}
func (m *interruptedChatModel) Generate(ctx context.Context, msgs []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	var all strings.Builder
	for _, msg := range msgs {
		all.WriteString(msg.Content)
		all.WriteByte('\n')
	}
	text := all.String()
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
	m := &toolOnlyStrictModel{}
	a.s.ctx = t.Context()
	a.s.active = map[string]*run{a.r.t.ID: a.r}
	a.r.opt.ProductionModel = m
	a.r.workspaceWeb = true
	parent, err := a.s.db.Transition(a.r.t.ID, a.r.t.Version, "manual", "人工控制")
	if err != nil {
		t.Fatal(err)
	}
	a.r.t = parent
	turn, err := a.s.SubmitMessage("b1", "", "interjection-1", "之后打开第二页", nil, nil, true, "")
	if err != nil || turn.State != "queued" {
		t.Fatal(turn, err)
	}
	a.s.wg.Wait()
	if m.toolLessHit.Load() != 0 {
		t.Fatal("tool-less interjection model was unexpectedly invoked")
	}
	prompts, err := a.s.db.InterjectionPrompts(parent.ID)
	if err != nil || len(prompts) != 1 || prompts[0] != "之后打开第二页" {
		t.Fatal(prompts, err)
	}
	again, err := a.s.SubmitMessage("b1", "", "interjection-1", "之后打开第二页", nil, nil, true, "")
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
	m := &toolOnlyStrictModel{}
	a.s.ctx = t.Context()
	a.s.active = map[string]*run{a.r.t.ID: a.r}
	a.r.opt.ProductionModel = m
	a.r.wake = make(chan struct{}, 1)
	step, cancel := context.WithCancel(t.Context())
	a.r.stepCancel = cancel
	parentID := a.r.t.ID
	turn, err := a.s.SubmitMessage("b1", "", "running-interjection", "改用第二个结果", nil, nil, true, "")
	if err != nil || turn.State != "running" {
		t.Fatal(turn, err)
	}
	if step.Err() == nil || a.r.gen != 2 || a.r.t.ID != turn.ID || a.s.active[turn.ID] != a.r {
		t.Fatal("old generation not cancelled, fenced, or promoted")
	}
	a.s.wg.Wait()
	if m.toolLessHit.Load() != 0 {
		t.Fatal("tool-less interjection model was unexpectedly invoked")
	}
	prompts, err := a.s.db.InterjectionPrompts(parentID)
	if err != nil || len(prompts) != 1 || prompts[0] != "改用第二个结果" {
		t.Fatal(prompts, err)
	}
	parent, err := a.s.db.Task(parentID)
	if err != nil || parent.State != "succeeded" {
		t.Fatal(parent, err)
	}
	activeTurn, err := a.s.db.Task(turn.ID)
	if err != nil || activeTurn.State != "running" {
		t.Fatal(activeTurn, err)
	}
}

func TestIdleManualControlAllowsChatWithoutBrowserActions(t *testing.T) {
	a := newTestAssistant(t)
	m := &interjectionModel{seen: make(chan string, 1)}
	a.s.ctx = t.Context()
	a.s.active = map[string]*run{}
	a.s.idleControl = &run{t: a.r.t, workspaceWeb: true, opt: &Options{ProductionModel: m}}
	turn, err := a.s.SubmitMessage("b1", "", "idle-interjection", "现在能操作吗", nil, nil, true, "")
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
	parentID := a.r.t.ID
	done := make(chan struct{})
	go func() { defer close(done); a.s.chat(a.r, a.r.t) }()
	select {
	case <-m.started:
	case <-time.After(5 * time.Second):
		t.Fatal("initial generation did not start")
	}
	turn, err := a.s.SubmitMessage("b1", "", "live-followup", "改用第二个结果", nil, nil, true, "")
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
	if m.toolLessHit.Load() != 0 {
		t.Fatal("tool-less interjection model was unexpectedly invoked")
	}
	parent, err := a.s.db.Task(parentID)
	if err != nil || parent.State != "succeeded" {
		t.Fatal(parent, err)
	}
	finalTurn, err := a.s.db.Task(turn.ID)
	reply, replyErr := a.s.db.ChatReply(turn.ID)
	if err != nil || replyErr != nil || finalTurn.State != "succeeded" || reply == "" {
		t.Fatalf("promoted turn did not finish with reply: %+v reply=%q err=%v/%v", finalTurn, reply, err, replyErr)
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
			if _, err := a.s.SubmitMessage("b1", "", "workspace-interjection", "请核对当前状态", nil, nil, true, ""); err != nil {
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
			if m.toolLessHit.Load() != 0 {
				t.Fatal("tool-less interjection model was unexpectedly invoked")
			}
		})
	}
}

func TestInternalTaskInterjectionPreservesParentTaskID(t *testing.T) {
	a := newTestAssistant(t)
	m := &interruptedChatModel{started: make(chan struct{}, 1), continued: make(chan string, 1)}
	if _, err := a.s.db.CompleteChat(a.r.t.ID, a.r.t.Version, "done"); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 10, 5, 9, 0, 0, 0, time.UTC)
	if _, err := a.s.db.AddRoutine(store.Routine{BotID: "b1", Name: "巡检", Goal: "定时巡检", Schedule: store.ScheduleOnce, RunAt: at.Add(time.Minute).Unix()}, at); err != nil {
		t.Fatal(err)
	}
	if err := a.s.db.FireRoutines(at.Add(time.Minute), false); err != nil {
		t.Fatal(err)
	}
	claimed, err := a.s.db.Claim(t.Context(), "b1")
	if err != nil || claimed.Goal != "定时巡检" {
		t.Fatal(claimed, err)
	}
	svc := New(t.Context(), a.s.db, nil, Options{ProductionModel: m})
	defer svc.Close()
	svc.mu.Lock()
	r := svc.registerRun(claimed, &Options{ProductionModel: m}, false)
	svc.mu.Unlock()
	if !r.internalTask {
		t.Fatal("expected routine task to be flagged internalTask")
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer svc.releaseRun(r)
		defer svc.wg.Done()
		svc.chat(r, claimed)
	}()
	select {
	case <-m.started:
	case <-time.After(5 * time.Second):
		t.Fatal("routine task did not start")
	}
	recorded, err := svc.SubmitMessage("b1", "", "routine-steer", "顺便检查错误日志", nil, nil, true, "")
	if err != nil || recorded.State != "succeeded" {
		t.Fatalf("recorded steer unexpected: %+v %v", recorded, err)
	}
	select {
	case text := <-m.continued:
		if !strings.Contains(text, "顺便检查错误日志") {
			t.Fatal(text)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("routine task did not continue with steer")
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("routine task did not finish")
	}
	if m.toolLessHit.Load() != 0 {
		t.Fatal("tool-less model was unexpectedly called for internal task steer")
	}
	finished, err := a.s.db.Task(claimed.ID)
	if err != nil || finished.State != "succeeded" {
		t.Fatal(finished, err)
	}
}

func TestHostTakeoverWaitingResumesOnSteerMessage(t *testing.T) {
	a := newTestAssistant(t)
	m := &interruptedChatModel{started: make(chan struct{}, 1), continued: make(chan string, 1)}
	a.s.ctx = t.Context()
	a.s.active = map[string]*run{a.r.t.ID: a.r}
	a.r.opt.ProductionModel = m
	a.r.hostScreenActive = true
	a.r.wake = make(chan struct{}, 1)
	a.r.ctx, a.r.cancel = context.WithCancel(t.Context())
	defer a.r.cancel()

	parent, err := a.s.db.Transition(a.r.t.ID, a.r.t.Version, "waiting_user", "等待桌面接管")
	if err != nil {
		t.Fatal(err)
	}
	a.r.t = parent
	done := make(chan struct{})
	go func() { defer close(done); a.s.chat(a.r, parent) }()

	turn, err := a.s.SubmitMessage("b1", "", "host-waiting-steer", "我已经自己处理好了，继续", nil, nil, true, "")
	if err != nil || turn.State != "running" {
		t.Fatalf("host waiting_user steer stayed queued or failed: %+v %v", turn, err)
	}
	select {
	case text := <-m.continued:
		if !strings.Contains(text, "当前控制权属于 Bot，无须等待交还") || !strings.Contains(text, "我已经自己处理好了，继续") {
			t.Fatalf("host resume runtime missing ownership or steer text: %s", text)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("host waiting_user task did not resume on steer")
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("resumed host task did not finish")
	}
	a.s.wg.Wait()
	if m.toolLessHit.Load() != 0 {
		t.Fatal("tool-less interjection model was unexpectedly invoked")
	}
	settledParent, err := a.s.db.Task(parent.ID)
	if err != nil || settledParent.State != "succeeded" {
		t.Fatal(settledParent, err)
	}
	finishedTurn, err := a.s.db.Task(turn.ID)
	if err != nil || finishedTurn.State != "succeeded" {
		t.Fatal(finishedTurn, err)
	}

	// While human is actively in manual desktop control, steer stays queued until handback.
	a2 := newTestAssistant(t)
	a2.s.ctx = t.Context()
	a2.s.active = map[string]*run{a2.r.t.ID: a2.r}
	a2.r.hostScreenActive = true
	manualParent, err := a2.s.db.Transition(a2.r.t.ID, a2.r.t.Version, "manual", "桌面接管中")
	if err != nil {
		t.Fatal(err)
	}
	a2.r.t = manualParent
	queued, err := a2.s.SubmitMessage("b1", "", "host-manual-steer", "点完再继续", nil, nil, true, "")
	if err != nil || queued.State != "queued" {
		t.Fatalf("expected queued steer during manual host control, got %+v %v", queued, err)
	}
}

type waitingInputThenSteerModel struct {
	promptRequested atomic.Bool
	seen            chan string
}

func (m *waitingInputThenSteerModel) WithTools(_ []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return m, nil
}

func (m *waitingInputThenSteerModel) Generate(_ context.Context, msgs []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	var all strings.Builder
	for _, msg := range msgs {
		all.WriteString(msg.Content)
		all.WriteByte('\n')
	}
	text := all.String()
	if strings.Contains(text, "改为手机号加密码") {
		m.seen <- text
		return schema.AssistantMessage("已改用手机号加密码登录", nil), nil
	}
	if !m.promptRequested.Swap(true) {
		return schema.AssistantMessage("", []schema.ToolCall{{
			ID:       "ask-phone",
			Type:     "function",
			Function: schema.FunctionCall{Name: "request_user_input", Arguments: `{"title":"提供华为云登录手机号","fields_json":"[{\"name\":\"phone\",\"label\":\"手机号\",\"type\":\"text\",\"required\":true}]"}`},
		}}), nil
	}
	return schema.AssistantMessage("请填写手机号", nil), nil
}

func (m *waitingInputThenSteerModel) Stream(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	out, err := m.Generate(ctx, msgs, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{out}), nil
}

func TestWaitingUserInputCardResumesOnSteerWithoutStopping(t *testing.T) {
	for _, withWorkspace := range []bool{true, false} {
		name := "no_browser"
		if withWorkspace {
			name = "workspace_browser"
		}
		t.Run(name, func(t *testing.T) {
			a := newTestAssistant(t)
			m := &waitingInputThenSteerModel{seen: make(chan string, 1)}
			a.s.ctx = t.Context()
			a.s.active = map[string]*run{a.r.t.ID: a.r}
			a.r.opt.ProductionModel = m
			a.r.workspaceWeb = withWorkspace
			a.r.wake = make(chan struct{}, 1)
			a.r.ctx, a.r.cancel = context.WithCancel(t.Context())
			defer a.r.cancel()

			parentID := a.r.t.ID
			done := make(chan struct{})
			go func() { defer close(done); a.s.chat(a.r, a.r.t) }()

			deadline := time.Now().Add(5 * time.Second)
			for time.Now().Before(deadline) {
				cur, err := a.s.db.Task(parentID)
				if err != nil {
					t.Fatal(err)
				}
				if cur.State == "waiting_user" && cur.PendingInput != nil {
					break
				}
				time.Sleep(15 * time.Millisecond)
			}
			waiting, err := a.s.db.Task(parentID)
			if err != nil || waiting.State != "waiting_user" || waiting.PendingInput == nil {
				t.Fatalf("task did not pause on request_user_input: %+v %v", waiting, err)
			}

			steered, err := a.s.SubmitMessage("b1", "", "steer-"+name, "改为手机号加密码", nil, nil, true, "")
			if err != nil || steered.State != "running" {
				t.Fatalf("follow-up message stayed queued instead of steering: %+v %v", steered, err)
			}
			select {
			case seen := <-m.seen:
				if !strings.Contains(seen, "改为手机号加密码") || !strings.Contains(seen, "先前的交互输入卡片「提供华为云登录手机号」已由用户后续消息替代") {
					t.Fatalf("resumed prompt missing steer context: %s", seen)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("steered task did not invoke model")
			}
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("steered run did not finish")
			}
			a.s.wg.Wait()

			settledParent, err := a.s.db.Task(parentID)
			if err != nil || settledParent.State != "succeeded" || settledParent.PendingInput != nil || settledParent.InputReceipt == nil {
				t.Fatalf("parent task not settled cleanly: %+v %v", settledParent, err)
			}
			finishedSteer, err := a.s.db.Task(steered.ID)
			if err != nil || finishedSteer.State != "succeeded" {
				t.Fatalf("steered turn did not succeed: %+v %v", finishedSteer, err)
			}
		})
	}
}

func TestPersistedWaitingUserInputResumesAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	db, err := teststore.OpenWithBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	firstModel := &waitingInputThenSteerModel{seen: make(chan string, 1)}
	svc := New(t.Context(), db, nil, Options{ProductionModel: firstModel})
	task, err := svc.SubmitMessage("b1", "", "restart-login", "登录华为云", nil, nil, true, "")
	if err != nil {
		svc.Close()
		db.Close()
		t.Fatal(err)
	}
	waitAssistantState(t, db, task.ID, "waiting_user")
	svc.Close()
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db, err = store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Recover(); err != nil {
		t.Fatal(err)
	}
	resumedModel := &waitingInputThenSteerModel{seen: make(chan string, 1)}
	svc = New(t.Context(), db, nil, Options{ProductionModel: resumedModel})
	defer svc.Close()

	nextTurn, err := svc.SubmitMessage("b1", "", "restart-steer", "改为手机号加密码", nil, nil, true, "")
	if err != nil {
		t.Fatal(err)
	}
	select {
	case seen := <-resumedModel.seen:
		if !strings.Contains(seen, "改为手机号加密码") || !strings.Contains(seen, "先前的交互输入卡片「提供华为云登录手机号」已由用户后续消息替代") {
			t.Fatalf("persisted steer missing context: %s", seen)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("persisted waiting task did not resume on new message")
	}
	waitAssistantState(t, db, nextTurn.ID, "succeeded")
	settledOld, err := db.Task(task.ID)
	if err != nil || settledOld.State != "succeeded" || settledOld.PendingInput != nil || settledOld.InputReceipt == nil {
		t.Fatalf("persisted parent not settled: %+v %v", settledOld, err)
	}
}
