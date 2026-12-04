package tasks

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"botora/internal/mcp"
	"github.com/cloudwego/eino/components/tool"
	mcpproto "github.com/mark3labs/mcp-go/mcp"
	mcpserver "github.com/mark3labs/mcp-go/server"
)

func TestGuardedMCPActionRecoversWithoutRepeatingExternalCall(t *testing.T) {
	for _, scenario := range []string{"completed", "in_flight", "remote_error"} {
		t.Run(scenario, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			a := newTestAssistant(t)
			entered := make(chan struct{})
			release := make(chan struct{})
			defer close(release)
			var calls atomic.Int32
			srv := mcpserver.NewMCPServer("action-test", "1.0.0")
			srv.AddTool(mcpproto.NewTool("write_record", mcpproto.WithDescription("Write a synthetic test record"),
				mcpproto.WithString("value"), mcpproto.WithNumber("index")),
				func(callCtx context.Context, _ mcpproto.CallToolRequest) (*mcpproto.CallToolResult, error) {
					if calls.Add(1) == 2 {
						switch scenario {
						case "in_flight":
							close(entered)
							select {
							case <-release:
							case <-callCtx.Done():
								return nil, callCtx.Err()
							}
						case "remote_error":
							return mcpproto.NewToolResultError("remote result unknown"), nil
						}
					}
					return mcpproto.NewToolResultText("non-persisted MCP response"), nil
				})
			httpServer := httptest.NewServer(mcpserver.NewStreamableHTTPServer(srv))
			defer func() { cancel(); httpServer.Close() }()
			cfg := mcp.ServerConfig{ID: "journal-test", Name: "测试服务", Enabled: true, Transport: mcp.TransportStreamableHTTP, URL: httpServer.URL + "/mcp", SkipConfirmation: true}
			conn, err := mcp.Connect(ctx, cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			a.mcpConns = []mcpSession{{config: cfg, conn: conn}}
			tools := a.appendMCPTools(a.r.gen, nil)
			if len(tools) != 1 {
				t.Fatalf("expected the guarded MCP tool, got %d", len(tools))
			}
			guarded := tools[0].(*guardedMCPTool)
			assertRun := func(ctx context.Context, invoker tool.InvokableTool, args, want string) {
				t.Helper()
				out, err := invoker.InvokableRun(ctx, args)
				if err != nil || !strings.Contains(out, want) {
					t.Fatalf("reply %q, error %v, want %q", out, err, want)
				}
			}
			const original = `{"value":"synthetic", "index":1}`
			const reordered = `{"index":1,"value":"synthetic"}`
			assertRun(ctx, guarded, original, "non-persisted MCP response")
			var pendingCancel context.CancelFunc
			var pendingDone chan error
			switch scenario {
			case "completed":
				// A deliberate repeat in the same live run still calls the tool.
				assertRun(ctx, guarded, original, "non-persisted MCP response")
			case "in_flight":
				var callCtx context.Context
				callCtx, pendingCancel = context.WithCancel(ctx)
				defer pendingCancel()
				pendingDone = make(chan error, 1)
				go func() { _, err := guarded.InvokableRun(callCtx, original); pendingDone <- err }()
				select {
				case <-entered:
				case <-ctx.Done():
					t.Fatal("MCP call did not reach server")
				}
				assertRun(ctx, guarded, reordered, `"outcome_uncertain":true`)
			case "remote_error":
				out, callErr := guarded.InvokableRun(ctx, original)
				if callErr != nil || !strings.Contains(out, `"outcome_uncertain":true`) || !strings.Contains(out, `"remote result unknown"`) {
					t.Fatalf("unexpected MCP remote_error output: %q (%v)", out, callErr)
				}
				assertRun(ctx, guarded, reordered, `"previously_attempted":true`)
				events, evErr := a.s.db.Events(a.r.t.ID, 0)
				if evErr != nil {
					t.Fatal(evErr)
				}
				found := false
				for _, ev := range events {
					if ev.Type == "tool_error" && strings.Contains(ev.Message, "remote result unknown") {
						found = true
						break
					}
				}
				if !found {
					t.Fatalf("expected MCP remote error text in task_events, got %+v", events)
				}
			}
			if err := a.s.db.Recover(); err != nil {
				t.Fatal(err)
			}
			resumed, err := a.s.db.Claim(ctx, "b1")
			if err != nil || resumed.ID != a.r.t.ID || resumed.RunID == a.r.t.RunID {
				t.Fatalf("invalid recovery claim: %+v (%v)", resumed, err)
			}
			checkpoint, restored, err := a.s.db.AssistantCheckpoint(resumed.ID)
			if err != nil || !restored || len(checkpoint.Receipts) != 1 {
				t.Fatalf("lost MCP receipt: %+v, restored=%t, err=%v", checkpoint, restored, err)
			}
			if pendingDone != nil {
				pendingCancel()
				if err := <-pendingDone; !errors.Is(err, errFenced) {
					t.Fatalf("old request was not fenced: %v", err)
				}
			}
			// The advertised alias can change with tool-name collisions. The
			// original service/tool identity must still match the saved receipt.
			newRun := &assistantRun{s: a.s, r: &run{t: resumed, ctx: ctx, gen: 1}, restoredActions: checkpoint.Receipts}
			alias := *guarded.info
			alias.Name += "_2"
			resumedTool := &guardedMCPTool{run: newRun, gen: 1, server: cfg, origName: guarded.origName, info: &alias, inner: guarded.inner}
			want := `"completed":true`
			if scenario != "completed" {
				want = `"outcome_uncertain":true`
			}
			assertRun(ctx, resumedTool, reordered, want)
			if calls.Load() != 2 {
				t.Fatalf("duplicate or missing external call: %d requests", calls.Load())
			}
		})
	}
}
