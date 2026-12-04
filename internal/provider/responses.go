// Package provider implements the Responses text/function subset used by Botora.
package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

const (
	AuthTypeAPIKey       = "api_key"
	AuthTypeChatGPTOAuth = "chatgpt_oauth"

	OpenAIResponsesEndpoint = "https://api.openai.com/v1/responses"
	OpenAIModelsEndpoint    = "https://api.openai.com/v1/models"
)

// TokenSource supplies bearer tokens and serializes single-flight refreshes on HTTP 401.
type TokenSource interface {
	Token(ctx context.Context) (string, error)
	RefreshOnUnauthorized(ctx context.Context, failedToken string) (string, error)
}

type Config struct {
	Endpoint                  string        `json:"endpoint"`
	Model                     string        `json:"model"`
	Protocol                  string        `json:"protocol"`
	AuthType                  string        `json:"auth_type,omitempty"`
	APIKey                    string        `json:"-"`
	TokenSource               TokenSource   `json:"-"`
	ProviderID                string        `json:"-"`
	ProviderName              string        `json:"-"`
	Timeout                   time.Duration `json:"-"`
	StreamTimeout             time.Duration `json:"-"`
	IncludeEncryptedReasoning bool          `json:"include_encrypted_reasoning"`
	ContextTokens             int           `json:"context_tokens,omitempty"`
	ReasoningEffort           string        `json:"reasoning_effort,omitempty"`
	MaxImageBase64Bytes       int64         `json:"max_image_base64_bytes,omitempty"`
}

type Responses struct {
	config Config
	client *http.Client
	tools  []*schema.ToolInfo
}

type HTTPError struct {
	Status     int
	Protocol   string
	RetryAfter time.Duration
	Code       string
	Param      string
	RequestID  string
	AuthType   string
}

func (e HTTPError) Error() string {
	protocol := e.Protocol
	if protocol == "" {
		protocol = "Responses"
	}
	return fmt.Sprintf("%s API 返回 HTTP %d", protocol, e.Status)
}

// NonRetryableQuotaOrAuth reports errors that must never trigger silent HTTP
// retries or cross-provider billing fallback.
func (e HTTPError) NonRetryableQuotaOrAuth() bool {
	switch e.Code {
	case "subscription_sharing_usage_limit_exceeded",
		"subscription_sharing_user_not_eligible",
		"subscription_sharing_user_unavailable",
		"subscription_sharing_invalid_user",
		"subscription_sharing_unsupported_capability",
		"subscription_sharing_route_not_supported",
		"chatpass_v2_scope_not_authorized",
		"chatpass_v2_invalid_authorization_context",
		"insufficient_quota":
		return true
	}
	return e.AuthType == AuthTypeChatGPTOAuth && (e.Status == http.StatusUnauthorized || e.Status == http.StatusForbidden)
}

var ErrConnection = errors.New("无法连接模型接口")
var ErrContextBudget = errors.New("模型请求超过已配置的上下文预算")

const DefaultContextTokens = 65536

type budgetContextKey struct{}

func WithContextBudget(ctx context.Context) context.Context {
	return context.WithValue(ctx, budgetContextKey{}, true)
}

// WithoutContextBudget is for a separately bounded image-only request; the
// general text-byte budget cannot estimate visual tokens from base64 bytes.
func WithoutContextBudget(ctx context.Context) context.Context {
	return context.WithValue(ctx, budgetContextKey{}, false)
}

func (r *Responses) ContextWindow() int {
	if r.config.ContextTokens > 0 {
		return r.config.ContextTokens
	}
	return DefaultContextTokens
}

func OutputReserve(window int) int { return min(8192, max(4096, window/8)) }

func parseResponsesURL(endpoint string) (*url.URL, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(endpoint, "#") {
		return nil, errors.New("请输入完整 API 地址，不要带用户名、密码、查询参数或 #")
	}
	if u.Scheme != "https" && (u.Scheme != "http" || !net.ParseIP(u.Hostname()).IsLoopback()) {
		return nil, errors.New("模型服务地址须使用 https://；只有本机 IP（如 127.0.0.1）可用 http://")
	}
	return u, nil
}

// NormalizeResponsesEndpoint accepts a service's /v1 base URL in Web settings.
// Explicit endpoints may use any prefix, but must end in /responses.
func NormalizeResponsesEndpoint(endpoint string) (string, error) {
	return normalizeEndpointWithSuffix(endpoint, "/responses", "请填写以 /v1 或 /responses 结尾的 API 地址（不支持 /chat/completions）")
}

func NewResponses(c Config) (*Responses, error) {
	if c.AuthType == AuthTypeChatGPTOAuth && strings.TrimSpace(c.Endpoint) == "" {
		c.Endpoint = OpenAIResponsesEndpoint
	}
	if err := validateBaseConfig(&c, "responses", "/responses", "Responses API 地址须以 /responses 结尾，例如 https://服务商地址/v1/responses"); err != nil {
		return nil, err
	}
	return &Responses{config: c, client: newNoRedirectClient()}, nil
}

func (r *Responses) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	n := *r
	n.tools = append([]*schema.ToolInfo(nil), tools...)
	return &n, nil
}

const outputKey = "botora.responses.raw_output"

func history(msgs []*schema.Message, maxImageBase64Bytes ...int64) ([]any, error) {
	_, input, err := historyForAuth(msgs, false, maxImageBase64Bytes...)
	return input, err
}

func historyForAuth(msgs []*schema.Message, chatGPTOAuth bool, maxImageBase64Bytes ...int64) (string, []any, error) {
	input := make([]any, 0, len(msgs))
	pending, used := map[string]bool{}, map[string]bool{}
	var imgLimit int64
	if len(maxImageBase64Bytes) > 0 {
		imgLimit = maxImageBase64Bytes[0]
	}
	var instructions []string
	leadingSystem := chatGPTOAuth
	for _, m := range msgs {
		if m.Role != schema.Tool && len(pending) > 0 {
			return "", nil, errors.New("上一轮函数调用结果不完整")
		}
		switch m.Role {
		case schema.System:
			content, err := inputContent(m, true, imgLimit)
			if err != nil {
				return "", nil, err
			}
			if chatGPTOAuth {
				if text, ok := content.(string); ok && leadingSystem {
					if trimmed := strings.TrimSpace(text); trimmed != "" {
						instructions = append(instructions, text)
					}
					continue
				}
				leadingSystem = false
				// ChatGPT subscription Responses rejects role="system" in input;
				// non-leading system guidance uses role="developer".
				input = append(input, map[string]any{"role": "developer", "content": content})
				continue
			}
			input = append(input, map[string]any{"role": m.Role, "content": content})
		case schema.User:
			leadingSystem = false
			content, err := inputContent(m, true, imgLimit)
			if err != nil {
				return "", nil, err
			}
			input = append(input, map[string]any{"role": m.Role, "content": content})
		case schema.Assistant:
			leadingSystem = false
			// Persisted chat replies only keep visible text, not provider's raw
			// reasoning or entire requests. In-run tool output still needs raw items.
			if text, ok := m.Extra[outputKey].(string); ok {
				var raw []json.RawMessage
				if json.Unmarshal([]byte(text), &raw) != nil {
					return "", nil, errors.New("原始 Responses 输出项无效")
				}
				for _, item := range raw {
					input = append(input, item)
				}
			} else {
				if m.Content != "" {
					input = append(input, map[string]any{"role": m.Role, "content": m.Content})
				}
				for _, call := range m.ToolCalls {
					input = append(input, map[string]any{"type": "function_call", "call_id": call.ID,
						"name": call.Function.Name, "arguments": call.Function.Arguments})
				}
			}
			for _, call := range m.ToolCalls {
				if call.ID == "" || used[call.ID] {
					return "", nil, errors.New("重复或空 call_id")
				}
				used[call.ID] = true
				pending[call.ID] = true
			}
		case schema.Tool:
			leadingSystem = false
			if !pending[m.ToolCallID] {
				return "", nil, errors.New("孤立或重复的函数结果")
			}
			delete(pending, m.ToolCallID)
			input = append(input, map[string]any{"type": "function_call_output", "call_id": m.ToolCallID, "output": m.Content})
		default:
			return "", nil, errors.New("不支持的消息角色")
		}
	}
	if len(pending) > 0 {
		return "", nil, errors.New("函数调用结果不完整")
	}
	return strings.Join(instructions, "\n\n"), input, nil
}

func (r *Responses) request(ctx context.Context, msgs []*schema.Message, opts ...model.Option) ([]byte, map[string]bool, error) {
	chatGPTOAuth := r.config.AuthType == AuthTypeChatGPTOAuth
	instructions, input, err := historyForAuth(msgs, chatGPTOAuth, r.config.MaxImageBase64Bytes)
	if err != nil {
		return nil, nil, err
	}
	body := map[string]any{"model": r.config.Model, "input": input, "store": false, "stream": true}
	if instructions != "" {
		body["instructions"] = instructions
	}
	if effort := effectiveReasoningEffort(ctx, r.config.ReasoningEffort); effort != "" {
		body["reasoning"] = map[string]string{"effort": effort}
	}
	if r.config.IncludeEncryptedReasoning {
		body["include"] = []string{"reasoning.encrypted_content"}
	}
	options := model.GetCommonOptions(&model.Options{Tools: r.tools}, opts...)
	tools := make([]map[string]any, 0, len(options.Tools))
	allowed := map[string]bool{}
	for _, t := range options.Tools {
		params, err := toolSchemaParameters(t)
		if err != nil {
			return nil, nil, err
		}
		tools = append(tools, map[string]any{"type": "function", "name": t.Name, "description": t.Desc, "parameters": params, "strict": false})
		allowed[t.Name] = true
	}
	if len(tools) > 0 {
		body["tools"] = tools
	}
	budgeted, _ := ctx.Value(budgetContextKey{}).(bool)
	if budgeted && r.config.ContextTokens > 0 && !chatGPTOAuth {
		body["max_output_tokens"] = OutputReserve(r.ContextWindow())
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, nil, err
	}
	// The compatible endpoint may not expose a tokenizer. Count serialized
	// UTF-8 bytes conservatively for messages while weighting dense JSON tool schemas.
	excess := multimodalTextBudget(len(payload), msgs) - toolBudgetDiscount(tools) - (r.ContextWindow() - OutputReserve(r.ContextWindow()))
	if budgeted && excess > 0 {
		if compacted, ok := compactModelInput(msgs, excess); ok {
			return r.request(ctx, compacted, opts...)
		}
		return nil, nil, ErrContextBudget
	}
	return payload, allowed, nil
}

func (r *Responses) Generate(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	payload, allowed, err := r.request(ctx, msgs, opts...)
	if err != nil {
		return nil, err
	}
	data, err := doModelPostWithAuth(ctx, r.client, r.config, "Responses", payload, modelResponseReader{
		accept:        "text/event-stream, application/json",
		streamTimeout: r.config.StreamTimeout,
		read:          func(res *http.Response) ([]byte, error) { return readResponsesResponseWithAuth(res, r.config.AuthType) },
	})
	if err != nil && len(data) == 0 {
		return nil, err
	}
	message, decodeErr := r.decode(ctx, data, allowed)
	if err != nil {
		return nil, err
	}
	return message, decodeErr
}

func (r *Responses) decode(ctx context.Context, data []byte, allowed map[string]bool) (*schema.Message, error) {
	var response struct {
		Status string
		Output []json.RawMessage
		Usage  json.RawMessage
		Error  json.RawMessage
	}
	decodeErr := json.Unmarshal(data, &response)
	usage := decodeOpenAIUsage(response.Usage)
	r.config.recordUsage(ctx, usage)
	if decodeErr == nil && len(response.Error) != 0 && string(response.Error) != "null" {
		var apiError struct {
			Code  string `json:"code"`
			Param string `json:"param"`
		}
		if json.Unmarshal(response.Error, &apiError) == nil && apiError.Code != "" {
			return nil, streamAPIErrorWithAuth("Responses", r.config.AuthType, apiError.Code, apiError.Param)
		}
	}
	if decodeErr != nil || response.Status == "" {
		slog.Warn("responses decode invalid header", "auth_type", r.config.AuthType, "status", response.Status, "data_len", len(data), "keys", jsonObjectKeys(data), "error", decodeErr)
		return nil, ErrInvalidResponse
	}
	if response.Status != "completed" {
		return nil, ErrIncompleteResponse
	}
	if len(response.Output) == 0 {
		return nil, ErrEmptyResponse
	}
	out := schema.AssistantMessage("", nil)
	if usage != nil {
		out.ResponseMeta = &schema.ResponseMeta{Usage: usage}
	}
	seen := map[string]bool{}
	for idx, raw := range response.Output {
		var item struct {
			Type, Name, Arguments, Role string
			CallID                      string `json:"call_id"`
			Content                     []struct{ Type, Text string }
		}
		if err := json.Unmarshal(raw, &item); err != nil {
			slog.Warn("responses output item unmarshal failed", "auth_type", r.config.AuthType, "index", idx, "keys", jsonObjectKeys(raw), "error", err)
			return nil, ErrInvalidResponse
		}
		switch item.Type {
		case "reasoning": // Keep exact raw item for the next stateless request.
		case "message":
			if item.Role != "assistant" {
				slog.Warn("responses message unexpected role", "auth_type", r.config.AuthType, "index", idx, "role", item.Role)
				return nil, ErrInvalidResponse
			}
			for pIdx, p := range item.Content {
				if p.Type == "output_text" {
					out.Content += p.Text
				} else {
					slog.Warn("responses message unsupported content type", "auth_type", r.config.AuthType, "index", idx, "part_index", pIdx, "part_type", p.Type)
					return nil, ErrInvalidResponse
				}
			}
		case "function_call":
			var args map[string]json.RawMessage
			if !allowed[item.Name] || item.CallID == "" || seen[item.CallID] || json.Unmarshal([]byte(item.Arguments), &args) != nil || args == nil {
				return nil, ErrInvalidToolCall
			}
			seen[item.CallID] = true
			out.ToolCalls = append(out.ToolCalls, schema.ToolCall{ID: item.CallID, Type: "function", Function: schema.FunctionCall{Name: item.Name, Arguments: item.Arguments}})
		default:
			slog.Warn("responses output unsupported item type", "auth_type", r.config.AuthType, "index", idx, "item_type", item.Type, "keys", jsonObjectKeys(raw))
			return nil, ErrInvalidResponse
		}
	}
	if out.Content == "" && len(out.ToolCalls) == 0 {
		return nil, ErrEmptyResponse
	}
	raw, err := json.Marshal(response.Output)
	if err != nil {
		return nil, err
	}
	out.Extra = map[string]any{outputKey: string(raw)}
	return out, nil
}

func jsonObjectKeys(raw []byte) []string {
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) != nil || len(obj) == 0 {
		return nil
	}
	keys := make([]string, 0, len(obj))
	for k := range obj {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
