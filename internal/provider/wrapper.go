package provider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"strings"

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
	base        model.ToolCallingChatModel
	bound       model.ToolCallingChatModel
	tools       []*schema.ToolInfo
	mapAPIError func(error) (HTTPError, bool)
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
	msg, err := w.Generate(ctx, msgs, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{msg}), nil
}

func toolBudgetDiscount(tools any) int {
	raw, err := json.Marshal(tools)
	if err != nil || len(raw) <= 4 {
		return 0
	}
	// JSON tool schemas are heavy on structural punctuation and terse metadata
	// (~3-5 bytes/token); count them at 1/3 weight so full toolsets fit 16K windows.
	return len(raw) - (len(raw)+2)/3
}

func (w *budgetModel) Generate(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.Message, error) {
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
		if used > window-OutputReserve(window) {
			if compacted, ok := compactToolHistory(msgs); ok {
				return w.Generate(ctx, compacted, opts...)
			}
			return nil, ErrContextBudget
		}
	}

	reqCtx, timing := trackRequest(ctx, w.config.Endpoint, w.protocol)
	if w.config.Timeout > 0 {
		var cancel context.CancelFunc
		reqCtx, cancel = context.WithTimeout(reqCtx, w.config.Timeout)
		defer cancel()
	}

	target := w.bound
	if target == nil {
		target = w.base
	}
	out, err := target.Generate(reqCtx, msgs, opts...)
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
	if w.mapAPIError != nil {
		if httpErr, ok := w.mapAPIError(err); ok && httpErr.Status > 0 {
			timing.failure("http_status", "status", httpErr.Status)
			return httpErr
		}
	}
	if stopped := timing.stopped(ctx, reqCtx, err, w.config.Timeout); stopped != nil {
		return stopped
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
