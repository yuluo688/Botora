package rules

import (
	"context"
	"errors"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"botora/internal/bus"
	"botora/internal/store"
)

func openTestRulesEngine(t *testing.T, exec ActionExecutor) (*Engine, *bus.Bus) {
	t.Helper()
	dir := t.TempDir()
	s, err := store.Open(filepath.Join(dir, "data"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if _, err := s.CreateBot("Worker", "Worker", ""); err != nil {
		t.Fatal(err)
	}
	b := bus.New(32)
	eng, err := NewEngine(s.DB(), b, exec)
	if err != nil {
		t.Fatal(err)
	}
	return eng, b
}

func TestExprSandboxBlocksUndefinedAndEvaluatesSafePredicates(t *testing.T) {
	if _, err := CompileBool(`eval("1+1")`); err == nil {
		t.Fatal("expected unknown/disabled function to be rejected")
	}
	prog, err := CompileBool(`topic == "task.completed" && payload["ok"] == true && len(string(payload["tag"])) > 2`)
	if err != nil {
		t.Fatalf("compile failed: %v", err)
	}
	ok, err := EvalBool(t.Context(), prog, EvalEnv{
		Topic: "task.completed",
		Payload: map[string]any{
			"ok":  true,
			"tag": "daily",
		},
	})
	if err != nil || !ok {
		t.Fatalf("expected true evaluation, got ok=%v err=%v", ok, err)
	}
}

func TestChainRuleNFAAndCooldownAndHopProtection(t *testing.T) {
	var fired atomic.Int32
	eng, _ := openTestRulesEngine(t, func(_ context.Context, rule Rule, _ bus.Event) error {
		fired.Add(1)
		return nil
	})

	base := time.Unix(1700000000, 0).UTC()
	cur := base
	eng.nowFn = func() time.Time { return cur }

	_, err := eng.SaveRule(t.Context(), Rule{
		ID:              "chain-1",
		Name:            "下载后校验再总结",
		BotID:           "b1",
		Enabled:         true,
		LogicType:       LogicChain,
		WindowSeconds:   120,
		CooldownSeconds: 30,
		Triggers: []TriggerSpec{
			{Topic: "browser.event", Condition: `payload["step"] == "downloaded"`},
			{Topic: "workspace.changed", Condition: `string(payload["path"]) endsWith ".csv"`},
		},
		ActionType:   ActionEnqueueTask,
		ActionConfig: map[string]any{"goal": "分析新下载的 CSV"},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Out-of-order second event must not fire first.
	_ = eng.HandleEvent(t.Context(), bus.Event{Topic: "workspace.changed", BotID: "b1", Payload: map[string]any{"path": "data.csv"}})
	if fired.Load() != 0 {
		t.Fatal("chain rule fired out of order")
	}

	// Step 1 matches, advances NFA to index 1.
	_ = eng.HandleEvent(t.Context(), bus.Event{Topic: "browser.event", BotID: "b1", Payload: map[string]any{"step": "downloaded"}})
	if fired.Load() != 0 {
		t.Fatal("chain rule fired on step 1 only")
	}

	// Step 2 matches within window -> fires!
	cur = cur.Add(10 * time.Second)
	_ = eng.HandleEvent(t.Context(), bus.Event{Topic: "workspace.changed", BotID: "b1", Payload: map[string]any{"path": "report.csv"}})
	if fired.Load() != 1 {
		t.Fatalf("expected 1 chain fire, got %d", fired.Load())
	}

	// HopDepth >= MaxRuleHopDepth must be inhibited to stop infinite cycles.
	cur = cur.Add(60 * time.Second)
	_ = eng.HandleEvent(t.Context(), bus.Event{Topic: "browser.event", BotID: "b1", HopDepth: MaxRuleHopDepth, Payload: map[string]any{"step": "downloaded"}})
	_ = eng.HandleEvent(t.Context(), bus.Event{Topic: "workspace.changed", BotID: "b1", HopDepth: MaxRuleHopDepth, Payload: map[string]any{"path": "report.csv"}})
	if fired.Load() != 1 {
		t.Fatalf("hop depth guard failed, fired=%d", fired.Load())
	}
}

func TestAndRuleAndDeadAudit(t *testing.T) {
	var fired atomic.Int32
	eng, _ := openTestRulesEngine(t, func(_ context.Context, _ Rule, _ bus.Event) error {
		fired.Add(1)
		return nil
	})
	cur := time.Unix(1700000000, 0).UTC()
	eng.nowFn = func() time.Time { return cur }

	_, err := eng.SaveRule(t.Context(), Rule{
		ID:            "and-1",
		Name:          "双信号汇合",
		Enabled:       true,
		LogicType:     LogicAnd,
		WindowSeconds: 60,
		Triggers: []TriggerSpec{
			{Topic: "task.completed"},
			{Topic: "memory.updated"},
		},
		ActionType:   ActionEmitEvent,
		ActionConfig: map[string]any{"topic": "custom.ready"},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Unordered triggers both arrive inside window.
	_ = eng.HandleEvent(t.Context(), bus.Event{Topic: "memory.updated"})
	_ = eng.HandleEvent(t.Context(), bus.Event{Topic: "task.completed"})
	if fired.Load() != 1 {
		t.Fatalf("expected AND rule fire, got %d", fired.Load())
	}

	_, err = eng.SaveRule(t.Context(), Rule{
		ID:         "dead-1",
		Name:       "沉睡规则",
		Enabled:    true,
		LogicType:  LogicSingle,
		Triggers:   []TriggerSpec{{Topic: "never.happens"}},
		ActionType: ActionSaveMemory,
		CreatedAt:  cur.Add(-10 * 24 * time.Hour).Unix(),
	})
	if err != nil {
		t.Fatal(err)
	}

	audits, err := eng.AuditRules(t.Context(), 7*24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	foundDead := false
	for _, a := range audits {
		if a.RuleID == "dead-1" && a.Status == "dead" {
			foundDead = true
		}
	}
	if !foundDead {
		t.Fatalf("expected dead rule audit, got %+v", audits)
	}
}

func TestRuleCircuitOpensAfterConsecutiveActionFailures(t *testing.T) {
	calls := 0
	fail := true
	eng, _ := openTestRulesEngine(t, func(_ context.Context, _ Rule, _ bus.Event) error {
		calls++
		if fail {
			return errors.New("fixture action failed")
		}
		return nil
	})
	cur := time.Unix(1700000000, 0)
	eng.nowFn = func() time.Time { return cur }
	if _, err := eng.SaveRule(t.Context(), Rule{
		ID: "failing-rule", Name: "连续失败", Enabled: true,
		Triggers:   []TriggerSpec{{Topic: "task.completed"}},
		ActionType: ActionEnqueueTask, ActionConfig: map[string]any{"goal": "测试"},
	}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 6; i++ {
		if err := eng.HandleEvent(t.Context(), bus.Event{Topic: "task.completed"}); err != nil {
			t.Fatal(err)
		}
		cur = cur.Add(time.Second)
	}
	rule := eng.cache["failing-rule"].rule
	if calls != 5 || rule.ConsecutiveErrors != 5 || rule.PassCount != 0 || rule.CircuitOpenUntil <= cur.Unix() {
		t.Fatalf("expected failed actions to open the circuit, calls=%d rule=%+v", calls, rule)
	}
	cur = time.Unix(rule.CircuitOpenUntil, 0)
	fail = false
	if err := eng.HandleEvent(t.Context(), bus.Event{Topic: "task.completed"}); err != nil {
		t.Fatal(err)
	}
	rule = eng.cache["failing-rule"].rule
	if calls != 6 || rule.ConsecutiveErrors != 0 || rule.PassCount != 1 || rule.CircuitOpenUntil != 0 || rule.LastError != "" {
		t.Fatalf("successful retry did not reset the circuit, calls=%d rule=%+v", calls, rule)
	}
}
