package agent

import (
	"context"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

type LiveOutput struct {
	Reset bool
	Text  string
	Tool  string
}

type liveOutputKey struct{}

func WithLiveOutput(ctx context.Context, fn func(LiveOutput)) context.Context {
	return context.WithValue(ctx, liveOutputKey{}, fn)
}

type liveModel struct {
	model.ToolCallingChatModel
	emit func(LiveOutput)
}

func (m liveModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	bound, err := m.ToolCallingChatModel.WithTools(tools)
	if err != nil {
		return nil, err
	}
	m.ToolCallingChatModel = bound
	return m, nil
}

func (m liveModel) Stream(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	m.emit(LiveOutput{Reset: true})
	stream, err := m.ToolCallingChatModel.Stream(ctx, msgs, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderWithConvert(stream, func(msg *schema.Message) (*schema.Message, error) {
		if msg != nil && msg.Content != "" && ctx.Err() == nil {
			m.emit(LiveOutput{Text: msg.Content})
		}
		return msg, nil
	}), nil
}

type liveToolMiddleware struct {
	adk.BaseChatModelAgentMiddleware
	emit func(LiveOutput)
}

func (m *liveToolMiddleware) WrapInvokableToolCall(_ context.Context, next adk.InvokableToolCallEndpoint, toolCtx *adk.ToolContext) (adk.InvokableToolCallEndpoint, error) {
	return func(ctx context.Context, args string, opts ...tool.Option) (string, error) {
		m.emit(LiveOutput{Tool: toolCtx.Name})
		return next(ctx, args, opts...)
	}, nil
}

func (m *liveToolMiddleware) WrapStreamableToolCall(_ context.Context, next adk.StreamableToolCallEndpoint, toolCtx *adk.ToolContext) (adk.StreamableToolCallEndpoint, error) {
	return func(ctx context.Context, args string, opts ...tool.Option) (*schema.StreamReader[string], error) {
		m.emit(LiveOutput{Tool: toolCtx.Name})
		return next(ctx, args, opts...)
	}, nil
}
