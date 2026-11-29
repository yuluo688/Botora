package tasks

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"botora/internal/provider"
	"botora/internal/store"
	"botora/internal/teststore"
	"github.com/cloudwego/eino/components/tool"
)

func testToolsMap(t *testing.T, a *assistantRun) map[string]tool.InvokableTool {
	t.Helper()
	out := make(map[string]tool.InvokableTool)
	for _, base := range a.tools(a.r.gen) {
		info, err := base.Info(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		out[info.Name] = base.(tool.InvokableTool)
	}
	return out
}

func TestAssistantHostToolsScopeAndDirectExecution(t *testing.T) {
	a := newTestAssistant(t)

	tools := testToolsMap(t, a)
	for _, name := range []string{"get_host_status", "host_list", "host_glob", "host_grep", "host_read", "host_write", "host_edit", "host_exec"} {
		if tools[name] == nil {
			t.Fatalf("missing host tool %s", name)
		}
	}

	// The consent to read a private page is scoped to that operation.
	a.loginView.URL = "https://example.org/doc"
	for _, base := range a.tools(1) {
		info, _ := base.Info(t.Context())
		if strings.HasPrefix(info.Name, "host_") || info.Name == "get_host_status" {
			t.Fatalf("authorized-read task exposed host tool %s", info.Name)
		}
	}
	a.loginView.URL = ""

	// get_host_status
	out, err := tools["get_host_status"].InvokableRun(t.Context(), `{}`)
	if err != nil || !strings.Contains(out, `"memory"`) || !strings.Contains(out, `"default_workspace"`) {
		t.Fatalf("get_host_status failed: %s %v", out, err)
	}

	// host_write + host_read + host_edit + host_list inside normal user temp dir
	dir := t.TempDir()
	target := filepath.Join(dir, "demo.txt")
	wArgs, _ := json.Marshal(map[string]any{"path": target, "content": "alpha\nbeta\n"})
	out, err = tools["host_write"].InvokableRun(t.Context(), string(wArgs))
	if err != nil || !strings.Contains(out, `"bytes_written"`) {
		t.Fatalf("host_write failed: %s %v", out, err)
	}

	eArgs, _ := json.Marshal(map[string]any{"path": target, "old_text": "beta", "new_text": "gamma"})
	out, err = tools["host_edit"].InvokableRun(t.Context(), string(eArgs))
	if err != nil || !strings.Contains(out, `"replacements":1`) {
		t.Fatalf("host_edit failed: %s %v", out, err)
	}

	rArgs, _ := json.Marshal(map[string]any{"path": target, "offset": 1, "limit": 10})
	out, err = tools["host_read"].InvokableRun(t.Context(), string(rArgs))
	if err != nil || !strings.Contains(out, "gamma") {
		t.Fatalf("host_read failed: %s %v", out, err)
	}

	lArgs, _ := json.Marshal(map[string]any{"path": dir})
	out, err = tools["host_list"].InvokableRun(t.Context(), string(lArgs))
	if err != nil || !strings.Contains(out, "demo.txt") {
		t.Fatalf("host_list failed: %s %v", out, err)
	}

	gArgs, _ := json.Marshal(map[string]any{"path": dir, "pattern": "*.txt"})
	out, err = tools["host_glob"].InvokableRun(t.Context(), string(gArgs))
	if err != nil || !strings.Contains(out, "demo.txt") {
		t.Fatalf("host_glob failed: %s %v", out, err)
	}

	grArgs, _ := json.Marshal(map[string]any{"path": dir, "query": "gamma"})
	out, err = tools["host_grep"].InvokableRun(t.Context(), string(grArgs))
	if err != nil || !strings.Contains(out, "gamma") {
		t.Fatalf("host_grep failed: %s %v", out, err)
	}

	// Read-only host_exec runs directly
	cmd := "echo host-exec-ok"
	if runtime.GOOS == "windows" {
		cmd = `Write-Output "host-exec-ok"`
	}
	xArgs, _ := json.Marshal(map[string]any{"command": cmd})
	out, err = tools["host_exec"].InvokableRun(t.Context(), string(xArgs))
	if err != nil || !strings.Contains(out, "host-exec-ok") {
		t.Fatalf("host_exec failed: %s %v", out, err)
	}

	args, _ := json.Marshal(map[string]string{"command": "echo host-exec-diagnostic-secret; exit 7"})
	out, err = tools["host_exec"].InvokableRun(t.Context(), string(args))
	if err != nil || !strings.Contains(out, `"exit_code":7`) {
		t.Fatalf("host_exec should preserve the failed command's exit code: %s %v", out, err)
	}
	events, err := a.s.db.Events(a.r.t.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	var completed, failed bool
	for _, event := range events {
		completed = completed || event.Type == "tool_step" && strings.Contains(event.Message, "宿主机命令执行完成")
		failed = failed || event.Type == "tool_error" && strings.Contains(event.Message, "退出码 7")
		if strings.Contains(event.Message, "host-exec-diagnostic-secret") {
			t.Fatal("task events exposed a raw command or command output")
		}
	}
	if !completed || !failed {
		t.Fatalf("expected distinct success and exit code events from host_exec, got %+v", events)
	}
}

func TestHighRiskHostCommandConfirmationApproveAndDeny(t *testing.T) {
	runScenario := func(t *testing.T, approve bool) {
		t.Helper()
		dir := t.TempDir()
		victim := filepath.Join(dir, "victim.txt")
		if err := os.WriteFile(victim, []byte("keep-or-delete"), 0600); err != nil {
			t.Fatal(err)
		}
		var dangerousCmd string
		if runtime.GOOS == "windows" {
			dangerousCmd = `Remove-Item -LiteralPath "` + victim + `" -Force`
		} else {
			dangerousCmd = `rm -f "` + victim + `"`
		}

		var turnCalls atomic.Int32
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := io.ReadAll(r.Body)
			var in struct {
				Input []struct {
					Role    string `json:"role"`
					Type    string `json:"type"`
					Output  string `json:"output"`
					Content string `json:"content"`
				} `json:"input"`
			}
			if err := json.Unmarshal(raw, &in); err != nil {
				w.WriteHeader(400)
				return
			}
			last := in.Input[len(in.Input)-1]
			n := turnCalls.Add(1)
			if last.Type == "function_call_output" {
				// Second step after host_exec succeeded.
				_ = json.NewEncoder(w).Encode(map[string]any{
					"status": "completed",
					"output": []any{map[string]any{
						"type":    "message",
						"role":    "assistant",
						"content": []any{map[string]string{"type": "output_text", "text": "已按批准执行删除命令。"}},
					}},
				})
				return
			}
			if n == 1 {
				// First generation: model requests high-risk command.
				args, _ := json.Marshal(map[string]any{"command": dangerousCmd})
				_ = json.NewEncoder(w).Encode(map[string]any{
					"status": "completed",
					"output": []any{map[string]any{
						"type":      "function_call",
						"call_id":   "call_1",
						"name":      "host_exec",
						"arguments": string(args),
					}},
				})
				return
			}
			// Resumed generation after user submitted confirmation card.
			if approve {
				// First verify tampering with command is still blocked if model didn't match exact command,
				// wait: here test exact approved command runs cleanly!
				args, _ := json.Marshal(map[string]any{"command": dangerousCmd})
				_ = json.NewEncoder(w).Encode(map[string]any{
					"status": "completed",
					"output": []any{map[string]any{
						"type":      "function_call",
						"call_id":   "call_2",
						"name":      "host_exec",
						"arguments": string(args),
					}},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "completed",
				"output": []any{map[string]any{
					"type":    "message",
					"role":    "assistant",
					"content": []any{map[string]string{"type": "output_text", "text": "已按你的拒绝取消该删除操作。"}},
				}},
			})
		}))
		defer upstream.Close()

		m, err := provider.NewResponses(provider.Config{
			Endpoint: upstream.URL + "/responses",
			Model:    "test",
			Protocol: "responses",
			APIKey:   "synthetic",
			Timeout:  5 * time.Second,
		})
		if err != nil {
			t.Fatal(err)
		}
		db, err := teststore.OpenWithBot(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		svc := New(t.Context(), db, nil, Options{ProductionModel: m})
		defer svc.Close()

		task, err := svc.SubmitMessage("b1", "host-confirm", "请删除临时文件", true, "")
		if err != nil {
			t.Fatal(err)
		}

		// Wait until task pauses in waiting_user with PendingInput card.
		var waiting store.Task
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			cur, err := db.Task(task.ID)
			if err != nil {
				t.Fatal(err)
			}
			if cur.State == "waiting_user" && cur.PendingInput != nil {
				waiting = cur
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if waiting.PendingInput == nil {
			t.Fatalf("task did not enter waiting_user confirmation state")
		}
		// File must NOT be deleted before confirmation!
		if _, err := os.Stat(victim); err != nil {
			t.Fatalf("victim file was deleted before confirmation: %v", err)
		}

		// Even if workspaceWeb is flagged and user tries to submit plain interjection text,
		// pendingHostApproval must prevent resuming via plain chat text.
		svc.mu.Lock()
		if r := svc.active[task.ID]; r != nil {
			r.workspaceWeb = true
		}
		svc.mu.Unlock()
		if _, err := svc.SubmitMessage("b1", "sneaky-text", "继续", true, ""); err != nil {
			t.Fatal(err)
		}
		stillWaiting, _ := db.Task(task.ID)
		if stillWaiting.State != "waiting_user" {
			t.Fatalf("plain message bypassed host confirmation card: %+v", stillWaiting)
		}

		choice := "deny"
		if approve {
			choice = "approve"
		}
		if _, err := svc.SubmitTaskInput(task.ID, waiting.Version, store.UserInputSubmission{
			PromptID:        waiting.PendingInput.PromptID,
			SelectedOptions: []string{choice},
		}); err != nil {
			t.Fatal(err)
		}

		var finished store.Task
		deadline = time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			cur, err := db.Task(task.ID)
			if err != nil {
				t.Fatal(err)
			}
			if cur.State == "succeeded" || cur.State == "failed" {
				finished = cur
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		if finished.State != "succeeded" {
			t.Fatalf("task did not finish cleanly: %+v", finished)
		}
		_, statErr := os.Stat(victim)
		if approve && !os.IsNotExist(statErr) {
			t.Fatalf("victim file still exists after approval: %v", statErr)
		}
		if !approve && statErr != nil {
			t.Fatalf("victim file missing after denial: %v", statErr)
		}
	}

	t.Run("approve_executes_once", func(t *testing.T) {
		runScenario(t, true)
	})
	t.Run("deny_blocks_execution", func(t *testing.T) {
		runScenario(t, false)
	})
}

func TestSensitiveHostWriteTriggersConfirmationAndTamperedApprovalIsRejected(t *testing.T) {
	a := newTestAssistant(t)
	a.r.wake = make(chan struct{}, 1)
	tools := testToolsMap(t, a)

	// Attempting to write into Botora's internal dataDir outside workspace must pause for confirmation.
	sensitiveTarget := filepath.Join(a.s.db.DataDir(), "evil.txt")
	args, _ := json.Marshal(map[string]any{"path": sensitiveTarget, "content": "secret"})
	out, err := tools["host_write"].InvokableRun(t.Context(), string(args))
	if err != nil || !strings.Contains(out, `"waiting_for_user_confirmation":true`) {
		t.Fatalf("sensitive write did not request confirmation: %s %v", out, err)
	}
	if a.r.t.State != "waiting_user" || a.r.pendingHostApproval == nil {
		t.Fatalf("expected waiting_user + pendingHostApproval, got state=%s pending=%+v", a.r.t.State, a.r.pendingHostApproval)
	}
	if _, err := os.Stat(sensitiveTarget); !os.IsNotExist(err) {
		t.Fatalf("sensitive file was written before confirmation")
	}

	// Approve the first prompt via SubmitTaskInput, then refresh tools for the new generation (gen=2)
	// and verify tampered content does NOT consume the approval.
	a.s.active = map[string]*run{a.r.t.ID: a.r}
	if _, err := a.s.SubmitTaskInput(a.r.t.ID, a.r.t.Version, store.UserInputSubmission{
		PromptID:        a.r.t.PendingInput.PromptID,
		SelectedOptions: []string{"approve"},
	}); err != nil {
		t.Fatal(err)
	}
	tools = testToolsMap(t, a)

	tamperedArgs, _ := json.Marshal(map[string]any{"path": sensitiveTarget, "content": "tampered"})
	out2, err := tools["host_write"].InvokableRun(t.Context(), string(tamperedArgs))
	if err != nil || !strings.Contains(out2, `"waiting_for_user_confirmation":true`) {
		t.Fatalf("tampered write reused approval or failed to re-prompt: %s %v", out2, err)
	}
}

func TestTaskScopedCategoryApprovalAllowsSameCategoryOnly(t *testing.T) {
	a := newTestAssistant(t)
	a.r.wake = make(chan struct{}, 1)
	a.s.active = map[string]*run{a.r.t.ID: a.r}

	dir := t.TempDir()
	f1 := filepath.Join(dir, "a.txt")
	f2 := filepath.Join(dir, "b.txt")
	_ = os.WriteFile(f1, []byte("1"), 0600)
	_ = os.WriteFile(f2, []byte("2"), 0600)

	cmdFor := func(p string) string {
		if runtime.GOOS == "windows" {
			return `Remove-Item -LiteralPath "` + p + `" -Force`
		}
		return `rm -f "` + p + `"`
	}

	tools := testToolsMap(t, a)
	arg1, _ := json.Marshal(map[string]any{"command": cmdFor(f1)})
	out, err := tools["host_exec"].InvokableRun(t.Context(), string(arg1))
	if err != nil || !strings.Contains(out, `"waiting_for_user_confirmation":true`) {
		t.Fatalf("expected confirmation prompt, got: %s %v", out, err)
	}
	if _, err := a.s.SubmitTaskInput(a.r.t.ID, a.r.t.Version, store.UserInputSubmission{
		PromptID:        a.r.t.PendingInput.PromptID,
		SelectedOptions: []string{"approve_category"},
	}); err != nil {
		t.Fatal(err)
	}

	tools = testToolsMap(t, a)
	// Both f1 and f2 deletion should now succeed without prompting again in the same task.
	if out1, err := tools["host_exec"].InvokableRun(t.Context(), string(arg1)); err != nil || strings.Contains(out1, `"waiting_for_user_confirmation"`) {
		t.Fatalf("f1 failed after category approval: %s %v", out1, err)
	}
	arg2, _ := json.Marshal(map[string]any{"command": cmdFor(f2)})
	if out2, err := tools["host_exec"].InvokableRun(t.Context(), string(arg2)); err != nil || strings.Contains(out2, `"waiting_for_user_confirmation"`) {
		t.Fatalf("f2 prompted again despite category approval: %s %v", out2, err)
	}
	if _, err := os.Stat(f1); !os.IsNotExist(err) {
		t.Fatal("f1 was not deleted")
	}
	if _, err := os.Stat(f2); !os.IsNotExist(err) {
		t.Fatal("f2 was not deleted")
	}

	// A different risk category (e.g. encoded_command or process_kill) must STILL prompt!
	otherArg, _ := json.Marshal(map[string]any{"command": "shutdown /r /t 0"})
	if out3, err := tools["host_exec"].InvokableRun(t.Context(), string(otherArg)); err != nil || !strings.Contains(out3, `"waiting_for_user_confirmation":true`) {
		t.Fatalf("critical power command bypassed confirmation: %s %v", out3, err)
	}
}
