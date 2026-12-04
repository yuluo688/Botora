package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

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

// ValidEffort reports whether s is a supported reasoning effort value.
func ValidEffort(s string) bool {
	switch s {
	case "", "none", "minimal", "low", "medium", "high", "xhigh", "max":
		return true
	}
	return false
}

func validEffort(s string) bool {
	return ValidEffort(s)
}

func NormalizeEndpoint(endpoint, protocol string) (string, error) {
	switch protocol {
	case "", "responses":
		return NormalizeResponsesEndpoint(endpoint)
	case "chat_completions":
		return normalizeEndpointWithSuffix(endpoint, "/chat/completions", "请填写以 /v1 或 /chat/completions 结尾的 API 地址")
	case "anthropic":
		return NormalizeAnthropicEndpoint(endpoint)
	case "gemini":
		return NormalizeGeminiEndpoint(endpoint)
	default:
		return "", errors.New("不支持的模型协议")
	}
}

func NewChatCompletions(c Config) (*ChatCompletions, error) {
	if err := validateBaseConfig(&c, "chat_completions", "/chat/completions", "Chat Completions 地址须以 /chat/completions 结尾"); err != nil {
		return nil, err
	}
	if c.IncludeEncryptedReasoning {
		return nil, errors.New("加密推理只支持 Responses 协议")
	}
	return &ChatCompletions{config: c, client: newNoRedirectClient()}, nil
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
func (c *ChatCompletions) request(ctx context.Context, msgs []*schema.Message, stream bool, opts ...model.Option) ([]byte, map[string]bool, error) {
	input := make([]any, 0, len(msgs))
	pending, used := map[string]bool{}, map[string]bool{}
	for _, m := range msgs {
		if m.Role != schema.Tool && len(pending) != 0 {
			return nil, nil, errors.New("上一轮函数调用结果不完整")
		}
		switch m.Role {
		case schema.System, schema.User:
			content, err := inputContent(m, false, c.config.MaxImageBase64Bytes)
			if err != nil {
				return nil, nil, err
			}
			input = append(input, map[string]any{"role": m.Role, "content": content})
		case schema.Assistant:
			item := map[string]any{"role": "assistant", "content": m.Content}
			if len(m.ToolCalls) > 0 {
				calls := make([]any, 0, len(m.ToolCalls))
				for _, call := range m.ToolCalls {
					if call.ID == "" || used[call.ID] {
						return nil, nil, errors.New("重复或空 call_id")
					}
					used[call.ID], pending[call.ID] = true, true
					calls = append(calls, map[string]any{"id": call.ID, "type": "function", "function": map[string]string{"name": call.Function.Name, "arguments": call.Function.Arguments}})
				}
				item["tool_calls"] = calls
			}
			input = append(input, item)
		case schema.Tool:
			if !pending[m.ToolCallID] {
				return nil, nil, errors.New("孤立或重复的函数结果")
			}
			delete(pending, m.ToolCallID)
			input = append(input, map[string]any{"role": "tool", "tool_call_id": m.ToolCallID, "content": m.Content})
		default:
			return nil, nil, errors.New("不支持的消息角色")
		}
	}
	if len(pending) > 0 {
		return nil, nil, errors.New("函数调用结果不完整")
	}
	body := map[string]any{"model": c.config.Model, "messages": input}
	if stream {
		body["stream"] = true
		body["stream_options"] = map[string]bool{"include_usage": true}
	}
	if effort := effectiveReasoningEffort(ctx, c.config.ReasoningEffort); effort != "" {
		body["reasoning_effort"] = effort
	}
	options := model.GetCommonOptions(&model.Options{Tools: c.tools}, opts...)
	allowed := map[string]bool{}
	tools := make([]any, 0, len(options.Tools))
	for _, t := range options.Tools {
		params, err := toolSchemaParameters(t)
		if err != nil {
			return nil, nil, err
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
		return nil, nil, err
	}
	excess := multimodalTextBudget(len(payload), msgs) - toolBudgetDiscount(tools) - (c.ContextWindow() - OutputReserve(c.ContextWindow()))
	if budgeted && excess > 0 {
		if compacted, ok := compactModelInput(msgs, excess); ok {
			return c.request(ctx, compacted, stream, opts...)
		}
		return nil, nil, ErrContextBudget
	}
	return payload, allowed, nil
}

func (c *ChatCompletions) Generate(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	payload, allowed, err := c.request(ctx, msgs, false, opts...)
	if err != nil {
		return nil, err
	}
	data, err := doJSONPost(ctx, c.client, c.config.Endpoint, c.config.APIKey, "Chat Completions", c.config.Timeout, payload)
	if err != nil {
		return nil, err
	}
	return c.decode(ctx, data, allowed)
}

func (c *ChatCompletions) decode(ctx context.Context, data []byte, allowed map[string]bool) (*schema.Message, error) {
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
		Usage json.RawMessage
		Error *struct{ Code string }
	}
	decodeErr := json.Unmarshal(data, &result)
	usage := decodeOpenAIUsage(result.Usage)
	c.config.recordUsage(ctx, usage)
	if decodeErr == nil && result.Error != nil {
		return nil, streamAPIError("Chat Completions", result.Error.Code)
	}
	if decodeErr != nil || len(result.Choices) > 1 {
		return nil, ErrInvalidResponse
	}
	if len(result.Choices) == 0 {
		return nil, ErrEmptyResponse
	}
	choice := result.Choices[0]
	if choice.Message.Role != "assistant" {
		return nil, ErrInvalidResponse
	}
	if choice.Finish != "stop" && choice.Finish != "tool_calls" {
		return nil, ErrIncompleteResponse
	}
	out := schema.AssistantMessage("", nil)
	if choice.Message.Content != nil {
		out.Content = *choice.Message.Content
	}
	seen := map[string]bool{}
	for _, call := range choice.Message.ToolCalls {
		var args map[string]json.RawMessage
		if call.Type != "function" || call.ID == "" || seen[call.ID] || !allowed[call.Function.Name] || json.Unmarshal([]byte(call.Function.Arguments), &args) != nil || args == nil {
			return nil, ErrInvalidToolCall
		}
		seen[call.ID] = true
		out.ToolCalls = append(out.ToolCalls, schema.ToolCall{ID: call.ID, Type: "function", Function: schema.FunctionCall{Name: call.Function.Name, Arguments: call.Function.Arguments}})
	}
	if out.Content == "" && len(out.ToolCalls) == 0 {
		return nil, ErrEmptyResponse
	}
	if usage != nil {
		out.ResponseMeta = &schema.ResponseMeta{Usage: usage}
	}
	return out, nil
}
