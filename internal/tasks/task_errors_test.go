package tasks

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"botora/internal/agent"
	"botora/internal/chatgptoauth"
	"botora/internal/mcp"
	"botora/internal/provider"
	"botora/internal/store"
	"botora/internal/workspace"
	"github.com/chromedp/cdproto"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
	mcpproto "github.com/mark3labs/mcp-go/mcp"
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

	// Safe domain errors should be reported clearly with proper tool labels, while
	// raw system/path/URL errors continue to fall back without leaking internals.
	clickTool := newGatedMapTool(a, 1, "click_browser_workspace", "Click", map[string]string{"observation_id": "id", "x": "x", "y": "y"}, func(context.Context, map[string]string) (any, error) {
		return nil, errors.New("页面或控件已变化，请重新观察后再操作")
	}).(tool.InvokableTool)
	if _, err := clickTool.InvokableRun(t.Context(), `{"observation_id":"o1","x":10,"y":20}`); err != nil {
		t.Fatal(err)
	}
	winTool := newGatedTool(a, 1, "host_windows", "Windows", func(context.Context, hostWindowsInput) (any, error) {
		return nil, errors.New("未找到匹配的桌面窗口")
	}).(tool.InvokableTool)
	if _, err := winTool.InvokableRun(t.Context(), `{"action":"focus","title":"Missing"}`); err != nil {
		t.Fatal(err)
	}
	leakyTool := newGatedTool(a, 1, "host_write", "Write", func(context.Context, hostWriteInput) (any, error) {
		return nil, fmt.Errorf("写入失败 %s: %w", `C:\Users\secret.txt`, &os.PathError{Op: "open", Path: `C:\Users\secret.txt`, Err: errors.New("access violation")})
	}).(tool.InvokableTool)
	if _, err := leakyTool.InvokableRun(t.Context(), `{"path":"a","content":"b"}`); err != nil {
		t.Fatal(err)
	}
	events, err = a.s.db.Events(a.r.t.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	var clickMsg, winMsg, leakyMsg bool
	for _, ev := range events {
		if ev.Type != "tool_error" {
			continue
		}
		if strings.Contains(ev.Message, "secret.txt") || strings.Contains(ev.Message, `C:\Users`) {
			t.Fatalf("event leaked path: %q", ev.Message)
		}
		clickMsg = clickMsg || ev.Message == "点击浏览器页面控件失败。页面或控件已变化，请重新观察后再操作"
		winMsg = winMsg || ev.Message == "处理宿主机窗口失败。未找到匹配的桌面窗口"
		leakyMsg = leakyMsg || ev.Message == "写入宿主机文件失败。没有收到可用的工具结果"
	}
	if !clickMsg || !winMsg || !leakyMsg {
		t.Fatalf("unexpected tool_error events: %+v", events)
	}
}

func TestExitCodeHelper(t *testing.T) {
	if os.Getenv("BOTORA_TEST_EXIT_HELPER") == "1" {
		os.Exit(7)
	}
}

func TestToolFailureReasonPreservesSafeErrorsAndClassifiesProtocols(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestExitCodeHelper$")
	cmd.Env = append(os.Environ(), "BOTORA_TEST_EXIT_HELPER=1")
	exitErr := cmd.Run()
	if exitErr == nil {
		t.Fatal("expected helper process non-zero exit")
	}

	cases := []struct {
		name string
		err  error
		want string
	}{
		{"cdp dialog missing", &cdproto.Error{Code: -32000, Message: "No dialog is showing"}, "当前没有打开的浏览器对话框"},
		{"cdp node detached", &cdproto.Error{Code: -32000, Message: "Node with given id does not belong to the document"}, "页面元素已变化或失效，请重新观察后再操作"},
		{"cdp safe message", &cdproto.Error{Code: -32602, Message: "Invalid parameters"}, "浏览器执行操作失败（CDP -32602：Invalid parameters）"},
		{"cdp leaky message strips path", &cdproto.Error{Code: -32000, Message: "failed reading /private/secret-key.txt"}, "浏览器执行操作失败（CDP 错误码 -32000）"},
		{"fs invalid", fs.ErrInvalid, "文件路径或参数无效"},
		{"store conflict", store.ErrConflict, "状态已变更，请重新读取后再操作"},
		{"sql no rows", sql.ErrNoRows, "未找到对应的记录"},
		{"workspace errfile", workspace.ErrFile, workspace.ErrFile.Error()},
		{"dns error", &net.DNSError{Err: "no such host", Name: "secret.internal"}, "无法解析目标域名"},
		{"net op error", &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("broken")}, "网络通信失败（dial）"},
		{"errno eisdir", syscall.EISDIR, "目标路径是目录，不是文件"},
		{"errno enotempty", syscall.ENOTEMPTY, "目录非空，无法删除"},
		{"exec exit code", exitErr, "外部命令执行失败（退出码 7）"},
		{"safe chinese with slashes", errors.New("未知的窗口操作，仅支持 list/focus/minimize"), "未知的窗口操作，仅支持 list/focus/minimize"},
		{"unix path rejected", errors.New("读取 /private/secret-key.txt 失败"), "没有收到可用的工具结果"},
		{"url secret rejected", errors.New("请求 https://example.invalid/mcp?token=abc 失败"), "没有收到可用的工具结果"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := toolFailureReason(tc.err)
			if got != tc.want {
				t.Fatalf("toolFailureReason(%v) = %q, want %q", tc.err, got, tc.want)
			}
			if strings.Contains(got, "secret") || strings.Contains(got, "token=abc") {
				t.Fatalf("toolFailureReason leaked sensitive string: %q", got)
			}
		})
	}

	rpcDetails := mcpproto.JSONRPCErrorDetails{Code: -32001, Message: "Tool disabled"}
	mcpCases := []struct {
		name string
		err  error
		want string
	}{
		{"missing binary", fs.ErrNotExist, "找不到 MCP 启动命令或目标文件"},
		{"invalid params", mcpproto.ErrInvalidParams, "MCP 工具参数不符合服务端要求"},
		{"jsonrpc details", rpcDetails.AsError(), "MCP 服务返回错误：Tool disabled"},
		{"process exit", exitErr, "MCP 服务进程异常退出（退出码 7）"},
		{"safe chinese error", errors.New("MCP 请求地址与配置的服务源不一致"), "MCP 请求地址与配置的服务源不一致"},
	}
	for _, tc := range mcpCases {
		t.Run("mcp/"+tc.name, func(t *testing.T) {
			if got := mcpFailureReason(tc.err); got != tc.want {
				t.Fatalf("mcpFailureReason(%v) = %q, want %q", tc.err, got, tc.want)
			}
		})
	}
}

func TestModelFailureChatGPTOAuthAndQuotaErrors(t *testing.T) {
	for _, tc := range []struct {
		name      string
		err       error
		want      string
		transient bool
	}{
		{
			name:      "quota exceeded",
			err:       provider.HTTPError{Status: http.StatusTooManyRequests, Protocol: "Responses", Code: "subscription_sharing_usage_limit_exceeded", AuthType: provider.AuthTypeChatGPTOAuth},
			want:      "chatgpt.com/settings/usage",
			transient: false,
		},
		{
			name:      "not eligible",
			err:       provider.HTTPError{Status: http.StatusForbidden, Protocol: "Responses", Code: "subscription_sharing_user_not_eligible", AuthType: provider.AuthTypeChatGPTOAuth},
			want:      "不符合订阅额度共享条件",
			transient: false,
		},
		{
			name:      "unsupported param",
			err:       provider.HTTPError{Status: http.StatusBadRequest, Protocol: "Responses", Code: "subscription_sharing_unsupported_capability", Param: "max_output_tokens", AuthType: provider.AuthTypeChatGPTOAuth},
			want:      "max_output_tokens",
			transient: false,
		},
		{
			name:      "usage unavailable transient",
			err:       provider.HTTPError{Status: http.StatusServiceUnavailable, Protocol: "Responses", Code: "subscription_sharing_usage_unavailable", AuthType: provider.AuthTypeChatGPTOAuth},
			want:      "暂不可用（HTTP 503）",
			transient: true,
		},
		{
			name:      "plan disabled",
			err:       &chatgptoauth.Error{Code: "plan_disabled"},
			want:      "启用套餐额度",
			transient: false,
		},
		{
			name:      "reauth required",
			err:       &chatgptoauth.Error{Code: "reauth_required"},
			want:      "重新登录授权",
			transient: false,
		},
		{
			name:      "oidc discovery network",
			err:       &chatgptoauth.Error{Code: "oidc_discovery_network", Err: provider.ErrConnection},
			want:      "OpenAI OIDC 认证服务",
			transient: true,
		},
		{
			name:      "oidc discovery timeout",
			err:       &chatgptoauth.Error{Code: "oidc_discovery_timeout", Err: provider.RequestTimeoutError{Stage: provider.StageSendRequest}},
			want:      "OIDC 配置超时",
			transient: true,
		},
		{
			name:      "oidc discovery http 503",
			err:       &chatgptoauth.Error{Code: "oidc_discovery_http", Err: provider.HTTPError{Status: http.StatusServiceUnavailable, AuthType: provider.AuthTypeChatGPTOAuth}},
			want:      "HTTP 503",
			transient: true,
		},
		{
			name:      "jwks read interrupted",
			err:       &chatgptoauth.Error{Code: "jwks_read", Err: provider.ErrReadResponse},
			want:      "公钥响应中断",
			transient: true,
		},
		{
			name:      "token network",
			err:       &chatgptoauth.Error{Code: "token_network", Err: provider.ErrConnection},
			want:      "无法连接 OpenAI 令牌接口",
			transient: true,
		},
		{
			name:      "token timeout",
			err:       &chatgptoauth.Error{Code: "token_timeout", Err: provider.RequestTimeoutError{Stage: provider.StageSendRequest}},
			want:      "刷新 ChatGPT 访问令牌超时",
			transient: true,
		},
		{
			name:      "token http 503",
			err:       &chatgptoauth.Error{Code: "token_http", Err: provider.HTTPError{Status: http.StatusServiceUnavailable, AuthType: provider.AuthTypeChatGPTOAuth}},
			want:      "HTTP 503",
			transient: true,
		},
		{
			name:      "token http 401",
			err:       &chatgptoauth.Error{Code: "token_http", Err: provider.HTTPError{Status: http.StatusUnauthorized, AuthType: provider.AuthTypeChatGPTOAuth}},
			want:      "HTTP 401",
			transient: false,
		},
		{
			name:      "token invalid response",
			err:       &chatgptoauth.Error{Code: "token_invalid_response", Err: provider.ErrInvalidResponse},
			want:      "无效响应",
			transient: false,
		},
		{
			name:      "invalid id token",
			err:       &chatgptoauth.Error{Code: "invalid_id_token", Err: provider.ErrInvalidResponse},
			want:      "ID Token",
			transient: false,
		},
		{
			name:      "unknown oauth error redacts secret",
			err:       &chatgptoauth.Error{Code: "unmapped_code", Message: "secret http://127.0.0.1/key?token=abc", Err: errors.New("sk-live-secret")},
			want:      "ChatGPT 授权验证或令牌刷新失败",
			transient: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := modelFailure(tc.err, "fallback")
			if got == "fallback" {
				t.Fatalf("modelFailure(%v) fell back unexpectedly to fallback string", tc.err)
			}
			if !strings.Contains(got, tc.want) {
				t.Fatalf("modelFailure(%v) = %q, want substring %q", tc.err, got, tc.want)
			}
			for _, leaked := range []string{"sk-live-secret", "127.0.0.1", "token=abc"} {
				if strings.Contains(got, leaked) {
					t.Fatalf("modelFailure(%v) leaked sensitive %q in %q", tc.err, leaked, got)
				}
			}
			if provider.IsTransient(tc.err) != tc.transient {
				t.Fatalf("provider.IsTransient(%v) = %v, want %v", tc.err, provider.IsTransient(tc.err), tc.transient)
			}
		})
	}
}
