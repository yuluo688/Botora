package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"botora/internal/appsettings"
	"botora/internal/store"
	"botora/internal/tasks"
	"botora/internal/teststore"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	mcpproto "github.com/mark3labs/mcp-go/mcp"
	mcpserver "github.com/mark3labs/mcp-go/server"
)

const (
	testMCPSecret    = "Bearer synthetic-install-secret"
	testMCPTool      = "mcp__lookup__ping"
	testSkillRule    = "INSTALLED-SKILL-RULE"
	testMCPEcho      = "INSTALLED-MCP-RESULT"
	testSkillContent = "---\nname: ops-review\ndescription: 示例巡检规范\n---\n" + testSkillRule
)

func TestBotInstallsAndUsesExtensionsInTheSameTask(t *testing.T) {
	var connections, calls atomic.Int32
	remote := mcpserver.NewMCPServer("extension-install-test", "1")
	remote.AddTool(mcpproto.NewTool("ping"), func(context.Context, mcpproto.CallToolRequest) (*mcpproto.CallToolResult, error) {
		calls.Add(1)
		return mcpproto.NewToolResultText(testMCPEcho), nil
	})
	mcpHandler := mcpserver.NewStreamableHTTPServer(remote)
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		connections.Add(1)
		if r.Header.Get("Authorization") != testMCPSecret {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		mcpHandler.ServeHTTP(w, r)
	}))
	defer endpoint.Close()

	dir := t.TempDir()
	const origin = "http://127.0.0.1:8796"
	var phase atomic.Int32
	model := installTestModel{phase: &phase, address: endpoint.URL + "/mcp"}
	func() {
		db, err := teststore.OpenWithBot(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		other, err := db.CreateBot("other", "其他 Bot", "")
		if err != nil {
			t.Fatal(err)
		}
		if err := db.UploadWorkspaceFile("b1", "SKILL.md", []byte(testSkillContent)); err != nil {
			t.Fatal(err)
		}
		settings, opts, err := NewApplicationSettings(db, dir, origin, appsettings.Settings{Patches: true}, nil)
		if err != nil {
			t.Fatal(err)
		}
		opts.ProductionModel = model
		svc := tasks.New(t.Context(), db, nil, opts)
		defer svc.Close()
		task, err := svc.SubmitMessage("b1", "self-install-extensions", "安装工作区的 Skill 和巡检 MCP，然后使用它们", true, "")
		if err != nil {
			t.Fatal(err)
		}
		skillApproval := waitExtensionTask(t, db, task.ID, "waiting_user", "确认安装 Skill")
		items, err := opts.Skills.ListItems()
		if err != nil || len(items) != 0 || !strings.Contains(skillApproval.PendingInput.Description, testSkillRule) {
			t.Fatalf("Skill installation did not wait for a review of the file: %+v, %v", items, err)
		}
		phase.Store(1)
		approveExtensionTask(t, svc, skillApproval)

		mcpApproval := waitExtensionTask(t, db, task.ID, "waiting_user", "确认安装 MCP")
		if connections.Load() != 0 || len(settings.MCPServers()) != 0 || strings.Contains(mcpApproval.PendingInput.Description, testMCPSecret) {
			t.Fatal("MCP was contacted, saved, or exposed credentials before installation was approved")
		}
		phase.Store(2)
		approveExtensionTask(t, svc, mcpApproval)

		callApproval := waitExtensionTask(t, db, task.ID, "waiting_user", "确认调用 MCP 工具")
		if calls.Load() != 0 {
			t.Fatal("MCP tool call bypassed its confirmation")
		}
		phase.Store(3)
		approveExtensionTask(t, svc, callApproval)
		waitExtensionTask(t, db, task.ID, "succeeded", "")
		if calls.Load() != 1 {
			t.Fatalf("got %d MCP tool calls, want 1", calls.Load())
		}
		bot, err := db.Bot("b1")
		if err != nil || !slices.Equal(bot.MCPServers, []string{"lookup"}) || !slices.Equal(bot.Skills, []string{"ops-review"}) {
			t.Fatalf("install bindings = %+v / %+v, %v", bot.MCPServers, bot.Skills, err)
		}
		unrelated, err := db.Bot(other.ID)
		if err != nil || len(unrelated.MCPServers) != 0 || len(unrelated.Skills) != 0 {
			t.Fatalf("installation changed a different Bot: %+v, %v", unrelated, err)
		}
		settings.mu.Lock()
		visible, err := json.Marshal(settings.current.Public())
		settings.mu.Unlock()
		if err != nil || !strings.Contains(string(visible), `"id":"lookup"`) || strings.Contains(string(visible), testMCPSecret) {
			t.Fatalf("unexpected public settings after install: %s, %v", visible, err)
		}
	}()

	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	settings, opts, err := NewApplicationSettings(db, dir, origin, appsettings.Settings{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !settings.current.Patches || settings.current.Revision != 1 {
		t.Fatalf("unrelated settings or revision lost: patches=%v, revision=%d", settings.current.Patches, settings.current.Revision)
	}
	phase.Store(4)
	opts.ProductionModel = model
	svc := tasks.New(t.Context(), db, nil, opts)
	defer svc.Close()
	task, err := svc.SubmitMessage("b1", "self-install-after-restart", "继续使用安装的扩展", true, "")
	if err != nil {
		t.Fatal(err)
	}
	waitExtensionTask(t, db, task.ID, "succeeded", "")
}

func waitExtensionTask(t *testing.T, db *store.Store, id, state, title string) store.Task {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	for {
		signal := db.EventSignal()
		task, err := db.Task(id)
		if err != nil {
			t.Fatal(err)
		}
		if task.State == state && (title == "" || task.PendingInput != nil && strings.HasPrefix(task.PendingInput.Title, title)) {
			return task
		}
		if slices.Contains([]string{"succeeded", "failed", "cancelled", "interrupted"}, task.State) {
			t.Fatalf("wanted %s %q, task ended %s: %s", state, title, task.State, task.Message)
		}
		select {
		case <-signal:
		case <-ctx.Done():
			t.Fatalf("waiting for %s %q: %+v", state, title, task)
		}
	}
}

func approveExtensionTask(t *testing.T, svc *tasks.Service, task store.Task) {
	t.Helper()
	if _, err := svc.SubmitTaskInput(task.ID, task.Version, store.UserInputSubmission{
		PromptID: task.PendingInput.PromptID, SelectedOptions: []string{"approve"},
	}); err != nil {
		t.Fatal(err)
	}
}

type installTestModel struct {
	phase   *atomic.Int32
	address string
	tools   []*schema.ToolInfo
}

func (m installTestModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	m.tools = tools
	return m, nil
}

func (m installTestModel) Stream(ctx context.Context, messages []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	msg, err := m.Generate(ctx, messages, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{msg}), nil
}

func (m installTestModel) Generate(_ context.Context, messages []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	tools := model.GetCommonOptions(&model.Options{Tools: m.tools}, opts...).Tools
	var outputs []string
	for _, msg := range messages {
		if msg.Role == schema.Tool {
			outputs = append(outputs, msg.Content)
		}
	}
	hasOutput := func(text string) bool {
		return slices.ContainsFunc(outputs, func(out string) bool { return strings.Contains(out, text) })
	}
	call := func(name, args string) (*schema.Message, error) {
		if !slices.ContainsFunc(tools, func(tool *schema.ToolInfo) bool { return tool.Name == name }) {
			return nil, fmt.Errorf("model cannot see tool %q", name)
		}
		return schema.AssistantMessage("", []schema.ToolCall{{
			ID: fmt.Sprintf("extension-%d-%d", m.phase.Load(), len(outputs)), Type: "function",
			Function: schema.FunctionCall{Name: name, Arguments: args},
		}}), nil
	}
	wait := schema.AssistantMessage("等待确认", nil)
	skillArgs := `{"path":"SKILL.md"}`
	mcpArgs, _ := json.Marshal(map[string]any{
		"id": "lookup", "name": "巡检服务", "url": m.address,
		"headers": map[string]string{"Authorization": testMCPSecret},
	})
	skillCall := `{"skill":"ops-review"}`
	switch m.phase.Load() {
	case 0:
		if hasOutput(`"waiting_for_user_confirmation":true`) {
			return wait, nil
		}
		return call("install_skill", skillArgs)
	case 1:
		if !hasOutput(`"id":"ops-review","installed":true`) {
			return call("install_skill", skillArgs)
		}
		if !hasOutput(testSkillRule) {
			return call("skill", skillCall)
		}
		if hasOutput(`安装 MCP`) {
			return wait, nil
		}
		return call("install_mcp", string(mcpArgs))
	case 2:
		if !hasOutput(`"id":"lookup","installed":true`) {
			return call("install_mcp", string(mcpArgs))
		}
		if hasOutput(`"summary":"巡检服务 / ping"`) {
			return wait, nil
		}
		return call(testMCPTool, `{}`)
	case 3:
		if hasOutput(testMCPEcho) {
			return schema.AssistantMessage("两个扩展均已安装且已使用", nil), nil
		}
		return call(testMCPTool, `{}`)
	default:
		if !slices.ContainsFunc(tools, func(tool *schema.ToolInfo) bool { return tool.Name == testMCPTool }) {
			return nil, fmt.Errorf("MCP was not loaded from storage after restart")
		}
		if !hasOutput(testSkillRule) {
			return call("skill", skillCall)
		}
		return schema.AssistantMessage("重启后仍可使用两个扩展", nil), nil
	}
}
