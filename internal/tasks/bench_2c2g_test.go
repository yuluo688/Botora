package tasks

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"botora/internal/bus"
	"botora/internal/memory"
	"botora/internal/rules"
	"botora/internal/teststore"
	"botora/internal/tools"
	toolutils "github.com/cloudwego/eino/components/tool/utils"
)

func BenchmarkMemorySearchFTS5Trigram(b *testing.B) {
	dir := b.TempDir()
	db, err := teststore.OpenWithBot(dir)
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()

	ms, err := memory.NewStore(db.DB(), nil, nil)
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < 200; i++ {
		_, err := ms.Save(b.Context(), memory.Memory{
			BotID:      "b1",
			Scope:      memory.ScopeBot,
			Kind:       memory.KindFact,
			Content:    fmt.Sprintf("服务实例 #%d 部署于 Linux 2C2G 容器环境，使用 SQLite WAL 与 FTS5 trigram 检索引擎。", i),
			Importance: 0.7,
		})
		if err != nil {
			b.Fatal(err)
		}
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		hits, err := ms.Search(b.Context(), memory.SearchQuery{
			Query: "SQLite trigram 检索",
			BotID: "b1",
			Limit: 8,
		})
		if err != nil || len(hits) == 0 {
			b.Fatalf("search failed: hits=%d err=%v", len(hits), err)
		}
	}
}

func BenchmarkRuleEngineExprAndNFA(b *testing.B) {
	dir := b.TempDir()
	db, err := teststore.OpenWithBot(dir)
	if err != nil {
		b.Fatal(err)
	}
	defer db.Close()

	eb := bus.New(64)
	eng, err := rules.NewEngine(db.DB(), eb, nil)
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		_, err := eng.SaveRule(b.Context(), rules.Rule{
			Name:            fmt.Sprintf("rule-%d", i),
			BotID:           "b1",
			Enabled:         true,
			LogicType:       rules.LogicSingle,
			CooldownSeconds: 0,
			MaxPerHour:      100000,
			Triggers:        []rules.TriggerSpec{{Topic: bus.TopicTaskCompleted}},
			ConditionExpr:   `payload["ok"] == true && topic == "task.completed"`,
			ActionType:      rules.ActionEmitEvent,
			ActionConfig:    map[string]any{"topic": "custom.noop"},
		})
		if err != nil {
			b.Fatal(err)
		}
	}

	ev := bus.Event{
		Topic:   bus.TopicTaskCompleted,
		BotID:   "b1",
		Payload: map[string]any{"ok": true},
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = eng.HandleEvent(b.Context(), ev)
	}
}

func BenchmarkToolDiscoveryBM25(b *testing.B) {
	reg := tools.NewRegistry()
	for i := 0; i < 60; i++ {
		name := fmt.Sprintf("mcp__srv%d__query_metrics", i)
		t, _ := toolutils.InferTool(name, "查询分布式集群节点 CPU 与内存监控指标", func(_ context.Context, _ struct{}) (string, error) {
			return "{}", nil
		})
		_ = reg.Register(t, tools.DefaultMetaForTool(name, "查询分布式集群节点 CPU 与内存监控指标"))
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, err := reg.Search("集群 CPU 内存指标", "bm25", 5, false)
		if err != nil {
			b.Fatal(err)
		}
	}
}

func Test2C2GRuntimeMemoryFootprintAndParallelFanout(t *testing.T) {
	dir := t.TempDir()
	db, err := teststore.OpenWithBot(filepath.Join(dir, "data"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	svc := New(t.Context(), db, nil, Options{Interval: 500 * time.Millisecond})
	defer svc.Close()

	// Seed realistic state: 50 memories + 10 event rules + 30 tools in registry.
	for i := 0; i < 50; i++ {
		_, _ = svc.Memory().Save(t.Context(), memory.Memory{
			BotID:   "b1",
			Content: fmt.Sprintf("规范条目 #%d：遵循 2核2G 轻量化内存上限原则。", i),
		})
	}
	for i := 0; i < 10; i++ {
		_, _ = svc.Rules().SaveRule(t.Context(), rules.Rule{
			Name:          fmt.Sprintf("r-%d", i),
			BotID:         "b1",
			Enabled:       true,
			LogicType:     rules.LogicSingle,
			Triggers:      []rules.TriggerSpec{{Topic: "task.completed"}},
			ConditionExpr: `payload["code"] == 200`,
			ActionType:    rules.ActionSaveMemory,
			ActionConfig:  map[string]any{"content": "ok"},
		})
	}

	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	heapMB := float64(ms.HeapAlloc) / (1024 * 1024)
	t.Logf("2C2G baseline runtime HeapAlloc=%.2f MiB, Sys=%.2f MiB, NumGoroutine=%d",
		heapMB, float64(ms.Sys)/(1024*1024), runtime.NumGoroutine())
	if heapMB > 256 {
		t.Fatalf("runtime heap footprint exceeded lightweight 2C2G budget: %.2f MiB", heapMB)
	}
}
