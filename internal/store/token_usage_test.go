package store

import "testing"

func TestTokenUsageSurvivesUpgradeAndRestart(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if db != nil {
			_ = db.Close()
		}
	}()
	task, err := db.SubmitChat("b1", "legacy", "升级前的任务", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.db.Exec(`DROP TABLE model_token_usage; PRAGMA user_version=24;`); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if saved, err := db.Task(task.ID); err != nil || saved.Goal != task.Goal {
		t.Fatalf("existing task lost on upgrade: %+v %v", saved, err)
	}
	if usage, err := db.TaskTokenUsage(t.Context(), task.ID); err != nil || usage.Responses != 0 {
		t.Fatalf("legacy task has fabricated usage: %+v %v", usage, err)
	}
	bot, err := db.CreateBot("usage-bot", "协作 Bot", "")
	if err != nil {
		t.Fatal(err)
	}
	records := []TokenUsageRecord{
		{TaskID: task.ID, BotID: "b1", ProviderID: "p1", ProviderName: "旧名称", Protocol: "responses", ModelID: "shared",
			TokenCounts: TokenCounts{InputTokens: 11, OutputTokens: 2, TotalTokens: 13}, Reported: true},
		{TaskID: task.ID, BotID: "b1", ProviderID: "p1", ProviderName: "新名称", Protocol: "responses", ModelID: "shared",
			TokenCounts: TokenCounts{InputTokens: 40, OutputTokens: 5, TotalTokens: 45}, Reported: true},
		{TaskID: task.ID, BotID: bot.ID, ProviderID: "p2", ProviderName: "另一服务", Protocol: "responses", ModelID: "shared",
			TokenCounts: TokenCounts{InputTokens: 20, OutputTokens: 3, TotalTokens: 24}, Reported: true},
		{TaskID: task.ID, BotID: bot.ID, ProviderID: "p2", ProviderName: "另一服务", Protocol: "responses", ModelID: "shared"},
	}
	for _, rec := range records {
		if err := db.RecordTokenUsage(t.Context(), rec); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = db.db.Exec(`UPDATE model_token_usage SET recorded_at=1 WHERE id=1`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ArchiveBot(bot.ID, true); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	full, err := db.TokenUsage(t.Context(), 0)
	if err != nil || len(full.ByBot) != 2 || len(full.ByModel) != 2 {
		t.Fatalf("usage breakdown after reopening: %+v %v", full, err)
	}
	if full.Total.TotalTokens != 82 || full.Total.Responses != 4 || full.Total.ReportedResponses != 3 ||
		full.ByBot[1].BotID != bot.ID || !full.ByBot[1].Archived || full.ByBot[1].TotalTokens != 24 ||
		full.ByModel[0].ProviderName != "新名称" || full.ByModel[0].TotalTokens != 58 || full.ByModel[1].ProviderID != "p2" {
		t.Fatalf("unexpected persisted usage: %+v", full)
	}
	recent, err := db.TokenUsage(t.Context(), 2)
	if err != nil || len(recent.ByModel) != 2 || recent.Total.TotalTokens != 69 ||
		recent.Total.InputTokens != 60 || recent.Total.OutputTokens != 8 || recent.Total.Responses != 3 ||
		recent.ByModel[0].TotalTokens != 45 {
		t.Fatalf("unexpected filtered usage: %+v %v", recent, err)
	}
}
