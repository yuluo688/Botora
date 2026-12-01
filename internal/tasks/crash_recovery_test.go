package tasks

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"botora/internal/provider"
	"botora/internal/store"
	"botora/internal/teststore"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

type crashRecoveryModel struct {
	marker string
	retry  bool
}

func (m crashRecoveryModel) WithTools(_ []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return m, nil
}

func (m crashRecoveryModel) Stream(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	reply, err := m.Generate(ctx, msgs, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{reply}), nil
}

func (m crashRecoveryModel) Generate(ctx context.Context, msgs []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	var resumed bool
	for _, msg := range msgs {
		if msg.Role == schema.User && strings.Contains(msg.Content, "<runtime>") && strings.Contains(msg.Content, "已记录完成的修改：host_write") {
			resumed = true
		}
	}
	last := msgs[len(msgs)-1]
	if last.Role != schema.Tool {
		args := `{"path":"ledger.txt","mode":"append","content":"只写一次\n"}`
		if resumed {
			args = `{"content":"只写一次\n", "path":"./ledger.txt", "mode":"append"}`
		}
		return schema.AssistantMessage("", []schema.ToolCall{{ID: "append-ledger", Type: "function", Function: schema.FunctionCall{Name: "host_write", Arguments: args}}}), nil
	}
	if resumed {
		if !strings.Contains(last.Content, `"completed":true`) {
			return nil, errors.New("completed write was not recognized after recovery")
		}
		return schema.AssistantMessage("台账已核对。", nil), nil
	}
	if strings.Contains(last.Content, `"error"`) {
		return nil, errors.New(last.Content)
	}
	if m.marker != "" {
		if err := os.WriteFile(m.marker, []byte("model received completed tool result"), 0600); err != nil {
			return nil, err
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if m.retry {
		return nil, provider.ErrConnection
	}
	return nil, errors.New("execution restarted without its action receipt")
}

func TestAssistantProcessCrashRecoversCompletedMutation(t *testing.T) {
	const env = "BOTORA_TASK_CRASH_TEST_DIR"
	if dir := os.Getenv(env); dir != "" {
		db, err := store.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		svc := New(t.Context(), db, nil, Options{ProductionModel: crashRecoveryModel{marker: filepath.Join(dir, "child-ready")}})
		defer svc.Close()
		select {
		case <-time.After(25 * time.Second):
			t.Fatal("crash-test child was not terminated")
		case <-t.Context().Done():
			return
		}
	}
	dir := t.TempDir()
	db, err := teststore.OpenWithBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	task, err := db.SubmitChat("b1", "crash-ledger", "在台账追加一行并核对", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestAssistantProcessCrashRecoversCompletedMutation$")
	cmd.Env = append(os.Environ(), env+"="+dir)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for {
		if _, err := os.Stat(filepath.Join(dir, "child-ready")); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("child never completed the tool call")
		case <-time.After(20 * time.Millisecond):
		}
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err == nil {
		t.Fatal("child did not terminate unexpectedly")
	}
	db, err = store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.Recover(); err != nil {
		t.Fatal(err)
	}
	checkpoint, valid, err := db.AssistantCheckpoint(task.ID)
	if err != nil || !valid || len(checkpoint.Receipts) != 1 {
		t.Fatalf("lost completed action checkpoint: %+v %t %v", checkpoint, valid, err)
	}
	svc := New(t.Context(), db, nil, Options{ProductionModel: crashRecoveryModel{}})
	defer svc.Close()
	waitAssistantState(t, db, task.ID, "succeeded")
	assertSingleLedgerWrite(t, db)
}

func TestScheduledRetryResumesAfterCompletedMutation(t *testing.T) {
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	at := time.Now().Add(-time.Minute)
	routine, err := db.AddRoutine(store.Routine{
		BotID: "b1", Name: "台账巡检", Goal: "在台账追加一行并核对", Schedule: store.ScheduleOnce,
		RunAt: at.Add(time.Second).Unix(),
	}, at)
	if err != nil {
		t.Fatal(err)
	}
	svc := New(t.Context(), db, nil, Options{ProductionModel: crashRecoveryModel{retry: true}})
	defer svc.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	var run store.RoutineRun
	for run.RetryAt == 0 {
		signal := db.EventSignal()
		runs, err := db.RoutineRuns("b1", routine.ID, 0)
		if err != nil {
			t.Fatal(err)
		}
		if len(runs) == 1 {
			run = runs[0]
			if run.RetryAt != 0 {
				break
			}
		}
		select {
		case <-signal:
		case <-ctx.Done():
			t.Fatalf("task did not schedule a retry: %+v", run)
		}
	}
	if err := db.FireAvailableRoutines(time.Unix(run.RetryAt, 0), true, false); err != nil {
		t.Fatal(err)
	}
	waitAssistantState(t, db, run.TaskID, "succeeded")
	assertSingleLedgerWrite(t, db)
	runs, err := db.RoutineRuns("b1", routine.ID, 0)
	if err != nil || len(runs) != 1 || runs[0].TaskID != run.TaskID || runs[0].Attempts != 2 || runs[0].State != "succeeded" {
		t.Fatalf("retry did not finish its original occurrence: %+v %v", runs, err)
	}
	conversation, err := db.Conversation("b1", 0)
	if err != nil || len(conversation.Turns) != 1 || conversation.Turns[0].Reply != "台账已核对。" {
		t.Fatalf("retry duplicated the conversation turn: %+v %v", conversation, err)
	}
}

func assertSingleLedgerWrite(t *testing.T, db *store.Store) {
	t.Helper()
	output, err := db.DownloadWorkspaceFile("b1", "ledger.txt")
	if err != nil || string(output) != "只写一次\n" {
		t.Fatalf("write was lost or replayed: %q %v", output, err)
	}
}
