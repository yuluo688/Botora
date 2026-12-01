package tasks

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"botora/internal/agent"
	"botora/internal/mcp"
	"botora/internal/provider"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

func TestModelFailureExplainsAndRedactsRequestErrors(t *testing.T) {
	const secret = "https://example.invalid/private?token=hidden"
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"gateway timeout", provider.HTTPError{Status: 524, Protocol: secret}, "模型网关等待上游响应超时（HTTP 524）"},
		{"request timeout", provider.HTTPError{Status: http.StatusRequestTimeout}, "模型接口等待接收请求超时（HTTP 408）"},
		{"rate limit", provider.HTTPError{Status: http.StatusTooManyRequests}, "模型接口触发频率或用量限制（HTTP 429）"},
		{"authentication", provider.HTTPError{Status: http.StatusUnauthorized}, "模型接口身份验证失败（HTTP 401）"},
		{"upstream bad response", provider.HTTPError{Status: http.StatusBadGateway}, "模型网关收到无效的上游响应（HTTP 502）"},
		{"service unavailable", provider.HTTPError{Status: http.StatusServiceUnavailable}, "模型服务暂不可用（HTTP 503）"},
		{"send timeout", provider.RequestTimeoutError{Stage: provider.StageSendRequest, Timeout: 90 * time.Second}, "连接模型接口或发送请求超时（限时 90 秒）"},
		{"response timeout", provider.RequestTimeoutError{Stage: provider.StageWaitResponse}, "等待模型接口响应超时"},
		{"read timeout", provider.RequestTimeoutError{Stage: provider.StageReadResponse}, "读取模型回复超时"},
		{"other step timeout", context.DeadlineExceeded, "当前执行步骤超时"},
		{"connection", provider.ErrConnection, "模型接口连接失败"},
		{"read failure", provider.ErrReadResponse, "读取模型接口回复中断"},
		{"invalid request", provider.ErrInvalidRequest, "无法构建模型接口请求"},
		{"protocol", provider.ErrInvalidResponse, "模型接口返回了无法解析的回复"},
		{"invalid tool call", provider.ErrInvalidToolCall, "模型返回的工具调用格式无效"},
		{"incomplete", provider.ErrIncompleteResponse, "模型接口返回的回复不完整"},
		{"empty", provider.ErrEmptyResponse, "模型回复没有正文或工具调用"},
		{"too large", provider.ErrResponseTooLarge, "模型回复超过读取上限"},
		{"fallback", errors.New(secret), "已停止生成样例"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := fmt.Errorf("model call to %s: %w", secret, tc.err)
			if got := modelFailure(err, "已停止生成样例"); !strings.Contains(got, tc.want) || strings.Contains(got, secret) {
				t.Fatalf("modelFailure() = %q, want %q and no raw error details", got, tc.want)
			}
		})
	}
}

func TestToolDiagnosticEventsDoNotExposePathsOrEndpoints(t *testing.T) {
	a := newTestAssistant(t)
	const privatePath = "/private/secret-key.txt"
	read := newGatedTool(a, 1, "host_read", "Read a file", func(context.Context, hostReadInput) (any, error) {
		return nil, &os.PathError{Op: "open", Path: privatePath, Err: fs.ErrNotExist}
	}).(tool.InvokableTool)
	if _, err := read.InvokableRun(t.Context(), `{"path":"`+privatePath+`"}`); err != nil {
		t.Fatal(err)
	}

	const endpoint = "https://example.invalid/mcp?token=private-value"
	mcpTool := &guardedMCPTool{
		run:    a,
		gen:    1,
		server: mcp.ServerConfig{ID: "test", Name: "测试服务", SkipConfirmation: true},
		info:   &schema.ToolInfo{Name: "mcp__test__status"},
		inner: agent.Tool{Run: func(context.Context, string) (string, error) {
			return "", &url.Error{Op: "Post", URL: endpoint, Err: context.DeadlineExceeded}
		}},
	}
	out, err := mcpTool.InvokableRun(t.Context(), `{}`)
	if err != nil || !strings.Contains(out, "等待 MCP 服务响应超时") || strings.Contains(out, endpoint) {
		t.Fatalf("unexpected MCP tool result: %q (%v)", out, err)
	}

	events, err := a.s.db.Events(a.r.t.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	var readFailure, mcpTimeout bool
	for _, event := range events {
		if event.Type != "tool_error" {
			continue
		}
		if strings.Contains(event.Message, privatePath) || strings.Contains(event.Message, endpoint) {
			t.Fatalf("task event leaked a raw error: %q", event.Message)
		}
		readFailure = readFailure || strings.Contains(event.Message, "读取宿主机文件失败。找不到目标文件或目录")
		mcpTimeout = mcpTimeout || strings.Contains(event.Message, "mcp__test__status") && strings.Contains(event.Message, "等待 MCP 服务响应超时")
	}
	if !readFailure || !mcpTimeout {
		t.Fatalf("missing a safe tool failure event: %+v", events)
	}
}
