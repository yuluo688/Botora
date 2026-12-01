package tasks

import (
	"context"
	"errors"
	"strings"
	"testing"

	"botora/internal/agent"
	"botora/internal/store"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

func TestProgressNoticeIsModelOwnedAndFenced(t *testing.T) {
	a := newTestAssistant(t)
	a.goal = "密码: synthetic-pass-713 验证码是 764219"
	var progress tool.InvokableTool
	for _, base := range a.tools(a.r.gen) {
		info, err := base.Info(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if info.Name == "report_task_progress" {
			progress = base.(tool.InvokableTool)
		}
	}
	for _, args := range []string{`{"message":""}`, `{"message":"正在使用 synthetic-pass-713"}`, `{"message":"当前代码是 764219"}`} {
		out, err := progress.InvokableRun(t.Context(), args)
		if err != nil || !strings.Contains(out, `"error"`) || a.r.t.Notice != "" {
			t.Fatal("invalid or sensitive notice published", err)
		}
	}
	const ownWords = "我正在检查页面有没有可直接完成的登录方式。"
	out, err := progress.InvokableRun(t.Context(), `{"message":"`+ownWords+`"}`)
	if err != nil || !strings.Contains(out, `"published":true`) || a.r.t.Notice != ownWords || a.calls != 0 {
		t.Fatal(out, a.r.t.Notice, a.calls, err)
	}
	a.r.gen++
	if _, err := progress.InvokableRun(t.Context(), `{"message":"旧步骤迟到的提示"}`); !errors.Is(err, errFenced) || a.r.t.Notice != ownWords {
		t.Fatal("late generation overwrote the notice", err)
	}
}

type stepTextMockModel struct {
	step int
}

func (m *stepTextMockModel) WithTools(_ []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return m, nil
}

func (m *stepTextMockModel) Stream(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	msg, err := m.Generate(ctx, msgs, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{msg}), nil
}

func (m *stepTextMockModel) Generate(_ context.Context, _ []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	m.step++
	switch m.step {
	case 1:
		return schema.AssistantMessage("好的，我先把文件打包成 zip 压缩包再发给你。", []schema.ToolCall{
			{ID: "c1", Type: "function", Function: schema.FunctionCall{Name: "list_workspace_files", Arguments: `{"path":""}`}},
		}), nil
	case 2:
		return schema.AssistantMessage("这句与 report_task_progress 同轮出现不应重复记录。", []schema.ToolCall{
			{ID: "c2", Type: "function", Function: schema.FunctionCall{Name: "report_task_progress", Arguments: `{"message":"已找到目标图片，正在压缩。"}`}},
		}), nil
	case 3:
		return schema.AssistantMessage("密码是 synthetic-pass-713 正在打包", []schema.ToolCall{
			{ID: "c3", Type: "function", Function: schema.FunctionCall{Name: "list_workspace_files", Arguments: `{"path":""}`}},
		}), nil
	default:
		return schema.AssistantMessage("打包已完成。", nil), nil
	}
}

func TestIntermediateStepTextForwardsPreWorkReplyWithoutDuplicatesOrSecrets(t *testing.T) {
	a := newTestAssistant(t)
	a.goal = "密码: synthetic-pass-713 把图片打包"
	mock := &stepTextMockModel{}
	runCtx := agent.WithStepTextCallback(t.Context(), func(text string) {
		a.publishStepText(t.Context(), text)
	})
	reply, err := agent.RunAssistant(runCtx, mock, agent.Conversation{}, a.goal, a.tools(a.r.gen))
	if err != nil || reply != "打包已完成。" {
		t.Fatalf("unexpected reply=%q err=%v", reply, err)
	}
	conv, err := a.s.db.Conversation(a.r.t.BotID, 0)
	if err != nil || len(conv.Turns) != 1 {
		t.Fatalf("Conversation failed: %+v err=%v", conv.Turns, err)
	}
	got := conv.Turns[0].Notices
	if len(got) != 2 || got[0] != "好的，我先把文件打包成 zip 压缩包再发给你。" || got[1] != "已找到目标图片，正在压缩。" {
		t.Fatalf("unexpected notices: %#v", got)
	}
}

func TestPasswordCardKeepsValuesOutOfModelAndPersistedText(t *testing.T) {
	a := newTestAssistant(t)
	const password = "synthetic-fixture-password!"
	prompt := store.UserInputPrompt{Title: "请填写凭据", Fields: []store.UserInputField{
		{Name: "credential", Label: "密码", Type: "password"},
	}}
	runtime, credentials := formatSubmissionRuntime(prompt, store.UserInputSubmission{
		Values: map[string]string{"credential": password},
	}, store.UserInputReceipt{})
	if strings.Contains(runtime, password) || len(credentials) != 1 {
		t.Fatal("password entered model context")
	}
	a.rememberInputCredentials(credentials)
	var ref string
	for key := range credentials {
		ref = key
	}
	if !strings.Contains(runtime, ref) || a.resolveInputCredential(ref) != password {
		t.Fatal("opaque credential reference did not resolve inside the task")
	}
	reply := "凭据回显 " + password + " " + ref
	a.event("tool_step", reply)
	if _, err := a.attachTextFile(t.Context(), map[string]string{"name": "result.txt", "content": reply}); err != nil {
		t.Fatal(err)
	}
	if !a.s.finishAssistantGeneration(a, a.r.gen, reply, nil) || a.r.t.State != "succeeded" {
		t.Fatal(a.r.t)
	}
	thread, err := a.s.db.Conversation(a.r.t.BotID, 0)
	if err != nil || len(thread.Turns) != 1 {
		t.Fatal(thread, err)
	}
	turn := thread.Turns[0]
	attachment, err := a.s.db.ChatAttachment(a.r.t.BotID, a.r.t.ID)
	if err != nil {
		t.Fatal(err)
	}
	persisted := turn.Reply + string(attachment.Data)
	for _, step := range turn.Steps {
		persisted += step.Message
	}
	if strings.Contains(persisted, password) || strings.Contains(persisted, ref) || !strings.Contains(persisted, "[已隐藏]") {
		t.Fatal("persisted text was not redacted")
	}
}
