package tasks

import (
	"context"
	"database/sql"
	"encoding/json"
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
	"time"
	"unicode"

	"botora/internal/agent"
	"botora/internal/appsettings"
	"botora/internal/browser"
	"botora/internal/chatgptoauth"
	"botora/internal/i18n"
	"botora/internal/provider"
	"botora/internal/skill"
	"botora/internal/store"
	"botora/internal/workspace"
	"github.com/chromedp/cdproto"
	mcptransport "github.com/mark3labs/mcp-go/client/transport"
	mcpproto "github.com/mark3labs/mcp-go/mcp"
)

func modelFailureCtx(ctx context.Context, err error, fallback string) string {
	return i18n.Localize(i18n.FromContext(ctx), modelFailure(err, fallback))
}

func modelFailure(err error, fallback string) string {
	var oauthErr *chatgptoauth.Error
	var status provider.HTTPError
	var timeout provider.RequestTimeoutError
	switch {
	case errors.Is(err, agent.ErrExceedMaxIterations):
		return "已达到本次任务的模型调用次数上限。请查看已有进度后继续。"
	case errors.As(err, &oauthErr):
		return chatgptOAuthFailure(oauthErr)
	case errors.As(err, &status):
		return modelHTTPFailureError(status)
	case errors.As(err, &timeout):
		stage := "模型请求超过等待时限"
		switch timeout.Stage {
		case provider.StageSendRequest:
			stage = "连接模型接口或发送请求超时"
		case provider.StageWaitResponse:
			stage = "等待模型接口响应超时"
		case provider.StageReadResponse:
			stage = "读取模型回复超时"
		}
		if timeout.Timeout > 0 {
			stage += fmt.Sprintf("（限时 %g 秒）", timeout.Timeout.Round(time.Millisecond).Seconds())
		}
		return stage + "。可在任务过程中查看已完成的步骤。"
	case errors.Is(err, provider.ErrConnection):
		return "模型接口连接失败。请检查模型 API 地址、网络或代理。"
	case errors.Is(err, provider.ErrCoolingDown):
		return provider.ErrCoolingDown.Error()
	case errors.Is(err, provider.ErrReadResponse):
		return "读取模型接口回复中断。请检查模型服务或网络连接。"
	case errors.Is(err, provider.ErrInvalidRequest):
		return "无法构建模型接口请求。请检查 API 地址和模型配置。"
	case errors.Is(err, provider.ErrInvalidResponse):
		return "模型接口返回了无法解析的回复。请检查所选协议是否与接口匹配。"
	case errors.Is(err, provider.ErrInvalidToolCall):
		return "模型返回的工具调用格式无效。可切换到支持工具调用的模型后再试。"
	case errors.Is(err, provider.ErrIncompleteResponse):
		return "模型接口返回的回复不完整。可在任务过程中查看已完成的步骤。"
	case errors.Is(err, provider.ErrEmptyResponse):
		return "模型回复没有正文或工具调用。请检查模型设置，或换一个模型再试。"
	case errors.Is(err, provider.ErrResponseTooLarge):
		return "模型回复超过读取上限。可缩小本轮任务或请求较短的输出。"
	case errors.Is(err, provider.ErrContextBudget):
		return "本轮对话和工具所需的上下文超过了模型预算。可缩短输入、减少附件，或切换到上下文更长的模型。"
	case errors.Is(err, context.DeadlineExceeded):
		return "当前执行步骤超时。可在任务过程中查看最后完成的步骤。"
	default:
		return fallback
	}
}

func chatgptOAuthFailure(err *chatgptoauth.Error) string {
	switch err.Code {
	case "plan_disabled":
		return "当前 ChatGPT 账号未启用套餐调用权限（chatgpt.tokens.use.direct）。请在应用设置 → 模型设置中点击“启用套餐额度”重新授权。"
	case "signed_out":
		return "绑定的 ChatGPT 账号已退出登录。请在应用设置 → 模型设置中重新授权登录。"
	case "account_not_found":
		return "绑定的 ChatGPT 授权账号不存在或已移除。请在应用设置 → 模型设置中重新绑定账号。"
	case "reauth_required", "invalid_grant", "invalid_refresh_token", "token_expired",
		"refresh_token_expired", "refresh_token_invalidated", "refresh_token_reused",
		"invalid_client", "identity_mismatch":
		return "ChatGPT 授权已失效或被撤销，请前往应用设置 → 模型设置重新登录授权。"
	case "oidc_discovery_network":
		return "刷新 ChatGPT 授权时无法连接 OpenAI OIDC 认证服务，请检查网络或代理设置后重试。"
	case "oidc_discovery_timeout":
		return "刷新 ChatGPT 授权时连接或读取 OpenAI OIDC 配置超时，请检查网络或代理设置后重试。"
	case "oidc_discovery_read":
		return "刷新 ChatGPT 授权时读取 OpenAI OIDC 配置响应中断，请稍后重试。"
	case "oidc_discovery_invalid":
		return "OpenAI OIDC 认证配置响应格式无效，请稍后重试。"
	case "oidc_discovery_request":
		return "无法构建 OpenAI OIDC 配置请求，请检查系统配置。"
	case "oidc_discovery_http":
		return chatgptOAuthHTTPFailure(err, "获取 OpenAI OIDC 配置")
	case "jwks_network":
		return "刷新 ChatGPT 授权时无法连接 OpenAI 公钥校验服务，请检查网络或代理设置后重试。"
	case "jwks_timeout":
		return "刷新 ChatGPT 授权时获取 OpenAI 公钥超时，请检查网络或代理设置后重试。"
	case "jwks_read":
		return "刷新 ChatGPT 授权时读取 OpenAI 公钥响应中断，请稍后重试。"
	case "jwks_invalid":
		return "OpenAI 公钥校验响应格式无效，请稍后重试。"
	case "jwks_request":
		return "无法构建 OpenAI 公钥请求，请检查系统配置。"
	case "jwks_http":
		return chatgptOAuthHTTPFailure(err, "获取 OpenAI 公钥")
	case "token_network":
		return "刷新 ChatGPT 访问令牌失败：无法连接 OpenAI 令牌接口，请检查网络或代理设置后重试。"
	case "token_timeout":
		return "刷新 ChatGPT 访问令牌超时：OpenAI 令牌接口未及时响应，请检查网络或代理设置后重试。"
	case "token_read":
		return "刷新 ChatGPT 访问令牌失败：读取 OpenAI 令牌响应中断，请稍后重试。"
	case "token_invalid_response":
		return "刷新 ChatGPT 访问令牌失败：OpenAI 令牌接口返回了无效响应，请稍后重试。"
	case "token_request":
		return "无法构建 OpenAI 令牌刷新请求，请检查系统配置。"
	case "token_http":
		return chatgptOAuthHTTPFailure(err, "刷新 ChatGPT 访问令牌")
	case "invalid_id_token", "id_token_invalid":
		return "OpenAI 返回的身份令牌（ID Token）校验失败，请前往应用设置 → 模型设置重新授权或稍后重试。"
	default:
		if err.Err != nil {
			if nested := modelFailure(err.Err, ""); nested != "" {
				return nested
			}
		}
		return "ChatGPT 授权验证或令牌刷新失败，请稍后重试或在应用设置 → 模型设置中重新授权。"
	}
}

func chatgptOAuthHTTPFailure(err error, action string) string {
	var httpErr provider.HTTPError
	if !errors.As(err, &httpErr) || httpErr.Status <= 0 {
		return action + "失败，请稍后重试。"
	}
	switch {
	case httpErr.Status == http.StatusTooManyRequests:
		return fmt.Sprintf("%s请求过于频繁（HTTP 429），请稍后重试。", action)
	case httpErr.Status >= 500:
		return fmt.Sprintf("%s失败：OpenAI 服务返回 HTTP %d，请稍后重试。", action, httpErr.Status)
	case httpErr.Status == http.StatusUnauthorized || httpErr.Status == http.StatusForbidden:
		return fmt.Sprintf("%s被拒绝（HTTP %d），请前往应用设置 → 模型设置重新登录授权。", action, httpErr.Status)
	default:
		return fmt.Sprintf("%s失败（HTTP %d），请稍后重试或重新登录授权。", action, httpErr.Status)
	}
}

func safeErrorParam(param string) string {
	param = strings.TrimSpace(param)
	if param == "" || len(param) > 48 {
		return ""
	}
	for _, r := range param {
		if !(r >= 'a' && r <= 'z') && !(r >= 'A' && r <= 'Z') && !(r >= '0' && r <= '9') && r != '_' && r != '.' && r != '-' {
			return ""
		}
	}
	return param
}

func modelHTTPFailureError(status provider.HTTPError) string {
	switch status.Code {
	case "subscription_sharing_usage_limit_exceeded":
		return "ChatGPT 订阅套餐额度已达上限（subscription_sharing_usage_limit_exceeded），未自动切换至付费 API。请前往 https://chatgpt.com/settings/usage 查看用量管理，或等待额度恢复后再试。"
	case "subscription_sharing_user_not_eligible", "subscription_sharing_user_unavailable":
		return "当前 ChatGPT 账号或工作区暂不符合订阅额度共享条件（" + status.Code + "）。请前往应用设置检查订阅状态或切换账号。"
	case "subscription_sharing_usage_unavailable":
		return "ChatGPT 订阅额度检查服务暂不可用（HTTP 503），请稍后再试。"
	case "subscription_sharing_unsupported_capability", "subscription_sharing_route_not_supported":
		detail := status.Code
		if p := safeErrorParam(status.Param); p != "" {
			detail += ": " + p
		}
		return fmt.Sprintf("当前模型或请求参数不受 ChatGPT 订阅调用支持（%s），请切换受支持的模型或调整请求后再试。", detail)
	case "subscription_sharing_invalid_user", "chatpass_v2_scope_not_authorized", "chatpass_v2_invalid_authorization_context":
		return fmt.Sprintf("ChatGPT 订阅授权上下文无效或缺少权限（%s）。请在应用设置 → 模型设置中重新登录授权。", status.Code)
	}
	if status.AuthType == provider.AuthTypeChatGPTOAuth {
		switch status.Status {
		case http.StatusUnauthorized:
			return "ChatGPT 授权验证失败（HTTP 401）。请在应用设置 → 模型设置中重新登录授权。"
		case http.StatusForbidden:
			return "当前 ChatGPT 账号无权访问该模型或订阅能力（HTTP 403）。请检查订阅状态或切换模型。"
		case http.StatusTooManyRequests:
			return "ChatGPT 订阅调用触发频率或用量限制（HTTP 429），未自动切换至付费 API。请前往 https://chatgpt.com/settings/usage 查看用量，或稍后再试。"
		}
	}
	return modelHTTPFailure(status.Status)
}

func modelHTTPFailure(status int) string {
	var reason, next string
	switch status {
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		reason, next = "模型接口拒绝了请求参数", "请检查模型 ID、接口协议和模型配置。"
	case http.StatusUnauthorized:
		reason, next = "模型接口身份验证失败", "请检查模型服务的 API Key。"
	case http.StatusForbidden:
		reason, next = "模型接口拒绝访问", "请检查 API Key 的访问权限和所选模型。"
	case http.StatusNotFound:
		reason, next = "模型接口找不到请求的地址或模型", "请检查 API 地址和模型 ID。"
	case http.StatusRequestTimeout:
		reason = "模型接口等待接收请求超时"
	case http.StatusRequestEntityTooLarge:
		reason, next = "模型请求内容超过接口限制", "可缩短输入或减少附件后再试。"
	case http.StatusTooManyRequests:
		reason, next = "模型接口触发频率或用量限制", "请检查服务额度，或稍后再试。"
	case http.StatusBadGateway:
		reason = "模型网关收到无效的上游响应"
	case http.StatusServiceUnavailable, 529:
		reason = "模型服务暂不可用"
	case 522:
		reason = "模型网关连接上游服务超时"
	case http.StatusGatewayTimeout, 524:
		reason = "模型网关等待上游响应超时"
	default:
		reason = "模型接口拒绝请求"
		if status >= 500 && status < 600 {
			reason = "模型服务处理请求时出错"
		}
	}
	if next == "" {
		next = "可在任务过程中查看已完成的步骤。"
	}
	return fmt.Sprintf("%s（HTTP %d）。%s", reason, status, next)
}

// Report only known conditions or leak-free error reasons from tool failures.
// Raw errors can contain paths, command output, upstream response bodies, passwords, or URL secrets.
func toolFailureReason(err error) string {
	var (
		navigation *browser.WorkspaceNavigationError
		cdpErr     *cdproto.Error
		exitErr    *exec.ExitError
		dnsErr     *net.DNSError
		opErr      *net.OpError
		netErr     net.Error
		errno      syscall.Errno
	)
	switch {
	case errors.As(err, &navigation):
		if navigation.HTTPStatus > 0 {
			return fmt.Sprintf("网页导航失败（HTTP %d）", navigation.HTTPStatus)
		}
		switch navigation.Code {
		case "net::ERR_TIMED_OUT", "net::ERR_CONNECTION_TIMED_OUT":
			return "等待网页响应超时"
		case "net::ERR_NAME_NOT_RESOLVED":
			return "无法解析网页域名"
		case "net::ERR_CONNECTION_REFUSED", "net::ERR_CONNECTION_RESET", "net::ERR_CONNECTION_CLOSED":
			return "未能建立或保持网页连接"
		default:
			return "浏览器加载网页失败"
		}
	case errors.As(err, &cdpErr):
		return cdpFailureReason(cdpErr)
	case errors.Is(err, workspace.ErrTextChanged):
		return "文件已被修改，请重新查看后再保存"
	case errors.Is(err, workspace.ErrFile):
		return workspace.ErrFile.Error()
	case errors.Is(err, syscall.ENOTEMPTY):
		return "目录非空，无法删除"
	case errors.Is(err, workspace.ErrFileExists), errors.Is(err, fs.ErrExist):
		return "目标文件或目录已存在"
	case errors.Is(err, fs.ErrNotExist):
		return "找不到目标文件或目录"
	case errors.Is(err, fs.ErrPermission):
		return "没有操作目标文件或目录的权限"
	case errors.Is(err, fs.ErrInvalid):
		return "文件路径或参数无效"
	case errors.Is(err, store.ErrConflict):
		return "状态已变更，请重新读取后再操作"
	case errors.Is(err, sql.ErrNoRows):
		return "未找到对应的记录"
	case errors.Is(err, context.DeadlineExceeded):
		var modelTimeout provider.RequestTimeoutError
		if !errors.As(err, &modelTimeout) {
			return "等待操作完成超时"
		}
	case errors.Is(err, store.ErrSchedule), errors.Is(err, store.ErrRoutineSpec),
		errors.Is(err, store.ErrExtensionIDInUse), errors.Is(err, skill.ErrSkillExists),
		errors.Is(err, appsettings.ErrNoWebsiteLogin), errors.Is(err, ErrWorkspaceUnavailable),
		errors.Is(err, ErrBrowserCapacity), errors.Is(err, ErrControl):
		return err.Error()
	}
	if reason := modelFailure(err, ""); reason != "" {
		return reason
	}
	switch {
	case errors.As(err, &exitErr):
		return fmt.Sprintf("外部命令执行失败（退出码 %d）", exitErr.ExitCode())
	case errors.As(err, &dnsErr):
		return "无法解析目标域名"
	case errors.As(err, &netErr) && netErr.Timeout():
		return "等待网络响应超时"
	case errors.As(err, &opErr):
		if errors.As(opErr, &errno) {
			return errnoFailureReason(errno)
		}
		if opErr.Op != "" {
			return fmt.Sprintf("网络通信失败（%s）", opErr.Op)
		}
		return "网络连接失败"
	case errors.As(err, &errno):
		return errnoFailureReason(errno)
	}
	if safe, ok := safeToolErrorMessage(err); ok {
		return safe
	}
	return "没有收到可用的工具结果"
}

func cdpFailureReason(cdpErr *cdproto.Error) string {
	msg := strings.TrimSpace(cdpErr.Message)
	switch {
	case strings.Contains(msg, "No dialog is showing"):
		return "当前没有打开的浏览器对话框"
	case strings.Contains(msg, "Execution context was destroyed"), strings.Contains(msg, "Cannot find context"):
		return "网页上下文已刷新或切换，请重新观察页面"
	case strings.Contains(msg, "Could not find node"), strings.Contains(msg, "does not belong to the document"), strings.Contains(msg, "Cannot find node"):
		return "页面元素已变化或失效，请重新观察后再操作"
	case strings.Contains(msg, "Session with given id not found"), strings.Contains(msg, "Target closed"), strings.Contains(msg, "No target with given id"):
		return "浏览器标签页已关闭或失去连接"
	}
	if safe, ok := safeDiagnosticText(msg, 120); ok {
		return fmt.Sprintf("浏览器执行操作失败（CDP %d：%s）", cdpErr.Code, safe)
	}
	return fmt.Sprintf("浏览器执行操作失败（CDP 错误码 %d）", cdpErr.Code)
}

func errnoFailureReason(errno syscall.Errno) string {
	switch errno {
	case syscall.EISDIR:
		return "目标路径是目录，不是文件"
	case syscall.ENOTDIR:
		return "路径中包含非目录项"
	case syscall.ENOTEMPTY:
		return "目录非空，无法删除"
	case syscall.EXDEV:
		return "不支持跨设备移动文件或目录"
	case syscall.EBUSY, syscall.ETXTBSY:
		return "目标资源正在被占用"
	case syscall.ENAMETOOLONG:
		return "文件名或路径过长"
	case syscall.ENOSPC:
		return "磁盘剩余空间不足"
	case syscall.EACCES, syscall.EPERM:
		return "没有操作权限"
	case syscall.ECONNREFUSED:
		return "目标连接被拒绝"
	case syscall.ECONNRESET:
		return "网络连接被对端重置"
	case syscall.ETIMEDOUT:
		return "网络或系统操作超时"
	default:
		return fmt.Sprintf("系统操作失败（错误码 %d）", int(errno))
	}
}

func hasDiagnosticLeak(msg string) bool {
	if strings.Contains(msg, "://") || strings.Contains(msg, `:\`) || strings.Contains(msg, `:/`) || strings.Contains(msg, `\\`) || strings.ContainsFunc(msg, unicode.IsControl) {
		return true
	}
	for i := 0; i < len(msg); i++ {
		if msg[i] == '/' && (i == 0 || msg[i-1] == ' ' || msg[i-1] == '\t' || msg[i-1] == '"' || msg[i-1] == '\'' || msg[i-1] == '=') {
			rest := msg[i+1:]
			if idx := strings.IndexByte(rest, '/'); idx > 0 && idx < 48 && !strings.ContainsAny(rest[:idx], " \t") {
				return true
			}
		}
	}
	lower := strings.ToLower(msg)
	for _, needle := range []string{"token=", "password=", "secret=", "api_key=", "apikey=", "authorization="} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

func safeDiagnosticText(msg string, maxRunes int) (string, bool) {
	msg = strings.TrimSpace(msg)
	if msg == "" || hasDiagnosticLeak(msg) {
		return "", false
	}
	return clipHostNotice(msg, maxRunes), true
}

func hasRawSystemError(err error) bool {
	var (
		pathErr    *os.PathError
		linkErr    *os.LinkError
		syscallErr *os.SyscallError
		urlErr     *url.Error
		opErr      *net.OpError
		dnsErr     *net.DNSError
		exitErr    *exec.ExitError
		errno      syscall.Errno
	)
	return errors.As(err, &pathErr) || errors.As(err, &linkErr) || errors.As(err, &syscallErr) ||
		errors.As(err, &urlErr) || errors.As(err, &opErr) || errors.As(err, &dnsErr) ||
		errors.As(err, &exitErr) || errors.As(err, &errno)
}

func safeToolErrorMessage(err error) (string, bool) {
	if err == nil || hasRawSystemError(err) {
		return "", false
	}
	msg, ok := safeDiagnosticText(err.Error(), 200)
	if !ok {
		return "", false
	}
	for _, r := range msg {
		if unicode.Is(unicode.Han, r) {
			return msg, true
		}
	}
	return "", false
}

func (a *assistantRun) reportToolFailure(name, arguments string, err error) {
	if !errors.Is(err, context.Canceled) && !errors.Is(err, errFenced) && !errors.Is(err, errTaskWaiting) {
		var loc i18n.Locale
		if a != nil && a.r != nil {
			loc = i18n.FromContext(a.r.localizedContext())
		}
		a.event("tool_error", i18n.Localize(loc, taskToolLabel(name, arguments)+"失败。"+toolFailureReason(err)))
	}
}

func parseMCPToolErrorText(raw string, err error) (string, bool) {
	const einoMCPPrefix = "failed to call mcp tool, mcp server return error: "
	candidate := strings.TrimSpace(raw)
	if candidate == "" && err != nil {
		if rest, ok := strings.CutPrefix(err.Error(), einoMCPPrefix); ok {
			candidate = strings.TrimSpace(rest)
		}
	}
	if candidate == "" {
		return "", false
	}
	var parsed struct {
		IsError bool `json:"isError"`
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		StructuredContent any `json:"structuredContent"`
	}
	if json.Unmarshal([]byte(candidate), &parsed) != nil || !parsed.IsError {
		return "", false
	}
	var parts []string
	for _, item := range parsed.Content {
		if txt := strings.TrimSpace(item.Text); txt != "" {
			parts = append(parts, txt)
		}
	}
	if len(parts) > 0 {
		return clipHostDescription(strings.Join(parts, "\n"), 1200), true
	}
	if parsed.StructuredContent != nil {
		if b, mErr := json.Marshal(parsed.StructuredContent); mErr == nil && len(b) > 0 {
			return clipHostDescription(string(b), 1200), true
		}
	}
	return "", true
}

func mcpFailureReason(err error) string {
	var (
		dns     *net.DNSError
		network net.Error
		exitErr *exec.ExitError
	)
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, mcpproto.ErrRequestInterrupted), errors.As(err, &network) && network.Timeout():
		return "等待 MCP 服务响应超时"
	case errors.As(err, &dns):
		return "无法解析 MCP 服务域名"
	case errors.As(err, &network):
		return "无法建立或维持 MCP 服务连接"
	case errors.Is(err, fs.ErrNotExist):
		return "找不到 MCP 启动命令或目标文件"
	case errors.Is(err, fs.ErrPermission):
		return "没有启动或访问 MCP 服务的权限"
	case errors.As(err, &exitErr):
		return fmt.Sprintf("MCP 服务进程异常退出（退出码 %d）", exitErr.ExitCode())
	case errors.Is(err, mcptransport.ErrTransportClosed):
		return "MCP 服务连接已关闭"
	case errors.Is(err, mcptransport.ErrSessionTerminated):
		return "MCP 会话已失效，需要重新连接"
	case errors.Is(err, mcptransport.ErrAuthorizationRequired), errors.Is(err, mcptransport.ErrOAuthAuthorizationRequired):
		return "MCP 服务需要身份认证"
	case errors.Is(err, mcptransport.ErrMessageTooLarge):
		return "MCP 服务响应体积超过限制"
	case errors.Is(err, mcptransport.ErrCrossOriginRedirect), errors.Is(err, mcptransport.ErrInsecureRedirect):
		return "MCP 服务端发生了不安全的重定向"
	case errors.Is(err, mcpproto.UnsupportedProtocolVersionError{}):
		return "MCP 服务使用了不兼容的协议版本"
	case errors.Is(err, mcpproto.ErrMethodNotFound):
		return "MCP 服务未找到请求的方法"
	case errors.Is(err, mcpproto.ErrInvalidParams):
		return "MCP 工具参数不符合服务端要求"
	case errors.Is(err, mcpproto.ErrInvalidRequest):
		return "MCP 服务拒绝了无效请求"
	case errors.Is(err, mcpproto.ErrParseError):
		return "MCP 服务端返回了格式无效的 JSON-RPC 消息"
	case errors.Is(err, mcpproto.ErrInternalError):
		return "MCP 服务端内部处理出错"
	case errors.Is(err, mcpproto.ErrResourceNotFound):
		return "MCP 服务找不到请求的资源"
	}
	if mcpText, ok := parseMCPToolErrorText("", err); ok {
		if safe, ok := safeDiagnosticText(mcpText, 120); ok {
			return safe
		}
		return "MCP 工具返回了错误结果"
	}
	if safe, ok := safeToolErrorMessage(err); ok {
		return safe
	}
	if err != nil && !hasRawSystemError(err) {
		if safe, ok := safeDiagnosticText(err.Error(), 120); ok {
			return "MCP 服务返回错误：" + safe
		}
	}
	return "MCP 服务未返回可用结果，请检查服务配置和服务端日志"
}
