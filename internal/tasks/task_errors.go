package tasks

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"time"

	"botora/internal/browser"
	"botora/internal/provider"
	"botora/internal/workspace"
	"github.com/cloudwego/eino/adk"
	mcpproto "github.com/mark3labs/mcp-go/mcp"
)

func modelFailure(err error, fallback string) string {
	var status provider.HTTPError
	var timeout provider.RequestTimeoutError
	switch {
	case errors.Is(err, adk.ErrExceedMaxIterations):
		return "已达到本次任务的模型调用次数上限。请查看已有进度后继续。"
	case errors.As(err, &status):
		return modelHTTPFailure(status.Status)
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

// Report only known conditions from tool failures. Raw errors can contain
// paths, command output, upstream response bodies, passwords, or URL secrets.
func toolFailureReason(err error) string {
	var navigation *browser.WorkspaceNavigationError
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
	case errors.Is(err, browser.ErrPublicAccessGate):
		return "网站要求登录或验证"
	case errors.Is(err, workspace.ErrTextChanged):
		return "文件已被修改，请重新查看后再保存"
	case errors.Is(err, workspace.ErrFileExists), errors.Is(err, fs.ErrExist):
		return "目标文件或目录已存在"
	case errors.Is(err, fs.ErrNotExist):
		return "找不到目标文件或目录"
	case errors.Is(err, fs.ErrPermission):
		return "没有操作目标文件或目录的权限"
	case errors.Is(err, context.DeadlineExceeded):
		var modelTimeout provider.RequestTimeoutError
		if !errors.As(err, &modelTimeout) {
			return "等待操作完成超时"
		}
	}
	if reason := modelFailure(err, ""); reason != "" {
		return reason
	}
	return "没有收到可用的工具结果"
}

func (a *assistantRun) reportToolFailure(name, arguments string, err error) {
	if !errors.Is(err, context.Canceled) && !errors.Is(err, errFenced) && !errors.Is(err, errTaskWaiting) {
		a.event("tool_error", taskToolLabel(name, arguments)+"失败。"+toolFailureReason(err))
	}
}

func mcpFailureReason(err error) string {
	var dns *net.DNSError
	var network net.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &network) && network.Timeout():
		return "等待 MCP 服务响应超时"
	case errors.As(err, &dns):
		return "无法解析 MCP 服务域名"
	case errors.As(err, &network):
		return "无法建立或维持 MCP 服务连接"
	case errors.Is(err, mcpproto.UnsupportedProtocolVersionError{}):
		return "MCP 服务使用了不兼容的协议版本"
	case errors.Is(err, mcpproto.ErrMethodNotFound):
		return "MCP 服务未找到请求的方法"
	default:
		return "MCP 服务未返回可用结果，请检查服务配置和服务端日志"
	}
}
