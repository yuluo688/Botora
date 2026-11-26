package store

import (
	"context"
	"time"
)

type TokenCounts struct {
	InputTokens  int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`
	TotalTokens  int64 `json:"total_tokens"`
}

type TokenUsageRecord struct {
	TaskID, BotID, ProviderID, ProviderName, Protocol, ModelID string
	TokenCounts
	Reported bool
}

type TokenUsageTotals struct {
	TokenCounts
	Responses         int64 `json:"responses"`
	ReportedResponses int64 `json:"reported_responses"`
}

type BotTokenUsage struct {
	BotID    string `json:"bot_id"`
	Name     string `json:"name"`
	Archived bool   `json:"archived"`
	TokenUsageTotals
}

type ModelTokenUsage struct {
	ProviderID   string `json:"provider_id"`
	ProviderName string `json:"provider_name"`
	Protocol     string `json:"protocol"`
	ModelID      string `json:"model_id"`
	TokenUsageTotals
}

type TokenUsageReport struct {
	Total   TokenUsageTotals  `json:"total"`
	ByBot   []BotTokenUsage   `json:"by_bot"`
	ByModel []ModelTokenUsage `json:"by_model"`
}

func (s *Store) RecordTokenUsage(ctx context.Context, rec TokenUsageRecord) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO model_token_usage(
		task_id,bot_id,provider_id,provider_name,protocol,model_id,input_tokens,output_tokens,total_tokens,reported,recorded_at
	) VALUES(?,?,?,?,?,?,?,?,?,?,?)`, rec.TaskID, rec.BotID, rec.ProviderID, rec.ProviderName, rec.Protocol, rec.ModelID,
		rec.InputTokens, rec.OutputTokens, rec.TotalTokens, rec.Reported, time.Now().Unix())
	return err
}

const tokenUsageSums = `COALESCE(SUM(input_tokens),0),COALESCE(SUM(output_tokens),0),
	COALESCE(SUM(total_tokens),0) AS tokens,COUNT(*),COALESCE(SUM(reported),0)`

func (u *TokenUsageTotals) scanFields(prefix ...any) []any {
	return append(prefix, &u.InputTokens, &u.OutputTokens, &u.TotalTokens, &u.Responses, &u.ReportedResponses)
}

func (s *Store) TaskTokenUsage(ctx context.Context, taskID string) (TokenUsageTotals, error) {
	var u TokenUsageTotals
	err := s.db.QueryRowContext(ctx, `SELECT `+tokenUsageSums+` FROM model_token_usage WHERE task_id=?`, taskID).Scan(u.scanFields()...)
	return u, err
}

func (s *Store) TokenUsage(ctx context.Context, since int64) (TokenUsageReport, error) {
	report := TokenUsageReport{ByBot: []BotTokenUsage{}, ByModel: []ModelTokenUsage{}}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return report, err
	}
	defer tx.Rollback()

	if err := tx.QueryRowContext(ctx, `SELECT `+tokenUsageSums+` FROM model_token_usage WHERE recorded_at>=?`, since).
		Scan(report.Total.scanFields()...); err != nil {
		return report, err
	}
	bots, err := tx.QueryContext(ctx, `SELECT u.bot_id,b.name,b.archived,`+tokenUsageSums+`
		FROM model_token_usage u JOIN bots b ON b.id=u.bot_id WHERE recorded_at>=?
		GROUP BY u.bot_id ORDER BY tokens DESC,u.bot_id`, since)
	if err != nil {
		return report, err
	}
	defer bots.Close()
	for bots.Next() {
		var b BotTokenUsage
		if err := bots.Scan(b.scanFields(&b.BotID, &b.Name, &b.Archived)...); err != nil {
			return report, err
		}
		report.ByBot = append(report.ByBot, b)
	}
	if err := bots.Err(); err != nil {
		return report, err
	}

	// SQLite selects the unaggregated name from the row with MAX(id).
	// This keeps a renamed provider together and retains labels for removed providers.
	models, err := tx.QueryContext(ctx, `SELECT provider_id,provider_name,protocol,model_id,MAX(id),`+tokenUsageSums+`
		FROM model_token_usage WHERE recorded_at>=? GROUP BY provider_id,protocol,model_id
		ORDER BY tokens DESC,provider_id,protocol,model_id`, since)
	if err != nil {
		return report, err
	}
	defer models.Close()
	for models.Next() {
		var m ModelTokenUsage
		var latestID int64
		if err := models.Scan(m.scanFields(&m.ProviderID, &m.ProviderName, &m.Protocol, &m.ModelID, &latestID)...); err != nil {
			return report, err
		}
		report.ByModel = append(report.ByModel, m)
	}
	return report, models.Err()
}
