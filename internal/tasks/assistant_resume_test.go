package tasks

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"botora/internal/store"
	"botora/internal/teststore"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

type resumeTestModel struct{}

func (m resumeTestModel) WithTools(_ []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return m, nil
}

func (m resumeTestModel) Stream(ctx context.Context, messages []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	reply, err := m.Generate(ctx, messages, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{reply}), nil
}

func (m resumeTestModel) Generate(_ context.Context, messages []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	var results []string
	var resumed bool
	for _, message := range messages {
		if message.Role == schema.Tool {
			results = append(results, message.Content)
		}
		if message.Role == schema.User && strings.Contains(message.Content, "<runtime>") && strings.Contains(message.Content, "服务已重启") {
			resumed = strings.Contains(message.Content, "继续写报告")
		}
	}
	call := func(name, args string) *schema.Message {
		return schema.AssistantMessage("", []schema.ToolCall{{
			ID: fmt.Sprintf("resume-%d", len(results)), Type: "function",
			Function: schema.FunctionCall{Name: name, Arguments: args},
		}})
	}
	if len(results) == 0 {
		return call("host_write", `{"path":"progress.txt","mode":"append","content":"一条记录\n"}`), nil
	}
	if resumed {
		if !strings.Contains(results[0], "previously_attempted") {
			return nil, errors.New("the previous write attempt was not recognized on resume")
		}
		return schema.AssistantMessage(strings.Repeat("完整报告", 1700), nil), nil
	}
	if len(results) == 1 {
		return call("request_user_input", `{"title":"接下来怎么做","options_json":"[{\"id\":\"proceed\",\"label\":\"继续写报告\"}]"}`), nil
	}
	if len(results) == 2 {
		return call("read_workspace_text", `{"path":"progress.txt"}`), nil
	}
	if !strings.Contains(results[2], "一条记录") {
		return nil, errors.New("remaining read-only work did not run while waiting")
	}
	return schema.AssistantMessage("等待你的选择", nil), nil
}

func waitAssistantState(t *testing.T, db *store.Store, id, want string) store.Task {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	for {
		signal := db.EventSignal()
		task, err := db.Task(id)
		if err != nil {
			t.Fatal(err)
		}
		if task.State == want {
			return task
		}
		if task.State == "failed" || task.State == "interrupted" || task.State == "cancelled" || task.State == "succeeded" {
			t.Fatalf("task reached %s while waiting for %s: %s", task.State, want, task.Message)
		}
		select {
		case <-signal:
		case <-ctx.Done():
			t.Fatalf("waiting for %s: %+v", want, task)
		}
	}
}

func TestAssistantInputAndWriteCheckpointSurviveRestart(t *testing.T) {
	dir := t.TempDir()
	db, err := teststore.OpenWithBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	svc := New(t.Context(), db, nil, Options{ProductionModel: resumeTestModel{}})
	task, err := svc.SubmitMessage("b1", "", "resume-write", "写一条记录，询问接下来怎么做", nil, nil, true, "")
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
	paused, err := db.Task(task.ID)
	if err != nil || paused.State != "waiting_user" || paused.PendingInput == nil {
		t.Fatalf("waiting task was not recovered: %+v %v", paused, err)
	}
	svc = New(t.Context(), db, nil, Options{ProductionModel: resumeTestModel{}})
	defer svc.Close()
	if _, err := svc.SubmitTaskInput(task.ID, paused.Version, store.UserInputSubmission{
		PromptID: paused.PendingInput.PromptID, SelectedOptions: []string{"proceed"},
	}); err != nil {
		t.Fatal(err)
	}
	waitAssistantState(t, db, task.ID, "succeeded")
	file, err := db.DownloadWorkspaceFile("b1", "progress.txt")
	if err != nil || string(file) != "一条记录\n" {
		t.Fatalf("write was lost or replayed: %q %v", file, err)
	}
	conversation, err := db.Conversation("b1", 0)
	if err != nil || len(conversation.Turns) != 1 || conversation.Turns[0].Reply != strings.Repeat("完整报告", 1700) {
		t.Fatal("resumed task did not deliver the full reply", err)
	}
}
