// Package provider implements the Responses text/function subset used by BotHub.
package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

type Config struct {
	Endpoint                  string        `json:"endpoint"`
	Model                     string        `json:"model"`
	Protocol                  string        `json:"protocol"`
	APIKey                    string        `json:"-"`
	Timeout                   time.Duration `json:"-"`
	IncludeEncryptedReasoning bool          `json:"include_encrypted_reasoning"`
	ContextTokens             int           `json:"context_tokens,omitempty"`
	ReasoningEffort           string        `json:"reasoning_effort,omitempty"`
}

type Responses struct {
	config Config
	client *http.Client
	tools  []*schema.ToolInfo
}

type HTTPError struct {
	Status   int
	Protocol string
}

func (e HTTPError) Error() string {
	protocol := e.Protocol
	if protocol == "" {
		protocol = "Responses"
	}
	return fmt.Sprintf("%s API 返回 HTTP %d", protocol, e.Status)
}

var ErrConnection = errors.New("Responses API 连接失败")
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
	endpoint = strings.TrimSpace(endpoint)
	u, err := parseResponsesURL(endpoint)
	if err != nil {
		return "", err
	}
	// Preserve explicit endpoints byte for byte (including path escapes) so
	// they continue to match the URL associated with the saved credential.
	if strings.HasSuffix(u.Path, "/responses") {
		return endpoint, nil
	}
	path := strings.TrimSuffix(u.EscapedPath(), "/")
	if strings.HasSuffix(path, "/v1") {
		path += "/responses"
	} else if !strings.HasSuffix(path, "/responses") {
		return "", errors.New("请填写以 /v1 或 /responses 结尾的 API 地址（不支持 /chat/completions）")
	}
	if path != u.EscapedPath() {
		u.Path, err = url.PathUnescape(path)
		if err != nil {
			return "", errors.New("API 地址路径格式无效")
		}
		u.RawPath = path
	}
	return u.String(), nil
}

func NewResponses(c Config) (*Responses, error) {
	if c.Protocol != "responses" {
		return nil, errors.New("模型仅支持显式配置协议 responses")
	}
	u, err := parseResponsesURL(c.Endpoint)
	if err != nil {
		return nil, err
	}
	if !strings.HasSuffix(u.Path, "/responses") {
		return nil, errors.New("Responses API 地址须以 /responses 结尾，例如 https://服务商地址/v1/responses")
	}
	if strings.TrimSpace(c.Model) == "" || strings.TrimSpace(c.APIKey) == "" {
		return nil, errors.New("缺少模型 ID 或 API Key")
	}
	if c.ContextTokens != 0 && (c.ContextTokens < 16384 || c.ContextTokens > 1048576) {
		return nil, errors.New("模型上下文窗口留空，或填写 16384 至 1048576")
	}
	if !validEffort(c.ReasoningEffort) {
		return nil, errors.New("不支持的思考程度")
	}
	if c.Timeout <= 0 {
		c.Timeout = 90 * time.Second
	}
	return &Responses{config: c, client: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (r *Responses) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	n := *r
	n.tools = append([]*schema.ToolInfo(nil), tools...)
	return &n, nil
}
func (r *Responses) Stream(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	m, err := r.Generate(ctx, msgs, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{m}), nil
}

const outputKey = "bothub.responses.raw_output"

func history(msgs []*schema.Message) ([]any, error) {
	input := make([]any, 0, len(msgs))
	pending, used := map[string]bool{}, map[string]bool{}
	for _, m := range msgs {
		if m.Role != schema.Tool && len(pending) > 0 {
			return nil, errors.New("上一轮函数调用结果不完整")
		}
		switch m.Role {
		case schema.System, schema.User:
			content, err := inputContent(m, true)
			if err != nil {
				return nil, err
			}
			input = append(input, map[string]any{"role": m.Role, "content": content})
		case schema.Assistant:
			// Persisted chat replies only keep visible text, not provider's raw
			// reasoning or entire requests. In-run tool output still needs raw items.
			if _, ok := m.Extra[outputKey]; !ok && len(m.ToolCalls) == 0 && m.Content != "" {
				input = append(input, map[string]any{"role": m.Role, "content": m.Content})
				continue
			}
			text, ok := m.Extra[outputKey].(string)
			var raw []json.RawMessage
			if !ok || json.Unmarshal([]byte(text), &raw) != nil {
				return nil, errors.New("缺少原始 Responses 输出项")
			}
			for _, item := range raw {
				input = append(input, item)
			}
			for _, call := range m.ToolCalls {
				if call.ID == "" || used[call.ID] {
					return nil, errors.New("重复或空 call_id")
				}
				used[call.ID] = true
				pending[call.ID] = true
			}
		case schema.Tool:
			if !pending[m.ToolCallID] {
				return nil, errors.New("孤立或重复的函数结果")
			}
			delete(pending, m.ToolCallID)
			input = append(input, map[string]any{"type": "function_call_output", "call_id": m.ToolCallID, "output": m.Content})
		default:
			return nil, errors.New("不支持的消息角色")
		}
	}
	if len(pending) > 0 {
		return nil, errors.New("函数调用结果不完整")
	}
	return input, nil
}

func (r *Responses) Generate(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	input, err := history(msgs)
	if err != nil {
		return nil, err
	}
	body := map[string]any{"model": r.config.Model, "input": input, "store": false}
	if r.config.ReasoningEffort != "" {
		body["reasoning"] = map[string]string{"effort": r.config.ReasoningEffort}
	}
	if r.config.IncludeEncryptedReasoning {
		body["include"] = []string{"reasoning.encrypted_content"}
	}
	options := model.GetCommonOptions(&model.Options{Tools: r.tools}, opts...)
	tools := make([]map[string]any, 0, len(options.Tools))
	allowed := map[string]bool{}
	for _, t := range options.Tools {
		var params any = map[string]any{"type": "object", "properties": map[string]any{}}
		if t.ParamsOneOf != nil {
			s, err := t.ParamsOneOf.ToJSONSchema()
			if err != nil {
				return nil, err
			}
			if s != nil {
				params = s
			}
		}
		tools = append(tools, map[string]any{"type": "function", "name": t.Name, "description": t.Desc, "parameters": params, "strict": false})
		allowed[t.Name] = true
	}
	if len(tools) > 0 {
		body["tools"] = tools
	}
	budgeted, _ := ctx.Value(budgetContextKey{}).(bool)
	if budgeted && r.config.ContextTokens > 0 {
		body["max_output_tokens"] = OutputReserve(r.ContextWindow())
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	// The compatible endpoint may not expose a tokenizer. Count serialized
	// UTF-8 bytes conservatively, including tool definitions and results.
	if budgeted && len(payload) > r.ContextWindow()-OutputReserve(r.ContextWindow()) {
		if compacted, ok := compactToolHistory(msgs); ok {
			return r.Generate(ctx, compacted, opts...)
		}
		return nil, ErrContextBudget
	}
	ctx, cancel := context.WithTimeout(ctx, r.config.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.config.Endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+r.config.APIKey)
	res, err := r.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrConnection
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, HTTPError{Status: res.StatusCode}
	}
	const limit = 4 << 20
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("无法读取 Responses 输出")
	}
	if len(data) > limit {
		return nil, errors.New("Responses 输出过大")
	}
	var response struct {
		Status string
		Output []json.RawMessage
		Usage  *struct {
			Input  int `json:"input_tokens"`
			Output int `json:"output_tokens"`
			Total  int `json:"total_tokens"`
		}
	}
	if json.Unmarshal(data, &response) != nil || response.Status != "completed" || len(response.Output) == 0 {
		return nil, errors.New("Responses 输出非法或未完成")
	}
	out := schema.AssistantMessage("", nil)
	if response.Usage != nil {
		out.ResponseMeta = &schema.ResponseMeta{Usage: &schema.TokenUsage{PromptTokens: response.Usage.Input, CompletionTokens: response.Usage.Output, TotalTokens: response.Usage.Total}}
	}
	seen := map[string]bool{}
	for _, raw := range response.Output {
		var item struct {
			Type, Name, Arguments, Role string
			CallID                      string `json:"call_id"`
			Content                     []struct{ Type, Text string }
		}
		if json.Unmarshal(raw, &item) != nil {
			return nil, errors.New("Responses 输出项非法")
		}
		switch item.Type {
		case "reasoning": // Keep exact raw item for the next stateless request.
		case "message":
			if item.Role != "assistant" {
				return nil, errors.New("Responses 消息角色非法")
			}
			for _, p := range item.Content {
				if p.Type == "output_text" {
					out.Content += p.Text
				} else {
					return nil, errors.New("仅支持文本输出")
				}
			}
		case "function_call":
			var args map[string]json.RawMessage
			if !allowed[item.Name] || item.CallID == "" || seen[item.CallID] || json.Unmarshal([]byte(item.Arguments), &args) != nil || args == nil {
				return nil, errors.New("Responses 函数调用非法，未执行")
			}
			seen[item.CallID] = true
			out.ToolCalls = append(out.ToolCalls, schema.ToolCall{ID: item.CallID, Type: "function", Function: schema.FunctionCall{Name: item.Name, Arguments: item.Arguments}})
		default:
			return nil, errors.New("Responses 输出项超出支持范围")
		}
	}
	if out.Content == "" && len(out.ToolCalls) == 0 {
		return nil, errors.New("Responses 没有有效的文本或工具调用")
	}
	raw, err := json.Marshal(response.Output)
	if err != nil {
		return nil, err
	}
	out.Extra = map[string]any{outputKey: string(raw)}
	return out, nil
}
