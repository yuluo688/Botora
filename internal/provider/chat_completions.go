package provider

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

// ChatCompletions supports the text and function-tool subset of the OpenAI
// compatible Chat Completions protocol. It deliberately does not infer vendor
// specific reasoning parameters or retry failed requests using another protocol.
type ChatCompletions struct {
	config Config
	client *http.Client
	tools  []*schema.ToolInfo
}

func validEffort(s string) bool {
	switch s {
	case "", "none", "minimal", "low", "medium", "high", "xhigh", "max":
		return true
	}
	return false
}

func NormalizeEndpoint(endpoint, protocol string) (string, error) {
	if protocol == "" || protocol == "responses" {
		return NormalizeResponsesEndpoint(endpoint)
	}
	if protocol != "chat_completions" {
		return "", errors.New("不支持的模型协议")
	}
	endpoint = strings.TrimSpace(endpoint)
	u, err := parseResponsesURL(endpoint)
	if err != nil {
		return "", err
	}
	if strings.HasSuffix(u.Path, "/chat/completions") {
		return endpoint, nil
	}
	path := strings.TrimSuffix(u.EscapedPath(), "/")
	if !strings.HasSuffix(path, "/v1") {
		return "", errors.New("请填写以 /v1 或 /chat/completions 结尾的 API 地址")
	}
	path += "/chat/completions"
	u.Path, err = url.PathUnescape(path)
	if err != nil {
		return "", errors.New("API 地址路径格式无效")
	}
	u.RawPath = path
	return u.String(), nil
}

func NewChatCompletions(c Config) (*ChatCompletions, error) {
	if c.Protocol != "chat_completions" {
		return nil, errors.New("模型协议须为 chat_completions")
	}
	u, err := parseResponsesURL(c.Endpoint)
	if err != nil {
		return nil, err
	}
	if !strings.HasSuffix(u.Path, "/chat/completions") {
		return nil, errors.New("Chat Completions 地址须以 /chat/completions 结尾")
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
	if c.IncludeEncryptedReasoning {
		return nil, errors.New("加密推理只支持 Responses 协议")
	}
	if c.Timeout <= 0 {
		c.Timeout = 90 * time.Second
	}
	return &ChatCompletions{config: c, client: &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

func (c *ChatCompletions) ContextWindow() int {
	if c.config.ContextTokens > 0 {
		return c.config.ContextTokens
	}
	return DefaultContextTokens
}
func (c *ChatCompletions) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	n := *c
	n.tools = append([]*schema.ToolInfo(nil), tools...)
	return &n, nil
}
func (c *ChatCompletions) Stream(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	m, err := c.Generate(ctx, msgs, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{m}), nil
}

func (c *ChatCompletions) Generate(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	input := make([]any, 0, len(msgs))
	pending, used := map[string]bool{}, map[string]bool{}
	for _, m := range msgs {
		if m.Role != schema.Tool && len(pending) != 0 {
			return nil, errors.New("上一轮函数调用结果不完整")
		}
		switch m.Role {
		case schema.System, schema.User:
			content, err := inputContent(m, false)
			if err != nil {
				return nil, err
			}
			input = append(input, map[string]any{"role": m.Role, "content": content})
		case schema.Assistant:
			item := map[string]any{"role": "assistant", "content": m.Content}
			if len(m.ToolCalls) > 0 {
				calls := make([]any, 0, len(m.ToolCalls))
				for _, call := range m.ToolCalls {
					if call.ID == "" || used[call.ID] {
						return nil, errors.New("重复或空 call_id")
					}
					used[call.ID], pending[call.ID] = true, true
					calls = append(calls, map[string]any{"id": call.ID, "type": "function", "function": map[string]string{"name": call.Function.Name, "arguments": call.Function.Arguments}})
				}
				item["tool_calls"] = calls
			}
			input = append(input, item)
		case schema.Tool:
			if !pending[m.ToolCallID] {
				return nil, errors.New("孤立或重复的函数结果")
			}
			delete(pending, m.ToolCallID)
			input = append(input, map[string]any{"role": "tool", "tool_call_id": m.ToolCallID, "content": m.Content})
		default:
			return nil, errors.New("不支持的消息角色")
		}
	}
	if len(pending) > 0 {
		return nil, errors.New("函数调用结果不完整")
	}
	body := map[string]any{"model": c.config.Model, "messages": input}
	if c.config.ReasoningEffort != "" {
		body["reasoning_effort"] = c.config.ReasoningEffort
	}
	options := model.GetCommonOptions(&model.Options{Tools: c.tools}, opts...)
	allowed := map[string]bool{}
	tools := make([]any, 0, len(options.Tools))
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
		tools = append(tools, map[string]any{"type": "function", "function": map[string]any{"name": t.Name, "description": t.Desc, "parameters": params}})
		allowed[t.Name] = true
	}
	if len(tools) > 0 {
		body["tools"] = tools
	}
	budgeted, _ := ctx.Value(budgetContextKey{}).(bool)
	if budgeted && c.config.ContextTokens > 0 {
		body["max_completion_tokens"] = OutputReserve(c.ContextWindow())
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	if budgeted && len(payload) > c.ContextWindow()-OutputReserve(c.ContextWindow()) {
		if compacted, ok := compactToolHistory(msgs); ok {
			return c.Generate(ctx, compacted, opts...)
		}
		return nil, ErrContextBudget
	}
	ctx, cancel := context.WithTimeout(ctx, c.config.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.config.Endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.config.APIKey)
	res, err := c.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrConnection
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, HTTPError{Status: res.StatusCode, Protocol: "Chat Completions"}
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, (4<<20)+1))
	if err != nil {
		return nil, errors.New("无法读取模型输出")
	}
	if len(data) > 4<<20 {
		return nil, errors.New("模型输出过大")
	}
	var result struct {
		Choices []struct {
			Finish  string `json:"finish_reason"`
			Message struct {
				Role      string
				Content   *string
				ToolCalls []struct {
					ID, Type string
					Function struct{ Name, Arguments string }
				} `json:"tool_calls"`
			}
		}
		Usage *struct {
			Prompt     int `json:"prompt_tokens"`
			Completion int `json:"completion_tokens"`
			Total      int `json:"total_tokens"`
		}
	}
	if json.Unmarshal(data, &result) != nil || len(result.Choices) != 1 || result.Choices[0].Message.Role != "assistant" {
		return nil, errors.New("Chat Completions 输出非法")
	}
	choice := result.Choices[0]
	if choice.Finish != "stop" && choice.Finish != "tool_calls" {
		return nil, errors.New("Chat Completions 输出未完成")
	}
	out := schema.AssistantMessage("", nil)
	if choice.Message.Content != nil {
		out.Content = *choice.Message.Content
	}
	seen := map[string]bool{}
	for _, call := range choice.Message.ToolCalls {
		var args map[string]json.RawMessage
		if call.Type != "function" || call.ID == "" || seen[call.ID] || !allowed[call.Function.Name] || json.Unmarshal([]byte(call.Function.Arguments), &args) != nil || args == nil {
			return nil, errors.New("Chat Completions 函数调用非法，未执行")
		}
		seen[call.ID] = true
		out.ToolCalls = append(out.ToolCalls, schema.ToolCall{ID: call.ID, Type: "function", Function: schema.FunctionCall{Name: call.Function.Name, Arguments: call.Function.Arguments}})
	}
	if out.Content == "" && len(out.ToolCalls) == 0 {
		return nil, errors.New("模型没有有效的文本或工具调用")
	}
	if result.Usage != nil {
		out.ResponseMeta = &schema.ResponseMeta{Usage: &schema.TokenUsage{PromptTokens: result.Usage.Prompt, CompletionTokens: result.Usage.Completion, TotalTokens: result.Usage.Total}}
	}
	return out, nil
}
