package tasks

import (
	"context"
	"log/slog"
	"math"
	"time"

	"botora/internal/provider"
	"botora/internal/store"
	"github.com/cloudwego/eino/schema"
)

func (s *Service) TokenUsageEnabled() bool {
	if s == nil {
		return true
	}
	opt := s.opt.Load()
	return opt == nil || !opt.TokenUsageDisabled
}

func (s *Service) withTokenUsage(ctx context.Context, taskID, botID string) context.Context {
	return s.withDynamicTokenUsage(ctx, botID, func() string { return taskID })
}

func (s *Service) withDynamicTokenUsage(ctx context.Context, botID string, currentTaskID func() string) context.Context {
	return provider.WithUsageRecorder(ctx, func(source provider.UsageSource, usage *schema.TokenUsage) {
		s.tokenUsageMu.RLock()
		defer s.tokenUsageMu.RUnlock()
		if !s.TokenUsageEnabled() {
			return
		}
		taskID := currentTaskID()
		rec := store.TokenUsageRecord{
			TaskID: taskID, BotID: botID, ProviderID: source.ProviderID, ProviderName: source.ProviderName,
			Protocol: source.Protocol, ModelID: source.ModelID,
		}
		if usage != nil {
			input, output, total := usage.PromptTokens, usage.CompletionTokens, usage.TotalTokens
			largest := max(input, output, total)
			// Some SDKs return a zeroed usage struct even when the field is absent.
			if largest > 0 && largest <= math.MaxInt32 && min(input, output, total) >= 0 {
				rec.Reported = true
				rec.InputTokens, rec.OutputTokens, rec.TotalTokens = int64(input), int64(output), int64(total)
				if rec.TotalTokens == 0 {
					rec.TotalTokens = rec.InputTokens + rec.OutputTokens
				}
			}
		}
		// A response already received belongs to the task even if its next step is cancelled.
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		if err := s.db.RecordTokenUsage(saveCtx, rec); err != nil {
			slog.Warn("record token usage failed", "task", taskID, "error", err)
		}
	})
}
