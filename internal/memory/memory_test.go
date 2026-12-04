package memory

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"botora/internal/bus"
	"botora/internal/store"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

type mockMemoryModel struct {
	reply      string
	seenPrompt string
}

func (m *mockMemoryModel) WithTools(_ []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return m, nil
}

func (m *mockMemoryModel) Generate(_ context.Context, msgs []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	if len(msgs) > 1 {
		m.seenPrompt = msgs[1].Content
	}
	return schema.AssistantMessage(m.reply, nil), nil
}

func (m *mockMemoryModel) Stream(ctx context.Context, msgs []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	msg, err := m.Generate(ctx, msgs, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{msg}), nil
}

func openTestMemoryStore(t *testing.T) (*Store, *bus.Bus, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "data"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.CreateBot("Worker", "Worker", ""); err != nil {
		t.Fatal(err)
	}
	b := bus.New(16)
	st, err := NewStore(db.DB(), b, nil)
	if err != nil {
		t.Fatal(err)
	}
	return st, b, db
}

func TestSecretScrubbingDedupAndHybridSearch(t *testing.T) {
	st, _, _ := openTestMemoryStore(t)

	// Secrets must be redacted before persisting.
	saved, err := st.Save(t.Context(), Memory{
		BotID:      "b1",
		Scope:      ScopeBot,
		Kind:       KindProcedural,
		Content:    "部署 PostgreSQL 集群时使用端口 5432，凭据 sk-proj-secret1234567890abcdef 不应明文保存。",
		Importance: 0.9,
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(saved.Content, "sk-proj-") || !strings.Contains(saved.Content, "[REDACTED_SECRET]") {
		t.Fatalf("secret not scrubbed: %q", saved.Content)
	}

	// Normalized duplicate returns existing record cleanly.
	dup, err := st.Save(t.Context(), Memory{
		BotID:   "b1",
		Scope:   ScopeBot,
		Content: saved.Content + "  ",
	})
	if err != nil || dup.ID != saved.ID {
		t.Fatalf("expected deduplication reuse %s, got %s (%v)", saved.ID, dup.ID, err)
	}

	// Add second memory sharing `PostgreSQL` entity -> auto associative link + Chinese trigram query.
	m2, err := st.Save(t.Context(), Memory{
		BotID:      "b1",
		Scope:      ScopeBot,
		Kind:       KindLesson,
		Content:    "PostgreSQL 连接池建议限制 max_conns=20，避免 2C2G 容器 OOM。",
		Importance: 0.85,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = m2

	hits, err := st.Search(t.Context(), SearchQuery{
		Query: "PostgreSQL 内存溢出",
		BotID: "b1",
		Limit: 5,
	})
	if err != nil || len(hits) == 0 {
		t.Fatalf("hybrid search returned empty: hits=%+v err=%v", hits, err)
	}

	// Untrusted external content must rank below trusted fact with identical keywords.
	_, err = st.Save(t.Context(), Memory{
		BotID:      "b1",
		Scope:      ScopeBot,
		Kind:       KindFact,
		Content:    "网页传闻称测试覆盖率只需 10%。",
		TrustLevel: TrustUntrusted,
		Importance: 0.8,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.Save(t.Context(), Memory{
		BotID:      "b1",
		Scope:      ScopeBot,
		Kind:       KindPreference,
		Content:    "团队规范要求测试覆盖率达到 80%。",
		TrustLevel: TrustTrusted,
		Importance: 0.8,
	})
	if err != nil {
		t.Fatal(err)
	}
	prefHits, err := st.Search(t.Context(), SearchQuery{Query: "测试覆盖率", BotID: "b1", Limit: 5})
	if err != nil || len(prefHits) < 2 || prefHits[0].TrustLevel != TrustTrusted {
		t.Fatalf("expected trusted preference ranked first, got %+v err=%v", prefHits, err)
	}
}

func TestSweepDecayAndRestoreAndSnapshot(t *testing.T) {
	st, _, db := openTestMemoryStore(t)
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	st.nowFn = func() time.Time { return now }

	oldEp, err := st.Save(t.Context(), Memory{
		BotID:      "b1",
		Scope:      ScopeBot,
		Kind:       KindEpisodic,
		Content:    "临时查看过一次旧日志，不再需要长期保留。",
		Importance: 0.2,
	})
	if err != nil {
		t.Fatal(err)
	}
	pinnedPref, err := st.Save(t.Context(), Memory{
		BotID:      "b1",
		Scope:      ScopeBot,
		Kind:       KindPreference,
		Content:    "始终优先使用中文撰写技术文档。",
		Importance: 0.9,
		Pinned:     true,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Group memory sharing across bots.
	b2, err := db.CreateBot("Worker2", "Worker2", "")
	if err != nil {
		t.Fatal(err)
	}
	grp, err := db.CreateGroup("grp-dev", "研发群", "协作讨论", "discuss", 3, []string{"b1", b2.ID})
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.Save(t.Context(), Memory{
		GroupID: grp.ID,
		Scope:   ScopeGroup,
		Kind:    KindFact,
		Content: "群内约定每日 18:00 汇总测试进度。",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Advance 60 days -> stale non-pinned low-importance episodic archived, pinned retained.
	now = now.Add(60 * 24 * time.Hour)
	archivedCount, err := st.SweepDecay(t.Context(), 45)
	if err != nil || archivedCount != 1 {
		t.Fatalf("expected 1 swept episodic record, got %d err=%v", archivedCount, err)
	}
	if list, err := st.List(t.Context(), SearchQuery{BotID: "b1", Scopes: []string{ScopeBot}}); err != nil || len(list) != 1 || list[0].ID != pinnedPref.ID {
		t.Fatalf("unexpected active list after sweep: %+v err=%v", list, err)
	}
	if err := st.Restore(t.Context(), oldEp.ID, "tester"); err != nil {
		t.Fatal(err)
	}

	snap := st.BuildFrozenSnapshot(t.Context(), "b1", grp.ID, "测试进度", 6)
	if !strings.Contains(snap, "始终优先使用中文") || !strings.Contains(snap, "每日 18:00 汇总测试进度") {
		t.Fatalf("frozen snapshot missing pinned or group memory:\n%s", snap)
	}
}

func TestMem0StyleIntegerIDExtractionReconciliation(t *testing.T) {
	st, _, _ := openTestMemoryStore(t)
	now := time.Date(2026, 12, 2, 15, 0, 0, 0, time.UTC)
	st.nowFn = func() time.Time { return now }

	existing, err := st.Save(t.Context(), Memory{
		BotID:      "b1",
		Scope:      ScopeBot,
		Kind:       KindPreference,
		Content:    "用户默认编辑器是 VSCode。",
		Importance: 0.7,
	})
	if err != nil {
		t.Fatal(err)
	}

	mock := &mockMemoryModel{
		reply: `{"operations":[
			{"op":"UPDATE","id":0,"kind":"preference","content":"用户默认编辑器已改用 Neovim (Lua 配置)。","keywords":"Neovim,编辑器","importance":0.9},
			{"op":"ADD","kind":"fact","content":"2026-12-02 迁移代码仓库至 Gitea 自托管实例。","keywords":"Gitea,仓库","importance":0.8}
		]}`,
	}
	ext := NewExtractor(st)
	report, err := ext.ExtractAndReconcile(t.Context(), mock, "b1", "", "t1",
		"我从今天起改用 Neovim 写代码，刚才也把仓库迁到 Gitea 了",
		"好的，已记下你改用 Neovim，以及仓库迁移至 Gitea 的调整。")
	if err != nil {
		t.Fatal(err)
	}
	if report.Updated != 1 || report.Added != 1 {
		t.Fatalf("unexpected reconciliation report: %+v", report)
	}
	if !strings.Contains(mock.seenPrompt, "[对话框") && !strings.Contains(mock.seenPrompt, "[0] (bot/preference)") {
		t.Fatalf("extractor prompt missing integer slot 0:\n%s", mock.seenPrompt)
	}

	updated, err := st.Get(t.Context(), existing.ID)
	if err != nil || !strings.Contains(updated.Content, "Neovim") {
		t.Fatalf("memory not updated via integer ID: %+v err=%v", updated, err)
	}
	hist, err := st.History(t.Context(), existing.ID, 5)
	if err != nil || len(hist) < 2 || hist[0].Event != "UPDATE" {
		t.Fatalf("history audit missing UPDATE: %+v err=%v", hist, err)
	}
}

func TestTrivialTurnAndLowImportanceMemoryFiltering(t *testing.T) {
	if !IsTrivialTurn("111", "看到你发了 111，是在测试我，还是想让我接着报数？") {
		t.Fatal("expected pure numeric test turn to be marked trivial")
	}
	if !IsTrivialTurn("报数", "1、2、3、4、5、6、7、8、9、10！") {
		t.Fatal("expected trivial counting prompt to be skipped")
	}
	if IsTrivialTurn("我平时写前端项目都习惯用 TypeScript + Vite，请帮我记住这个约定。", "好的，我已经记下了你的技术栈偏好。") {
		t.Fatal("expected durable user preference turn not to be skipped")
	}

	st, _, _ := openTestMemoryStore(t)
	mock := &mockMemoryModel{
		reply: `{"operations":[{"op":"ADD","kind":"episodic","content":"用户测试了一次报数","importance":0.3}]}`,
	}
	ext := NewExtractor(st)
	report, err := ext.ExtractAndReconcile(t.Context(), mock, "b1", "", "t2",
		"今天测试一下你的响应速度顺便帮我看个小问题",
		"好的，刚才已经测试完毕，当前连接正常。")
	if err != nil {
		t.Fatal(err)
	}
	if report.Added != 0 {
		t.Fatalf("expected low-importance ADD to be ignored, got %+v", report)
	}
	items, err := st.List(t.Context(), SearchQuery{BotID: "b1"})
	if err != nil || len(items) != 0 {
		t.Fatalf("expected no stored items for low-importance noise, got %+v (%v)", items, err)
	}
}
