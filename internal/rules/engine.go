package rules

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"botora/internal/bus"
	"github.com/expr-lang/expr/vm"
)

// ActionExecutor executes a triggered rule action and returns any failure.
type ActionExecutor func(ctx context.Context, rule Rule, ev bus.Event) error

type compiledTrigger struct {
	spec TriggerSpec
	prog *vm.Program
}

type compiledRule struct {
	rule     Rule
	triggers []compiledTrigger
	cond     *vm.Program
	guard    *vm.Program
}

// Engine evaluates Horon-style DAG/NFA rules safely on top of SQLite and EventBus.
type Engine struct {
	db       *sql.DB
	eventBus *bus.Bus
	executor ActionExecutor

	mu    sync.RWMutex
	cache map[string]*compiledRule

	nowFn func() time.Time
}

func NewEngine(db *sql.DB, eventBus *bus.Bus, executor ActionExecutor) (*Engine, error) {
	if db == nil {
		return nil, errors.New("rules engine requires SQLite db")
	}
	e := &Engine{
		db:       db,
		eventBus: eventBus,
		executor: executor,
		cache:    make(map[string]*compiledRule),
		nowFn:    func() time.Time { return time.Now().UTC() },
	}
	if err := e.Reload(context.Background()); err != nil {
		return nil, err
	}
	return e, nil
}

// Start attaches the engine to the runtime EventBus until ctx is canceled.
func (e *Engine) Start(ctx context.Context) {
	if e.eventBus == nil {
		return
	}
	ch, cancel := e.eventBus.Subscribe("*", 128)
	go func() {
		defer cancel()
		for {
			select {
			case <-ctx.Done():
				return
			case ev, ok := <-ch:
				if !ok {
					return
				}
				if err := e.HandleEvent(ctx, ev); err != nil {
					slog.Warn("规则事件处理失败", "topic", ev.Topic, "error", err)
				}
			}
		}
	}()
}

// Reload recompiles all enabled rules from SQLite.
func (e *Engine) Reload(ctx context.Context) error {
	rules, err := e.ListRules(ctx)
	if err != nil {
		return err
	}
	next := make(map[string]*compiledRule, len(rules))
	for _, r := range rules {
		if !r.Enabled {
			continue
		}
		cr, err := compileRule(r)
		if err != nil {
			continue
		}
		next[r.ID] = cr
	}
	e.mu.Lock()
	e.cache = next
	e.mu.Unlock()
	return nil
}

func ValidateAndCompileRule(r Rule) (*Rule, error) {
	r.Name = strings.TrimSpace(r.Name)
	if r.Name == "" {
		return nil, errors.New("规则名称不能为空")
	}
	if r.LogicType == "" {
		r.LogicType = LogicSingle
	}
	switch r.LogicType {
	case LogicSingle, LogicAnd, LogicOr, LogicChain:
	default:
		return nil, fmt.Errorf("不支持的规则逻辑类型: %s", r.LogicType)
	}
	if len(r.Triggers) == 0 {
		return nil, errors.New("规则至少需要配置一个触发事件")
	}
	if (r.LogicType == LogicAnd || r.LogicType == LogicChain) && len(r.Triggers) < 2 && r.WindowSeconds <= 0 {
		r.WindowSeconds = 300
	}
	if (r.LogicType == LogicAnd || r.LogicType == LogicChain) && r.WindowSeconds <= 0 {
		r.WindowSeconds = 300
	}
	if r.CooldownSeconds < 0 {
		r.CooldownSeconds = 0
	}
	if r.MaxPerHour <= 0 {
		r.MaxPerHour = 30
	}
	switch r.ActionType {
	case ActionEnqueueTask, ActionSendGroupMessage, ActionEmitEvent, ActionSaveMemory, ActionRunSkill:
	default:
		return nil, fmt.Errorf("不支持的规则动作类型: %s", r.ActionType)
	}
	if _, err := compileRule(r); err != nil {
		return nil, err
	}
	if r.ID == "" {
		var buf [8]byte
		_, _ = rand.Read(buf[:])
		r.ID = "rule-" + hex.EncodeToString(buf[:])
	}
	return &r, nil
}

func compileRule(r Rule) (*compiledRule, error) {
	condProg, err := CompileBool(r.ConditionExpr)
	if err != nil {
		return nil, fmt.Errorf("条件表达式无效: %w", err)
	}
	var guardProg *vm.Program
	if strings.TrimSpace(r.GuardExpr) != "" {
		guardProg, err = CompileBool(r.GuardExpr)
		if err != nil {
			return nil, fmt.Errorf("守卫表达式无效: %w", err)
		}
	}
	triggers := make([]compiledTrigger, len(r.Triggers))
	for i, tr := range r.Triggers {
		var tp *vm.Program
		if strings.TrimSpace(tr.Condition) != "" {
			tp, err = CompileBool(tr.Condition)
			if err != nil {
				return nil, fmt.Errorf("触发器 #%d 条件无效: %w", i+1, err)
			}
		} else {
			tp = condProg
		}
		triggers[i] = compiledTrigger{spec: tr, prog: tp}
	}
	return &compiledRule{
		rule:     r,
		triggers: triggers,
		cond:     condProg,
		guard:    guardProg,
	}, nil
}

func (e *Engine) SaveRule(ctx context.Context, input Rule) (Rule, error) {
	validated, err := ValidateAndCompileRule(input)
	if err != nil {
		return Rule{}, err
	}
	now := e.nowFn().Unix()
	if validated.CreatedAt == 0 {
		validated.CreatedAt = now
	}
	validated.UpdatedAt = now
	trigJSON, _ := json.Marshal(validated.Triggers)
	actJSON, _ := json.Marshal(nonNilMap(validated.ActionConfig))
	chainJSON := validated.ChainState.Marshal()

	_, err = e.db.ExecContext(ctx, `
INSERT INTO event_rules(
 id, name, bot_id, group_id, enabled, logic_type, triggers_json, condition_expr, guard_expr,
 window_seconds, cooldown_seconds, max_per_hour, action_type, action_config_json, chain_state_json,
 hit_count, pass_count, inhibited_count, consecutive_errors, circuit_open_until, last_fired_at, last_error,
 created_at, updated_at
) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(id) DO UPDATE SET
 name=excluded.name,
 bot_id=excluded.bot_id,
 group_id=excluded.group_id,
 enabled=excluded.enabled,
 logic_type=excluded.logic_type,
 triggers_json=excluded.triggers_json,
 condition_expr=excluded.condition_expr,
 guard_expr=excluded.guard_expr,
 window_seconds=excluded.window_seconds,
 cooldown_seconds=excluded.cooldown_seconds,
 max_per_hour=excluded.max_per_hour,
 action_type=excluded.action_type,
 action_config_json=excluded.action_config_json,
 updated_at=excluded.updated_at
`,
		validated.ID, validated.Name, nullIfEmpty(validated.BotID), nullIfEmpty(validated.GroupID),
		boolInt(validated.Enabled), validated.LogicType, string(trigJSON), validated.ConditionExpr, validated.GuardExpr,
		validated.WindowSeconds, validated.CooldownSeconds, validated.MaxPerHour, validated.ActionType, string(actJSON), chainJSON,
		validated.HitCount, validated.PassCount, validated.InhibitedCount, validated.ConsecutiveErrors,
		validated.CircuitOpenUntil, validated.LastFiredAt, validated.LastError, validated.CreatedAt, validated.UpdatedAt,
	)
	if err != nil {
		return Rule{}, err
	}
	_ = e.Reload(ctx)
	return *validated, nil
}

func (e *Engine) DeleteRule(ctx context.Context, id string) error {
	_, err := e.db.ExecContext(ctx, `DELETE FROM event_rules WHERE id=?`, id)
	if err == nil {
		_ = e.Reload(ctx)
	}
	return err
}

func (e *Engine) ListRules(ctx context.Context) ([]Rule, error) {
	rows, err := e.db.QueryContext(ctx, `
SELECT id, name, COALESCE(bot_id,''), COALESCE(group_id,''), enabled, logic_type,
 triggers_json, condition_expr, guard_expr, window_seconds, cooldown_seconds, max_per_hour,
 action_type, action_config_json, chain_state_json, hit_count, pass_count, inhibited_count,
 consecutive_errors, circuit_open_until, last_fired_at, last_error, created_at, updated_at
FROM event_rules ORDER BY created_at ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []Rule
	for rows.Next() {
		var r Rule
		var enabledInt int
		var trigJSON, actJSON, chainJSON string
		if err := rows.Scan(
			&r.ID, &r.Name, &r.BotID, &r.GroupID, &enabledInt, &r.LogicType,
			&trigJSON, &r.ConditionExpr, &r.GuardExpr, &r.WindowSeconds, &r.CooldownSeconds, &r.MaxPerHour,
			&r.ActionType, &actJSON, &chainJSON, &r.HitCount, &r.PassCount, &r.InhibitedCount,
			&r.ConsecutiveErrors, &r.CircuitOpenUntil, &r.LastFiredAt, &r.LastError, &r.CreatedAt, &r.UpdatedAt,
		); err != nil {
			return nil, err
		}
		r.Enabled = enabledInt == 1
		_ = json.Unmarshal([]byte(trigJSON), &r.Triggers)
		_ = json.Unmarshal([]byte(actJSON), &r.ActionConfig)
		_ = json.Unmarshal([]byte(chainJSON), &r.ChainState)
		out = append(out, r)
	}
	return out, rows.Err()
}

func (e *Engine) RuleLogs(ctx context.Context, ruleID string, limit int) ([]RuleLog, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := e.db.QueryContext(ctx, `
SELECT id, rule_id, event_topic, status, detail, created_at
FROM event_rule_logs WHERE rule_id=? ORDER BY id DESC LIMIT ?`, ruleID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RuleLog
	for rows.Next() {
		var l RuleLog
		if err := rows.Scan(&l.ID, &l.RuleID, &l.EventTopic, &l.Status, &l.Detail, &l.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// AuditRules flags dead, circuit-tripped, or noisy rules (Horon-style telemetry audit).
func (e *Engine) AuditRules(ctx context.Context, staleAfter time.Duration) ([]RuleAudit, error) {
	if staleAfter <= 0 {
		staleAfter = 7 * 24 * time.Hour
	}
	rules, err := e.ListRules(ctx)
	if err != nil {
		return nil, err
	}
	now := e.nowFn().Unix()
	staleCutoff := now - int64(staleAfter.Seconds())
	audits := make([]RuleAudit, 0, len(rules))
	for _, r := range rules {
		status := "healthy"
		reason := "运行正常"
		switch {
		case !r.Enabled:
			status = "disabled"
			reason = "规则已停用"
		case r.CircuitOpenUntil > now:
			status = "tripped"
			reason = fmt.Sprintf("连续失败触发熔断 (%s)", r.LastError)
		case r.PassCount == 0 && r.CreatedAt > 0 && r.CreatedAt < staleCutoff:
			status = "dead"
			reason = "长期未触发，可能条件过严或事件源无输出"
		case r.InhibitedCount > 20 && r.PassCount == 0:
			status = "noisy"
			reason = "多次命中但均被冷却/限流或守卫拦截"
		}
		audits = append(audits, RuleAudit{
			RuleID:         r.ID,
			Name:           r.Name,
			Status:         status,
			HitCount:       r.HitCount,
			PassCount:      r.PassCount,
			InhibitedCount: r.InhibitedCount,
			Reason:         reason,
		})
	}
	return audits, nil
}

// HandleEvent evaluates all matching active rules against an incoming runtime event.
func (e *Engine) HandleEvent(ctx context.Context, ev bus.Event) error {
	if ev.HopDepth >= MaxRuleHopDepth {
		return nil
	}
	e.mu.RLock()
	candidates := make([]*compiledRule, 0, len(e.cache))
	for _, cr := range e.cache {
		if cr.rule.BotID != "" && ev.BotID != "" && cr.rule.BotID != ev.BotID {
			continue
		}
		if cr.rule.GroupID != "" && ev.GroupID != "" && cr.rule.GroupID != ev.GroupID {
			continue
		}
		if cr.rule.BotID != "" && ev.BotID == "" {
			continue
		}
		if cr.rule.GroupID != "" && ev.GroupID == "" {
			continue
		}
		candidates = append(candidates, cr)
	}
	e.mu.RUnlock()

	now := e.nowFn().Unix()
	env := EvalEnv{
		Topic:    ev.Topic,
		BotID:    ev.BotID,
		GroupID:  ev.GroupID,
		TaskID:   ev.TaskID,
		Source:   ev.Source,
		HopDepth: ev.HopDepth,
		Payload:  ev.Payload,
		NowUnix:  now,
	}

	for _, cr := range candidates {
		e.evaluateRule(ctx, cr, ev, env, now)
	}
	return nil
}

func (e *Engine) evaluateRule(ctx context.Context, cr *compiledRule, ev bus.Event, env EvalEnv, now int64) {
	e.mu.Lock()
	r := &cr.rule
	if r.CircuitOpenUntil > now {
		e.mu.Unlock()
		return
	}

	matched, advanced := e.evaluateCombinatorLocked(ctx, cr, ev, env, now)
	if !matched {
		snapshot := *r
		e.mu.Unlock()
		if advanced {
			e.persistStats(ctx, snapshot)
			e.recordLog(ctx, snapshot.ID, ev.Topic, "step_advanced", "", now)
		}
		return
	}

	r.HitCount++
	// Guard check before inhibition/cooldown updates.
	if cr.guard != nil {
		ok, err := EvalBool(ctx, cr.guard, env)
		if err != nil {
			markRuleFailure(r, err, now)
			snapshot := *r
			e.mu.Unlock()
			e.persistStats(ctx, snapshot)
			e.recordLog(ctx, snapshot.ID, ev.Topic, "error", err.Error(), now)
			return
		}
		if !ok {
			r.InhibitedCount++
			snapshot := *r
			e.mu.Unlock()
			e.persistStats(ctx, snapshot)
			e.recordLog(ctx, snapshot.ID, ev.Topic, "guard_false", "", now)
			return
		}
	}

	// Cooldown inhibition check.
	if r.CooldownSeconds > 0 && r.LastFiredAt > 0 && (now-r.LastFiredAt) < int64(r.CooldownSeconds) {
		r.InhibitedCount++
		snapshot := *r
		e.mu.Unlock()
		e.persistStats(ctx, snapshot)
		e.recordLog(ctx, snapshot.ID, ev.Topic, "inhibited", "冷却窗口内跳过", now)
		return
	}

	// Hourly cap check.
	if r.MaxPerHour > 0 {
		var hourCount int
		err := e.db.QueryRowContext(ctx,
			`SELECT count(*) FROM event_rule_logs WHERE rule_id=? AND status='fired' AND created_at > ?`,
			r.ID, now-3600).Scan(&hourCount)
		if err != nil {
			markRuleFailure(r, fmt.Errorf("读取规则触发次数失败: %w", err), now)
			snapshot := *r
			e.mu.Unlock()
			e.persistStats(ctx, snapshot)
			e.recordLog(ctx, snapshot.ID, ev.Topic, "error", snapshot.LastError, now)
			return
		}
		if hourCount >= r.MaxPerHour {
			r.InhibitedCount++
			snapshot := *r
			e.mu.Unlock()
			e.persistStats(ctx, snapshot)
			e.recordLog(ctx, snapshot.ID, ev.Topic, "inhibited", "达到每小时触发上限", now)
			return
		}
	}

	r.LastFiredAt = now
	snapshot := *r
	e.mu.Unlock()

	var execErr error
	if e.executor != nil {
		execErr = e.executor(ctx, snapshot, ev)
	}

	e.mu.Lock()
	if execErr == nil {
		r.PassCount++
		r.ConsecutiveErrors = 0
		r.CircuitOpenUntil = 0
		r.LastError = ""
	} else {
		markRuleFailure(r, execErr, now)
	}
	snapshot = *r
	e.mu.Unlock()
	e.persistStats(ctx, snapshot)
	if execErr != nil {
		e.recordLog(ctx, snapshot.ID, ev.Topic, "error", execErr.Error(), now)
		return
	}

	e.recordLog(ctx, snapshot.ID, ev.Topic, "fired", "", now)

	if e.eventBus != nil && ev.Topic != bus.TopicRuleFired {
		e.eventBus.Publish(bus.Event{
			Topic:    bus.TopicRuleFired,
			BotID:    snapshot.BotID,
			GroupID:  snapshot.GroupID,
			TaskID:   ev.TaskID,
			Source:   snapshot.ID,
			HopDepth: ev.HopDepth + 1,
			Payload: map[string]any{
				"rule_id":     snapshot.ID,
				"rule_name":   snapshot.Name,
				"action_type": snapshot.ActionType,
				"trigger":     ev.Topic,
			},
		})
	}
}

func markRuleFailure(rule *Rule, err error, now int64) {
	rule.ConsecutiveErrors++
	rule.LastError = err.Error()
	if rule.ConsecutiveErrors >= 5 {
		rule.CircuitOpenUntil = now + 300
	}
}

func (e *Engine) evaluateCombinatorLocked(ctx context.Context, cr *compiledRule, ev bus.Event, env EvalEnv, now int64) (matched bool, advanced bool) {
	r := &cr.rule
	switch r.LogicType {
	case LogicSingle, LogicOr:
		for _, tr := range cr.triggers {
			if !MatchTopic(tr.spec.Topic, ev.Topic) {
				continue
			}
			ok, err := EvalBool(ctx, tr.prog, env)
			if err == nil && ok {
				return true, false
			}
		}
		return false, false

	case LogicAnd:
		if r.ChainState.MatchedSteps == nil {
			r.ChainState.MatchedSteps = make(map[int]int64)
		}
		win := int64(r.WindowSeconds)
		if win > 0 {
			for idx, ts := range r.ChainState.MatchedSteps {
				if now-ts > win {
					delete(r.ChainState.MatchedSteps, idx)
				}
			}
		}
		hitStep := false
		for i, tr := range cr.triggers {
			if !MatchTopic(tr.spec.Topic, ev.Topic) {
				continue
			}
			ok, err := EvalBool(ctx, tr.prog, env)
			if err == nil && ok {
				r.ChainState.MatchedSteps[i] = now
				hitStep = true
			}
		}
		if !hitStep {
			return false, false
		}
		if len(r.ChainState.MatchedSteps) >= len(cr.triggers) {
			r.ChainState = ChainState{}
			r.HitCount++
			return true, true
		}
		r.HitCount++
		return false, true

	case LogicChain:
		win := int64(r.WindowSeconds)
		idx := r.ChainState.ChainIndex
		if idx > 0 && win > 0 && r.ChainState.WindowStart > 0 && (now-r.ChainState.WindowStart) > win {
			idx = 0
			r.ChainState = ChainState{}
		}
		if idx >= len(cr.triggers) {
			idx = 0
		}
		tr := cr.triggers[idx]
		if !MatchTopic(tr.spec.Topic, ev.Topic) {
			return false, false
		}
		ok, err := EvalBool(ctx, tr.prog, env)
		if err != nil || !ok {
			return false, false
		}
		if idx == 0 {
			r.ChainState.WindowStart = now
		}
		idx++
		r.HitCount++
		if idx >= len(cr.triggers) {
			r.ChainState = ChainState{}
			return true, true
		}
		r.ChainState.ChainIndex = idx
		return false, true
	}
	return false, false
}

func (e *Engine) persistStats(ctx context.Context, r Rule) {
	if _, err := e.db.ExecContext(ctx, `
UPDATE event_rules SET
 chain_state_json=?, hit_count=?, pass_count=?, inhibited_count=?,
 consecutive_errors=?, circuit_open_until=?, last_fired_at=?, last_error=?
WHERE id=?`,
		r.ChainState.Marshal(), r.HitCount, r.PassCount, r.InhibitedCount,
		r.ConsecutiveErrors, r.CircuitOpenUntil, r.LastFiredAt, r.LastError, r.ID); err != nil {
		slog.Warn("规则状态保存失败", "rule_id", r.ID, "error", err)
	}
}

func (e *Engine) recordLog(ctx context.Context, ruleID, topic, status, detail string, now int64) {
	if _, err := e.db.ExecContext(ctx,
		`INSERT INTO event_rule_logs(rule_id, event_topic, status, detail, created_at) VALUES(?,?,?,?,?)`,
		ruleID, topic, status, detail, now); err != nil {
		slog.Warn("规则日志保存失败", "rule_id", ruleID, "error", err)
	}
}

func boolInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

func nullIfEmpty(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

func nonNilMap(m map[string]any) map[string]any {
	if m == nil {
		return map[string]any{}
	}
	return m
}
