package mcp

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/cloudwego/eino/components/tool"
	mcpproto "github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

func TestInstallConnectStdio(t *testing.T) {
	const childMode = "TEST_BOTORA_STDIO_MCP"
	if os.Getenv(childMode) == "serve" {
		// A launcher may emit more diagnostic output than fits in a pipe.
		_, _ = fmt.Fprint(os.Stderr, strings.Repeat(".", 128<<10))
		srv := server.NewMCPServer("stdio-install-test", "1")
		srv.AddTool(mcpproto.NewTool("ping"), func(context.Context, mcpproto.CallToolRequest) (*mcpproto.CallToolResult, error) {
			return mcpproto.NewToolResultText("pong over stdio"), nil
		})
		if err := server.ServeStdio(srv); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	conn, err := ConnectForInstall(t.Context(), ServerConfig{
		ID: "stdio-install", Name: "Stdio fixture", Enabled: true, Transport: TransportStdio,
		Command: executable, Args: []string{"-test.run=^TestInstallConnectStdio$"}, Env: map[string]string{childMode: "serve"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if len(conn.Tools) != 1 {
		t.Fatalf("discovered %d tools, want 1", len(conn.Tools))
	}
	out, err := conn.Tools[0].(tool.InvokableTool).InvokableRun(t.Context(), `{}`)
	if err != nil || !strings.Contains(out, "pong over stdio") {
		t.Fatalf("stdio output = %q, %v", out, err)
	}
}

func TestValidateServerConfigAndSafeNames(t *testing.T) {
	if err := NormalizeAndValidate(&ServerConfig{
		ID:        "bad_srv",
		Name:      "Bad",
		Transport: "unknown",
	}); err == nil {
		t.Fatal("expected unsupported transport error")
	}

	if err := NormalizeAndValidate(&ServerConfig{
		ID:        "bad_http",
		Name:      "Bad HTTP",
		Transport: TransportStreamableHTTP,
		URL:       "ftp://example.com/mcp",
	}); err == nil {
		t.Fatal("expected invalid URL scheme error")
	}

	if err := NormalizeAndValidate(&ServerConfig{
		ID:        "bad_stdio",
		Name:      "Bad Stdio",
		Transport: TransportStdio,
	}); err == nil {
		t.Fatal("expected empty stdio command error")
	}

	used := map[string]bool{}
	first := UniqueSafeToolName("server.alpha", "search", used)
	second := UniqueSafeToolName("server.alpha", "search", used)
	if first == second || len(first) > 64 || len(second) > 64 {
		t.Fatalf("expected unique <=64 char safe names, got %q and %q", first, second)
	}
}

func TestConnectStreamableHTTPAndSSE(t *testing.T) {
	makeMCPServer := func() *server.MCPServer {
		s := server.NewMCPServer("test-mcp", "1.0.0")
		s.AddTool(
			mcpproto.NewTool("echo_upper",
				mcpproto.WithDescription("Return uppercase greeting"),
				mcpproto.WithString("name", mcpproto.Required()),
			),
			func(_ context.Context, req mcpproto.CallToolRequest) (*mcpproto.CallToolResult, error) {
				args := req.GetArguments()
				name, _ := args["name"].(string)
				return mcpproto.NewToolResultText("HELLO:" + strings.ToUpper(name)), nil
			},
		)
		return s
	}

	t.Run("streamable_http", func(t *testing.T) {
		httpSrv := server.NewStreamableHTTPServer(makeMCPServer())
		ts := httptest.NewServer(httpSrv)
		defer ts.Close()

		cfg := ServerConfig{
			ID:        "srv1",
			Name:      "Test Streamable",
			Enabled:   true,
			Transport: TransportStreamableHTTP,
			URL:       ts.URL + "/mcp",
		}
		summaries, _, err := TestServer(t.Context(), cfg)
		if err != nil {
			t.Fatalf("TestServer streamable_http failed: %v", err)
		}
		if len(summaries) != 1 || summaries[0].Name != "echo_upper" {
			t.Fatalf("unexpected summaries: %+v", summaries)
		}

		conn, err := Connect(t.Context(), cfg)
		if err != nil {
			t.Fatalf("Connect streamable_http failed: %v", err)
		}
		defer conn.Close()

		invokable, ok := conn.Tools[0].(tool.InvokableTool)
		if !ok {
			t.Fatal("expected eino tool.InvokableTool")
		}
		out, err := invokable.InvokableRun(t.Context(), `{"name":"bot"}`)
		if err != nil {
			t.Fatalf("InvokableRun failed: %v", err)
		}
		if !strings.Contains(out, "HELLO:BOT") {
			t.Fatalf("unexpected MCP tool output: %q", out)
		}
	})

	t.Run("sse", func(t *testing.T) {
		sseSrv := server.NewSSEServer(makeMCPServer())
		ts := httptest.NewServer(sseSrv)
		defer ts.Close()

		cfg := ServerConfig{
			ID:        "srv2",
			Name:      "Test SSE",
			Enabled:   true,
			Transport: TransportSSE,
			URL:       ts.URL + "/sse",
		}
		summaries, _, err := TestServer(t.Context(), cfg)
		if err != nil {
			t.Fatalf("TestServer sse failed: %v", err)
		}
		if len(summaries) != 1 || summaries[0].Name != "echo_upper" {
			t.Fatalf("unexpected SSE summaries: %+v", summaries)
		}
	})
}
