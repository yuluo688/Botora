package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"botora/internal/appsettings"
	"botora/internal/store"
	"botora/internal/tasks"
	mcpproto "github.com/mark3labs/mcp-go/mcp"
	mcpserver "github.com/mark3labs/mcp-go/server"
)

func TestProtocolsMCPSecretsSkillsAndBotBindings(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	const origin = "http://127.0.0.1:8792"
	settings, opts, err := NewApplicationSettings(db, dir, origin, appsettings.Settings{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	svc := tasks.New(t.Context(), db, nil, opts)
	defer svc.Close()
	h := NewApplication(db, svc, origin, "", settings)

	call := func(method, path, body string, want int, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
		t.Helper()
		w := webCall(h, method, origin, path, body, cookie, csrf)
		if w.Code != want {
			t.Fatalf("%s %s -> %d, want %d: %s", method, path, w.Code, want, w.Body.String())
		}
		return w
	}

	// Setup session.
	w := call("POST", "/api/setup", `{"password":"admin password 123","confirm_password":"admin password 123"}`, 201, nil, "")
	session := w.Result().Cookies()[0]
	var info struct{ CSRF string }
	_ = json.Unmarshal(w.Body.Bytes(), &info)

	// Mock Anthropic & Gemini probe server.
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/models":
			if r.Header.Get("x-api-key") != "anth-secret" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]string{{"id": "claude-sonnet-4-5"}}})
		case r.Method == http.MethodGet && r.URL.Path == "/v1beta/models":
			if r.Header.Get("x-goog-api-key") != "gem-secret" {
				w.WriteHeader(http.StatusForbidden)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"models": []map[string]any{
				{"name": "models/gemini-2.5-flash", "supportedGenerationMethods": []string{"generateContent"}},
			}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer upstream.Close()

	// Probe Anthropic and Gemini.
	probeAnth := call("POST", "/api/settings/provider/test", `{"protocol":"anthropic","endpoint":"`+upstream.URL+`","api_key":"anth-secret"}`, 200, session, info.CSRF)
	if !strings.Contains(probeAnth.Body.String(), "claude-sonnet-4-5") {
		t.Fatalf("unexpected anthropic probe output: %s", probeAnth.Body.String())
	}
	probeGem := call("POST", "/api/settings/provider/test", `{"protocol":"gemini","endpoint":"`+upstream.URL+`","api_key":"gem-secret"}`, 200, session, info.CSRF)
	if !strings.Contains(probeGem.Body.String(), "gemini-2.5-flash") {
		t.Fatalf("unexpected gemini probe output: %s", probeGem.Body.String())
	}

	// Mock MCP server checking secret Authorization header.
	s := mcpserver.NewMCPServer("api-test-mcp", "1.0.0")
	s.AddTool(mcpproto.NewTool("hello_mcp", mcpproto.WithDescription("Say hi")), func(_ context.Context, _ mcpproto.CallToolRequest) (*mcpproto.CallToolResult, error) {
		return mcpproto.NewToolResultText("ok"), nil
	})
	mcpHandler := mcpserver.NewStreamableHTTPServer(s)
	mcpTS := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer secret-mcp-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		mcpHandler.ServeHTTP(w, r)
	}))
	defer mcpTS.Close()

	// Save providers + MCP server in App Settings.
	savePayload := `{
		"revision": 0,
		"providers": [
			{"id":"p_anth","name":"Anthropic","protocol":"anthropic","endpoint":"` + upstream.URL + `","api_key":"anth-secret","models":[{"id":"claude-sonnet-4-5"}]},
			{"id":"p_gem","name":"Gemini","protocol":"gemini","endpoint":"` + upstream.URL + `","api_key":"gem-secret","models":[{"id":"gemini-2.5-flash"}]}
		],
		"default_provider_id": "p_anth",
		"default_model_id": "claude-sonnet-4-5",
		"mcp_servers": [
			{
				"id":"mcp_1",
				"name":"我的MCP",
				"enabled":true,
				"transport":"streamable_http",
				"url":"` + mcpTS.URL + `/mcp",
				"headers":{"Authorization":"Bearer secret-mcp-token"},
				"skip_confirmation":true
			}
		]
	}`
	call("PUT", "/api/settings", savePayload, 200, session, info.CSRF)

	// Verify GET /api/settings redacts secrets while preserving keys and has_headers flag.
	getRes := call("GET", "/api/settings", "", 200, session, info.CSRF)
	if strings.Contains(getRes.Body.String(), "secret-mcp-token") || strings.Contains(getRes.Body.String(), "anth-secret") {
		t.Fatalf("settings leaked secrets: %s", getRes.Body.String())
	}
	if !strings.Contains(getRes.Body.String(), `"has_headers":true`) || !strings.Contains(getRes.Body.String(), `"Authorization":""`) {
		t.Fatalf("expected redacted header keys with has_headers=true: %s", getRes.Body.String())
	}

	// Test saved MCP server even with empty redacted header value passed from UI.
	testMCP := call("POST", "/api/settings/mcp/test", `{"id":"mcp_1","name":"我的MCP","enabled":true,"transport":"streamable_http","url":"`+mcpTS.URL+`/mcp","headers":{"Authorization":""}}`, 200, session, info.CSRF)
	if !strings.Contains(testMCP.Body.String(), `"hello_mcp"`) {
		t.Fatalf("expected discovered hello_mcp tool, got: %s", testMCP.Body.String())
	}

	// Verify saving revision=1 with empty redacted header keeps stored secret intact.
	resavePayload := strings.ReplaceAll(savePayload, `"revision": 0`, `"revision": 1`)
	resavePayload = strings.ReplaceAll(resavePayload, `Bearer secret-mcp-token`, ``)
	call("PUT", "/api/settings", resavePayload, 200, session, info.CSRF)
	testMCP2 := call("POST", "/api/settings/mcp/test", `{"id":"mcp_1","name":"我的MCP","enabled":true,"transport":"streamable_http","url":"`+mcpTS.URL+`/mcp","headers":{"Authorization":""}}`, 200, session, info.CSRF)
	if !strings.Contains(testMCP2.Body.String(), `"hello_mcp"`) {
		t.Fatalf("expected secret preserved across settings save: %s", testMCP2.Body.String())
	}

	// Skills CRUD API.
	call("PUT", "/api/skills/report-helper", `{"name":"report-helper","description":"周报整理技能","enabled":true,"content":"按要点生成周报。"}`, 200, session, info.CSRF)
	listSkills := call("GET", "/api/skills", "", 200, session, info.CSRF)
	if !strings.Contains(listSkills.Body.String(), `"report-helper"`) {
		t.Fatalf("expected report-helper in skills list: %s", listSkills.Body.String())
	}

	// Bind MCP + Skill to Bot b1 via PATCH /api/bots/b1.
	patchBot := call("PATCH", "/api/bots/b1", `{"name":"通用助手","role":"全能帮手","mcp_servers":["mcp_1"],"skills":["report-helper"]}`, 200, session, info.CSRF)
	if !strings.Contains(patchBot.Body.String(), `"mcp_1"`) || !strings.Contains(patchBot.Body.String(), `"report-helper"`) {
		t.Fatalf("bot bindings not persisted: %s", patchBot.Body.String())
	}

	// Delete skill cleanly.
	call("DELETE", "/api/skills/report-helper", "", 200, session, info.CSRF)
}
