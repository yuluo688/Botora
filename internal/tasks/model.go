package tasks

import (
	"context"

	"bothub/internal/provider"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

func (m limitedModel) ContextWindow() int {
	if configured, ok := m.ToolCallingChatModel.(interface{ ContextWindow() int }); ok {
		return configured.ContextWindow()
	}
	return provider.DefaultContextTokens
}

// The service uses the Responses adapter, whose Stream call returns only
// after its HTTP request has finished. Bound provider requests across both
// model configurations, independently of browser sessions and active tasks.
type limitedModel struct {
	model.ToolCallingChatModel
	slots chan struct{}
}

func (m limitedModel) acquire(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case m.slots <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (m limitedModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	bound, err := m.ToolCallingChatModel.WithTools(tools)
	if err != nil {
		return nil, err
	}
	return limitedModel{bound, m.slots}, nil
}

func (m limitedModel) Generate(ctx context.Context, in []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	if err := m.acquire(ctx); err != nil {
		return nil, err
	}
	defer func() { <-m.slots }()
	return m.ToolCallingChatModel.Generate(ctx, in, opts...)
}

func (m limitedModel) Stream(ctx context.Context, in []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	if err := m.acquire(ctx); err != nil {
		return nil, err
	}
	defer func() { <-m.slots }()
	return m.ToolCallingChatModel.Stream(ctx, in, opts...)
}
