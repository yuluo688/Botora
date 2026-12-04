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

	"botora/internal/mcp"
	"botora/internal/provider"
	"botora/internal/skill"
	"botora/internal/store"
	"botora/internal/teststore"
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

	runScenario := func(t *testing.T, origin string, skipConfirm bool) {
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
			if last.Type == "function_call_output" && strings.Contains(last.Output, "waiting_for_user_confirmation") {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"status": "completed",
					"output": []any{map[string]any{
						"type": "message", "role": "assistant",
						"content": []any{map[string]string{"type": "output_text", "text": "等待确认"}},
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
		db, err := teststore.OpenWithBot(dir)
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
		const goal = "按 ops-check 巡检 prod"
		var taskID string
		switch origin {
		case "group":
			second, err := db.CreateBot("group-reviewer", "复核助手", "")
			if err != nil {
				t.Fatal(err)
			}
			group, err := db.CreateGroup("mcp-group", "巡检", "", "mention", 1, []string{"b1", second.ID})
			if err != nil {
				t.Fatal(err)
			}
			if _, _, _, err := db.SubmitGroupMessage(group.ID, "", reqID, goal, []string{"b1"}, nil, true); err != nil {
				t.Fatal(err)
			}
			conversation, err := db.GroupConversation(group.ID, 0)
			if err != nil || len(conversation.Messages) != 2 || conversation.Messages[1].SenderBotID != "b1" {
				t.Fatalf("group did not dispatch to b1: %+v, %v", conversation, err)
			}
			taskID = conversation.Messages[1].TaskID
		case "routine":
			now := time.Now()
			item, err := db.AddRoutineWithDelay(store.Routine{BotID: "b1", Name: "巡检", Goal: goal, Schedule: store.ScheduleOnce}, now, 30)
			if err != nil {
				t.Fatal(err)
			}
			if err := db.FireAvailableRoutines(time.Unix(item.Next, 0), true); err != nil {
				t.Fatal(err)
			}
			items, err := db.Routines("b1")
			if err != nil || len(items) != 1 || items[0].Last == "" {
				t.Fatalf("routine did not dispatch: %v, %v", items, err)
			}
			taskID = items[0].Last
		default:
			task, err := svc.SubmitMessage("b1", "", reqID, goal, nil, nil, true, "")
			if err != nil {
				t.Fatal(err)
			}
			taskID = task.ID
		}

		if !skipConfirm {
			var waiting store.Task
			deadline := time.Now().Add(8 * time.Second)
			for time.Now().Before(deadline) {
				cur, err := db.Task(taskID)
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
			checkpoint, _, err := db.AssistantCheckpoint(taskID)
			if err != nil || len(checkpoint.Receipts) != 0 {
				t.Fatalf("approval prompt was recorded as an invoked MCP action: %+v (%v)", checkpoint, err)
			}
			if _, err := svc.SubmitTaskInput(taskID, waiting.Version, store.UserInputSubmission{
				PromptID:        waiting.PendingInput.PromptID,
				SelectedOptions: []string{"approve"},
			}); err != nil {
				t.Fatalf("SubmitTaskInput failed: %v", err)
			}
		}

		var finalTask store.Task
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			cur, err := db.Task(taskID)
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
		reply, err := db.ChatReply(taskID)
		if err != nil || !strings.Contains(reply, "SKILL_AND_MCP_OK:PONG:prod") {
			t.Fatalf("unexpected reply: %q, %v", reply, err)
		}
		if mcpCalls.Load() != 1 {
			t.Fatalf("expected 1 MCP tool execution, got %d", mcpCalls.Load())
		}
	}

	t.Run("requires_confirmation", func(t *testing.T) {
		runScenario(t, "chat", false)
	})
	t.Run("skip_confirmation", func(t *testing.T) {
		runScenario(t, "chat", true)
	})
	t.Run("group", func(t *testing.T) {
		runScenario(t, "group", false)
	})
	t.Run("routine", func(t *testing.T) {
		runScenario(t, "routine", false)
	})
}
