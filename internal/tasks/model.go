package tasks

import (
	"context"
	"sync/atomic"

	"botora/internal/provider"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

func (m countedModel) ContextWindow() int {
	if configured, ok := m.ToolCallingChatModel.(interface{ ContextWindow() int }); ok {
		return configured.ContextWindow()
	}
	return provider.DefaultContextTokens
}

type countedModel struct {
	model.ToolCallingChatModel
	active *atomic.Int64
}

func (m countedModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	bound, err := m.ToolCallingChatModel.WithTools(tools)
	if err != nil {
		return nil, err
	}
	return countedModel{bound, m.active}, nil
}

func (m countedModel) Generate(ctx context.Context, in []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	defer beginModelWait(ctx)()
	m.active.Add(1)
	defer m.active.Add(-1)
	return m.ToolCallingChatModel.Generate(ctx, in, opts...)
}

func (m countedModel) Stream(ctx context.Context, in []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	// The current providers return the reader after receiving the complete response.
	defer beginModelWait(ctx)()
	m.active.Add(1)
	defer m.active.Add(-1)
	return m.ToolCallingChatModel.Stream(ctx, in, opts...)
}
