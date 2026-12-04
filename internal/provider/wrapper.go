package provider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"strings"

	claudemodel "github.com/cloudwego/eino-ext/components/model/claude"
	geminimodel "github.com/cloudwego/eino-ext/components/model/gemini"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

func prepareWrappedConfig(c *Config, expectedProto, requiredSuffix, suffixErr string) (window, reserve int, err error) {
	if err = validateBaseConfig(c, expectedProto, requiredSuffix, suffixErr); err != nil {
		return 0, 0, err
	}
	if c.IncludeEncryptedReasoning {
		return 0, 0, errors.New("加密推理只支持 Responses 协议")
	}
	window = c.ContextTokens
	if window <= 0 {
		window = DefaultContextTokens
	}
	return window, OutputReserve(window), nil
}

func setURLPath(u *url.URL, escapedPath string) error {
	if escapedPath == u.EscapedPath() {
		return nil
	}
	decoded, err := url.PathUnescape(escapedPath)
	if err != nil {
		return errors.New("API 地址路径格式无效")
	}
	u.Path = decoded
	u.RawPath = escapedPath
	return nil
}

// budgetModel wraps an upstream Eino ToolCallingChatModel with Botora's
// context window budget enforcement, tool binding safety, timeout control,
// and upstream error classification.
type budgetModel struct {
	config      Config
	protocol    string
	maxTokens   int
	base        model.ToolCallingChatModel
	bound       model.ToolCallingChatModel
	tools       []*schema.ToolInfo
	mapAPIError func(error) (HTTPError, bool)
}

func (w *budgetModel) withEffortOptions(ctx context.Context, opts []model.Option) []model.Option {
	effort := effectiveReasoningEffort(ctx, w.config.ReasoningEffort)
	if effort == "" {
		return opts
	}
	var extra model.Option
	var hasExtra bool
	switch w.protocol {
	case "Anthropic":
		if tc := buildAnthropicThinkingConfig(effort, w.maxTokens); tc != nil {
			extra, hasExtra = claudemodel.WithThinkingConfig(tc), true
		}
	case "Gemini":
		if tc := buildGeminiThinkingConfig(w.config.Model, effort); tc != nil {
			extra, hasExtra = geminimodel.WithThinkingConfig(tc), true
		}
	}
	if !hasExtra {
		return opts
	}
	out := make([]model.Option, len(opts)+1)
	copy(out, opts)
	out[len(opts)] = extra
	return out
}

type responseStatusKey struct{}

func (w *budgetModel) requestContext(ctx context.Context) (context.Context, context.CancelFunc, *requestTiming) {
	if w.protocol == "Gemini" {
		ctx = context.WithValue(ctx, responseStatusKey{}, new(HTTPError))
	}
	ctx, timing := trackRequest(ctx, w.config.Endpoint, w.protocol)
	timing.timeout = w.config.Timeout
	ctx, cancel := requestContext(ctx, w.config.Timeout)
	return ctx, cancel, timing
}

func (w *budgetModel) ContextWindow() int {
	if w.config.ContextTokens > 0 {
		return w.config.ContextTokens
	}
	return DefaultContextTokens
}

func (w *budgetModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	next := *w
	next.tools = append([]*schema.ToolInfo(nil), tools...)
	if len(tools) == 0 {
		next.bound = w.base
		return &next, nil
	}
	bound, err := w.base.WithTools(tools)
	if err != nil {
		return nil, err
	}
	next.bound = bound
	return &next, nil
}

func (w *budgetModel) Stream(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	msgs, err := w.fitInput(ctx, msgs, opts...)
	if err != nil {
		return nil, err
	}
	reqCtx, cancel, timing := w.requestContext(ctx)
	source, err := w.target().Stream(reqCtx, msgs, w.withEffortOptions(ctx, opts)...)
	if err != nil {
		err = w.classifyError(ctx, reqCtx, timing, err)
		cancel()
		return nil, err
	}
	reader, writer := schema.Pipe[*schema.Message](1)
	go func() {
		defer writer.Close()
		defer source.Close()
		defer cancel()
		var usage *schema.TokenUsage
		var finish string
		var hasText bool
		var toolChunks []*schema.Message
		for {
			chunk, err := source.Recv()
			if errors.Is(err, io.EOF) {
				if stopped := timing.stopped(ctx, reqCtx, nil); stopped != nil {
					writer.Send(nil, stopped)
				} else {
					out, err := finishWrappedStream(finish, hasText, toolChunks)
					if err == nil {
						w.config.recordUsage(ctx, usage)
						timing.completed()
					}
					writer.Send(out, err)
				}
				return
			}
			if err != nil {
				writer.Send(nil, w.classifyError(ctx, reqCtx, timing, err))
				return
			}
			if chunk == nil {
				continue
			}
			hasText = hasText || chunk.Content != ""
			if meta := chunk.ResponseMeta; meta != nil {
				if meta.FinishReason != "" {
					finish = meta.FinishReason
				}
				if meta.Usage != nil {
					if usage == nil {
						usage = meta.Usage
					} else {
						merged, _ := schema.ConcatMessages([]*schema.Message{
							{ResponseMeta: &schema.ResponseMeta{Usage: usage}}, {ResponseMeta: meta},
						})
						usage = merged.ResponseMeta.Usage
					}
				}
			}
			if len(chunk.ToolCalls) != 0 {
				toolChunks = append(toolChunks, schema.AssistantMessage("", chunk.ToolCalls))
				copy := *chunk
				copy.ToolCalls = nil
				chunk = &copy
			}
			if writer.Send(chunk, nil) {
				return
			}
		}
	}()
	return reader, nil
}

func finishWrappedStream(finish string, hasText bool, toolChunks []*schema.Message) (*schema.Message, error) {
	switch finish {
	case "end_turn", "tool_use", "stop_sequence", "STOP":
	case "", "FINISH_REASON_UNSPECIFIED":
		return nil, errIncompleteStream
	default:
		return nil, ErrIncompleteResponse
	}
	if len(toolChunks) == 0 {
		if !hasText {
			return nil, ErrEmptyResponse
		}
		return schema.AssistantMessage("", nil), nil
	}
	out, err := schema.ConcatMessages(toolChunks)
	if err != nil {
		return nil, ErrInvalidToolCall
	}
	seen := make(map[string]bool, len(out.ToolCalls))
	for i := range out.ToolCalls {
		call := &out.ToolCalls[i]
		if call.Function.Arguments == "" {
			call.Function.Arguments = "{}"
		}
		var args map[string]json.RawMessage
		if call.ID == "" || seen[call.ID] || call.Function.Name == "" || json.Unmarshal([]byte(call.Function.Arguments), &args) != nil || args == nil {
			return nil, ErrInvalidToolCall
		}
		seen[call.ID] = true
	}
	return out, nil
}

func toolBudgetDiscount(tools any) int {
	raw, err := json.Marshal(tools)
	if err != nil || len(raw) <= 4 {
		return 0
	}
	// JSON tool schemas are heavy on structural punctuation and terse metadata
	// (~3-5 bytes/token); count them at 1/4 weight so full toolsets fit 16K windows.
	return len(raw) - (len(raw)+3)/4
}

func (w *budgetModel) fitInput(ctx context.Context, msgs []*schema.Message, opts ...model.Option) ([]*schema.Message, error) {
	if err := validateMessagesImages(msgs, w.config.MaxImageBase64Bytes); err != nil {
		return nil, err
	}
	options := model.GetCommonOptions(&model.Options{Tools: w.tools}, opts...)
	budgeted, _ := ctx.Value(budgetContextKey{}).(bool)
	if budgeted {
		used, err := estimateRequestBytes(msgs, options.Tools)
		if err != nil {
			return nil, err
		}
		if discount := toolBudgetDiscount(options.Tools); discount > 0 {
			used = max(0, used-discount)
		}
		window := w.ContextWindow()
		if excess := used - (window - OutputReserve(window)); excess > 0 {
			if compacted, ok := compactModelInput(msgs, excess); ok {
				return w.fitInput(ctx, compacted, opts...)
			}
			return nil, ErrContextBudget
		}
	}
	return msgs, nil
}

func (w *budgetModel) target() model.ToolCallingChatModel {
	if w.bound == nil {
		return w.base
	}
	return w.bound
}

func (w *budgetModel) Generate(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	msgs, err := w.fitInput(ctx, msgs, opts...)
	if err != nil {
		return nil, err
	}
	reqCtx, cancel, timing := w.requestContext(ctx)
	defer cancel()
	out, err := w.target().Generate(reqCtx, msgs, w.withEffortOptions(ctx, opts)...)
	if err != nil {
		return nil, w.classifyError(ctx, reqCtx, timing, err)
	}
	var usage *schema.TokenUsage
	if out != nil && out.ResponseMeta != nil {
		usage = out.ResponseMeta.Usage
	}
	w.config.recordUsage(ctx, usage)
	if out == nil || (out.Content == "" && len(out.ToolCalls) == 0) {
		timing.failure("empty_output")
		return nil, ErrEmptyResponse
	}
	timing.completed()
	return out, nil
}

func (w *budgetModel) classifyError(ctx, reqCtx context.Context, timing *requestTiming, err error) error {
	if stopped := timing.stopped(ctx, reqCtx, err); stopped != nil {
		return stopped
	}
	if observed, ok := reqCtx.Value(responseStatusKey{}).(*HTTPError); ok && observed.Status != 0 {
		timing.failure("http_status", "status", observed.Status)
		return *observed
	}
	if w.mapAPIError != nil {
		if httpErr, ok := w.mapAPIError(err); ok && httpErr.Status > 0 {
			timing.failure("http_status", "status", httpErr.Status)
			return httpErr
		}
	}
	if RequestStage(timing.stage.Load()) == StageReadResponse {
		if errors.Is(err, io.ErrUnexpectedEOF) || isTransientConnectionError(err) {
			timing.failure("response_read")
			return ErrReadResponse
		}
		timing.failure("response_format")
		return ErrInvalidResponse
	}
	if isTransientConnectionError(err) || isNetworkDialError(err) {
		timing.failure("connection")
		return ErrConnection
	}
	timing.failure("request_format")
	return ErrInvalidRequest
}

func isNetworkDialError(err error) bool {
	if err == nil {
		return false
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		return true
	}
	msg := err.Error()
	return strings.Contains(msg, "connection refused") ||
		strings.Contains(msg, "no such host") ||
		strings.Contains(msg, "connectex:") ||
		strings.Contains(msg, "dial tcp")
}

func estimateRequestBytes(msgs []*schema.Message, tools []*schema.ToolInfo) (int, error) {
	type budgetEnvelope struct {
		Messages []*schema.Message `json:"messages"`
		Tools    []any             `json:"tools,omitempty"`
	}
	env := budgetEnvelope{Messages: msgs}
	if len(tools) > 0 {
		env.Tools = make([]any, 0, len(tools))
		for _, t := range tools {
			if t == nil {
				continue
			}
			params, err := toolSchemaParameters(t)
			if err != nil {
				return 0, err
			}
			env.Tools = append(env.Tools, map[string]any{
				"name":        t.Name,
				"description": t.Desc,
				"parameters":  params,
			})
		}
	}
	payload, err := json.Marshal(env)
	if err != nil {
		return 0, err
	}
	return multimodalTextBudget(len(payload), msgs), nil
}
