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
	a.hostControl = store.HostControlFull

	tools := testToolsMap(t, a)
	for _, name := range []string{"get_host_status", "host_list", "host_glob", "host_grep", "host_read", "host_write", "host_edit", "host_exec"} {
		if tools[name] == nil {
			t.Fatalf("missing host tool %s", name)
		}
	}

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

	// Full mode executes commands directly.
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

func TestStandardHostCommandsRequireIndividualApproval(t *testing.T) {
	_, _, r, a := newHostTestRun(t, store.HostControlStandard)
	command := "echo fixture-approved"
	for _, name := range []string{"host_exec", "host_background"} {
		args := map[string]string{"command": command}
		if name == "host_background" {
			args["action"] = "start"
		}
		raw, _ := json.Marshal(args)
		call := func() string {
			out, err := testToolsMap(t, a)[name].InvokableRun(t.Context(), string(raw))
			if err != nil {
				t.Fatal(err)
			}
			return out
		}
		if out := call(); !strings.Contains(out, `"waiting_for_user_confirmation":true`) {
			t.Fatalf("%s skipped approval: %s", name, out)
		}
		prompt := r.t.PendingInput
		if strings.Contains(prompt.Description, "高危命令") || !strings.Contains(prompt.Description, command) || len(prompt.Options) != 2 {
			t.Fatalf("incorrect exact-command prompt: %+v", prompt)
		}
		if _, err := a.s.SubmitTaskInput(r.t.ID, r.t.Version, store.UserInputSubmission{
			PromptID: prompt.PromptID, SelectedOptions: []string{"approve"},
		}); err != nil {
			t.Fatal(err)
		}
		if out := call(); strings.Contains(out, `"waiting_for_user_confirmation":true`) || strings.Contains(out, `"error":`) {
			t.Fatalf("%s did not execute approved command: %s", name, out)
		}
	}
}

func TestStandardHostGrepIgnoresProtectedDescendants(t *testing.T) {
	_, _, r, a := newHostTestRun(t, store.HostControlStandard)
	dir := t.TempDir()
	secretPath := filepath.Join(dir, ".env")
	const private = "fixture.private.value"
	if err := os.WriteFile(secretPath, []byte("fixture-match="+private), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("fixture-match=public"), 0600); err != nil {
		t.Fatal(err)
	}
	tools := testToolsMap(t, a)
	grepArgs, _ := json.Marshal(map[string]string{"path": dir, "query": "fixture-match"})
	out, err := tools["host_grep"].InvokableRun(t.Context(), string(grepArgs))
	if err != nil || !strings.Contains(out, `"protected_paths_skipped":1`) ||
		!strings.Contains(out, "fixture-match=public") || strings.Contains(out, private) {
		t.Fatalf("unexpected directory results: %s %v", out, err)
	}
	readArgs, _ := json.Marshal(map[string]string{"path": secretPath})
	out, err = tools["host_read"].InvokableRun(t.Context(), string(readArgs))
	if err != nil || !strings.Contains(out, `"waiting_for_user_confirmation":true`) || strings.Contains(out, private) {
		t.Fatalf("protected read did not wait for consent: %s %v", out, err)
	}
	if _, err := a.s.SubmitTaskInput(r.t.ID, r.t.Version, store.UserInputSubmission{
		PromptID: r.t.PendingInput.PromptID, SelectedOptions: []string{"approve"},
	}); err != nil {
		t.Fatal(err)
	}
	out, err = testToolsMap(t, a)["host_read"].InvokableRun(t.Context(), string(readArgs))
	if err != nil || !strings.Contains(out, private) {
		t.Fatalf("approved protected read failed: %s %v", out, err)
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

		task, err := svc.SubmitMessage("b1", "", "host-confirm", "请删除临时文件", nil, nil, true, "")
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
		if _, err := svc.SubmitMessage("b1", "", "sneaky-text", "继续", nil, nil, true, ""); err != nil {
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

func TestFullAutoHostCommandsGuardRedlinesWithoutPrompting(t *testing.T) {
	_, db, _, a := newHostTestRun(t, store.HostControlFull)
	keyPath := filepath.Join(db.DataDir(), ".application-key")
	tools := testToolsMap(t, a)

	cmd := "cat " + `"` + keyPath + `"`
	if runtime.GOOS == "windows" {
		cmd = "Get-Content " + `"` + keyPath + `"`
	}
	execArgs, _ := json.Marshal(map[string]any{"command": cmd})
	out, err := tools["host_exec"].InvokableRun(t.Context(), string(execArgs))
	if err != nil || !strings.Contains(out, "安全红线拦截") || strings.Contains(out, "waiting_for_user_confirmation") {
		t.Fatalf("expected hard redline error without confirmation card for host_exec, got out=%s err=%v", out, err)
	}

	bgArgs, _ := json.Marshal(map[string]any{"action": "start", "command": cmd})
	outBg, err := tools["host_background"].InvokableRun(t.Context(), string(bgArgs))
	if err != nil || !strings.Contains(outBg, "安全红线拦截") || strings.Contains(outBg, "waiting_for_user_confirmation") {
		t.Fatalf("expected hard redline error without confirmation card for host_background, got out=%s err=%v", outBg, err)
	}
}
