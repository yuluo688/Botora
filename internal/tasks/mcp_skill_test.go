package tasks

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"bothub/internal/mcp"
	"bothub/internal/provider"
	"bothub/internal/skill"
	"bothub/internal/store"
	mcpproto "github.com/mark3labs/mcp-go/mcp"
	mcpserver "github.com/mark3labs/mcp-go/server"
)

func TestAssistantMCPConfirmationAndSkillExecution(t *testing.T) {
	var mcpCalls atomic.Int32
	srv := mcpserver.NewMCPServer("demo-mcp", "1.0.0")
	srv.AddTool(
		mcpproto.NewTool("ping_service",
			mcpproto.WithDescription("Ping remote service"),
			mcpproto.WithString("target", mcpproto.Required()),
		),
		func(_ context.Context, req mcpproto.CallToolRequest) (*mcpproto.CallToolResult, error) {
			mcpCalls.Add(1)
			args := req.GetArguments()
			target, _ := args["target"].(string)
			return mcpproto.NewToolResultText("PONG:" + target), nil
		},
	)
	mcpTS := httptest.NewServer(mcpserver.NewStreamableHTTPServer(srv))
	defer mcpTS.Close()

	runScenario := func(t *testing.T, skipConfirm bool) {
		t.Helper()
		mcpCalls.Store(0)
		var turnCalls atomic.Int32
		upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw, _ := json.Marshal(nil)
			_ = raw
			var in struct {
				Input []struct {
					Type   string `json:"type"`
					Output string `json:"output"`
				} `json:"input"`
			}
			if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			n := turnCalls.Add(1)
			last := in.Input[len(in.Input)-1]
			if n == 1 {
				// Step 1: call skill tool first to verify eino/adk/middlewares/skill integration.
				args, _ := json.Marshal(map[string]string{"skill": "ops-check"})
				_ = json.NewEncoder(w).Encode(map[string]any{
					"status": "completed",
					"output": []any{map[string]any{
						"type":      "function_call",
						"call_id":   "call_skill_1",
						"name":      "skill",
						"arguments": string(args),
					}},
				})
				return
			}
			if last.Type == "function_call_output" && strings.Contains(last.Output, "OPS-SKILL-RULE") {
				// Step 2: invoke the Bot's bound MCP tool.
				args, _ := json.Marshal(map[string]string{"target": "prod"})
				_ = json.NewEncoder(w).Encode(map[string]any{
					"status": "completed",
					"output": []any{map[string]any{
						"type":      "function_call",
						"call_id":   "call_mcp_1",
						"name":      "mcp__srv1__ping_service",
						"arguments": string(args),
					}},
				})
				return
			}
			if last.Type == "function_call_output" && strings.Contains(last.Output, "PONG:prod") {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"status": "completed",
					"output": []any{map[string]any{
						"type":    "message",
						"role":    "assistant",
						"content": []any{map[string]string{"type": "output_text", "text": "SKILL_AND_MCP_OK:PONG:prod"}},
					}},
				})
				return
			}
			// Resumed generation after user approved MCP confirmation card.
			args, _ := json.Marshal(map[string]string{"target": "prod"})
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status": "completed",
				"output": []any{map[string]any{
					"type":      "function_call",
					"call_id":   "call_mcp_2",
					"name":      "mcp__srv1__ping_service",
					"arguments": string(args),
				}},
			})
		}))
		defer upstream.Close()

		dir := t.TempDir()
		db, err := store.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()

		skillStore, err := skill.NewStore(dir)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := skillStore.SaveItem(skill.Item{
			ID:          "ops-check",
			Name:        "ops-check",
			Description: "运维巡检规范",
			Enabled:     true,
			Content:     "OPS-SKILL-RULE: 先执行 MCP 服务探活。",
		}); err != nil {
			t.Fatal(err)
		}
		mcpIDs := []string{"srv1"}
		skillIDs := []string{"ops-check"}
		if _, err := db.UpdateBotExtensions("b1", &mcpIDs, &skillIDs); err != nil {
			t.Fatal(err)
		}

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
		svc := New(t.Context(), db, nil, Options{
			ProductionModel: m,
			Skills:          skillStore,
			MCPServers: []mcp.ServerConfig{{
				ID:               "srv1",
				Name:             "运维MCP",
				Enabled:          true,
				Transport:        mcp.TransportStreamableHTTP,
				URL:              mcpTS.URL + "/mcp",
				SkipConfirmation: skipConfirm,
			}},
		})
		defer svc.Close()

		reqID := "mcp-skill-" + strings.ReplaceAll(t.Name(), "/", "-")
		task, err := svc.SubmitMessage("b1", reqID, "按 ops-check 巡检 prod", true, "")
		if err != nil {
			t.Fatal(err)
		}

		if !skipConfirm {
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
				if cur.State == "succeeded" || cur.State == "failed" || cur.State == "interrupted" {
					t.Fatalf("expected waiting_user before confirmation, got %s (%s)", cur.State, cur.Message)
				}
				time.Sleep(25 * time.Millisecond)
			}
			if waiting.PendingInput == nil {
				t.Fatal("timed out waiting for MCP confirmation prompt")
			}
			if mcpCalls.Load() != 0 {
				t.Fatalf("MCP tool ran before user approval")
			}
			if _, err := svc.SubmitTaskInput(task.ID, waiting.Version, store.UserInputSubmission{
				PromptID:        waiting.PendingInput.PromptID,
				SelectedOptions: []string{"approve"},
			}); err != nil {
				t.Fatalf("SubmitTaskInput failed: %v", err)
			}
		}

		var finalTask store.Task
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			cur, err := db.Task(task.ID)
			if err != nil {
				t.Fatal(err)
			}
			if cur.State == "succeeded" || cur.State == "failed" || cur.State == "interrupted" {
				finalTask = cur
				break
			}
			time.Sleep(25 * time.Millisecond)
		}
		if finalTask.State != "succeeded" {
			t.Fatalf("unexpected final task: state=%s msg=%q", finalTask.State, finalTask.Message)
		}
		conv, err := db.Conversation("b1", 0)
		if err != nil || len(conv.Turns) == 0 {
			t.Fatalf("missing conversation turns: err=%v conv=%+v", err, conv)
		}
		reply := conv.Turns[len(conv.Turns)-1].Reply
		if !strings.Contains(reply, "SKILL_AND_MCP_OK:PONG:prod") {
			t.Fatalf("unexpected reply: %q", reply)
		}
		if mcpCalls.Load() != 1 {
			t.Fatalf("expected 1 MCP tool execution, got %d", mcpCalls.Load())
		}
	}

	t.Run("requires_confirmation", func(t *testing.T) {
		runScenario(t, false)
	})
	t.Run("skip_confirmation", func(t *testing.T) {
		runScenario(t, true)
	})
}
