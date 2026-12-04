package provider

import (
	"context"
	"encoding/json"

	"github.com/cloudwego/eino/schema"
)

type UsageSource struct {
	ProviderID, ProviderName, Protocol, ModelID string
}

type usageRecorderKey struct{}

// WithUsageRecorder observes model responses belonging to the current task.
// A nil usage means the response did not include usable token counts.
func WithUsageRecorder(ctx context.Context, record func(UsageSource, *schema.TokenUsage)) context.Context {
	return context.WithValue(ctx, usageRecorderKey{}, record)
}

func (c Config) recordUsage(ctx context.Context, usage *schema.TokenUsage) {
	if record, ok := ctx.Value(usageRecorderKey{}).(func(UsageSource, *schema.TokenUsage)); ok {
		record(UsageSource{
			ProviderID: c.ProviderID, ProviderName: c.ProviderName, Protocol: c.Protocol, ModelID: c.Model,
		}, usage)
	}
}

// OpenAI Responses and Chat Completions use different names for the input
// and output fields. Decode usage separately so bad metadata cannot break a reply.
func decodeOpenAIUsage(raw json.RawMessage) *schema.TokenUsage {
	var u struct {
		Input      *int `json:"input_tokens"`
		Output     *int `json:"output_tokens"`
		Prompt     *int `json:"prompt_tokens"`
		Completion *int `json:"completion_tokens"`
		Total      *int `json:"total_tokens"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &u) != nil {
		return nil
	}
	input, output := u.Input, u.Output
	if input == nil {
		input = u.Prompt
	}
	if output == nil {
		output = u.Completion
	}
	if input == nil && output == nil && u.Total == nil {
		return nil
	}
	usage := &schema.TokenUsage{}
	if input != nil {
		usage.PromptTokens = *input
	}
	if output != nil {
		usage.CompletionTokens = *output
	}
	if u.Total != nil {
		usage.TotalTokens = *u.Total
	}
	return usage
}
