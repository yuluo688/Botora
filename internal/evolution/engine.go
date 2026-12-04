package evolution

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"botora/internal/bus"
	"botora/internal/memory"
	"botora/internal/skill"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

const evolvePrompt = `你是 Botora 的自主技能进化引擎。
根据以下同一 Bot 在近期多次执行中沉淀的相似失败/人工接管/高频成功轨迹，提炼一份清晰、通用、安全的 Skill 指南（Markdown 正文，不含危险命令或硬编码密钥）。
输出严格 JSON：
{"id":"kebab-case-id","name":"简洁中文名称","description":"一句话触发描述","content":"# 步骤指南\n1. ..."}
仅输出合法 JSON，不要代码块。`

// Engine closes the self-evolution loop:
// trajectory case recording -> pattern clustering -> prompt-cache-friendly draft generation ->
// security scan & read-only sandbox verification -> atomic backup/apply & confidence decay lifecycle.
type Engine struct {
	db       *sql.DB
	skills   *skill.Store
	eventBus *bus.Bus
	verifier *Verifier
	nowFn    func() time.Time
}

func NewEngine(db *sql.DB, skills *skill.Store, eventBus *bus.Bus) (*Engine, error) {
	if db == nil {
		return nil, errors.New("evolution engine requires SQLite db")
	}
	return &Engine{
		db:       db,
		skills:   skills,
		eventBus: eventBus,
		verifier: NewVerifier(db),
		nowFn:    func() time.Time { return time.Now().UTC() },
	}, nil
}

// RecordCase persists an anonymized execution trajectory, updates skill confidence EMA & lifecycle,
// and publishes an evolution event cleanly.
func (e *Engine) RecordCase(ctx context.Context, in Case) (Case, error) {
	if in.BotID == "" {
		return Case{}, errors.New("evolution case requires bot_id")
	}
	if in.Outcome == "" {
		in.Outcome = OutcomeSuccess
	}
	if in.ID == "" {
		var buf [8]byte
		_, _ = rand.Read(buf[:])
		in.ID = "case-" + hex.EncodeToString(buf[:])
	}
	cleanGoal, _ := memory.ScrubSensitiveText(in.GoalSummary)
	cleanErr, _ := memory.ScrubSensitiveText(in.ErrorSummary)
	cleanCorr, _ := memory.ScrubSensitiveText(in.CorrectionSummary)
	in.GoalSummary = cleanGoal
	in.ErrorSummary = cleanErr
	in.CorrectionSummary = cleanCorr
	if in.ClusterKey == "" {
		in.ClusterKey = ComputeClusterKey(in.Category, in.Outcome, in.ToolChain, in.SkillUsed)
	}
	if in.CreatedAt == 0 {
		in.CreatedAt = e.nowFn().Unix()
	}
	tcJSON, _ := json.Marshal(in.ToolChain)

	_, err := e.db.ExecContext(ctx, `
INSERT INTO evolution_cases(
 id, bot_id, task_id, outcome, category, goal_summary, tool_chain_json,
 error_summary, correction_summary, skill_used, duration_ms, token_cost,
 cluster_key, processed, created_at
) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		in.ID, in.BotID, in.TaskID, in.Outcome, in.Category, in.GoalSummary, string(tcJSON),
		in.ErrorSummary, in.CorrectionSummary, in.SkillUsed, in.DurationMS, in.TokenCost,
		in.ClusterKey, boolInt(in.Processed), in.CreatedAt)
	if err != nil {
		return Case{}, err
	}

	if strings.TrimSpace(in.SkillUsed) != "" {
		e.updateSkillConfidence(ctx, in.SkillUsed, in.BotID, in.Outcome, in.CreatedAt)
	}

	if e.eventBus != nil {
		e.eventBus.Publish(bus.Event{
			Topic:  bus.TopicEvolutionRec,
			BotID:  in.BotID,
			TaskID: in.TaskID,
			Source: "evolution",
			Payload: map[string]any{
				"case_id":     in.ID,
				"outcome":     in.Outcome,
				"cluster_key": in.ClusterKey,
				"skill_used":  in.SkillUsed,
			},
		})
	}
	return in, nil
}

func (e *Engine) updateSkillConfidence(ctx context.Context, skillID, botID, outcome string, now int64) {
	tel, err := e.GetTelemetry(ctx, skillID)
	if err != nil {
		tel = SkillTelemetry{
			SkillID:        skillID,
			BotID:          botID,
			Confidence:     0.65,
			LifecycleState: StateActive,
			Provenance:     ProvenanceManual,
			LastScanStatus: "unscanned",
		}
	}
	tel.Uses++
	tel.LastUsedAt = now
	tel.UpdatedAt = now
	switch outcome {
	case OutcomeSuccess:
		tel.Successes++
		tel.Confidence += 0.12 * (1.0 - tel.Confidence)
	case OutcomeFailure:
		tel.Failures++
		tel.Confidence -= 0.14 * tel.Confidence
	case OutcomeCorrected, OutcomeTakeover:
		tel.Corrections++
		tel.Confidence -= 0.10 * tel.Confidence
	}
	tel.Confidence = math.Max(0.05, math.Min(0.99, math.Round(tel.Confidence*10000)/10000))

	if !tel.UserLocked {
		switch {
		case tel.LifecycleState == StateProbation && tel.Successes >= 3 && tel.Confidence >= 0.72:
			tel.LifecycleState = StateActive
		case tel.Uses >= 5 && tel.Confidence < 0.28:
			tel.LifecycleState = StateArchived
		case tel.Successes >= 1 && tel.LifecycleState == StateCold:
			tel.LifecycleState = StateActive
		}
	}

	_, _ = e.db.ExecContext(ctx, `
INSERT INTO skill_telemetry(
 skill_id, bot_id, uses, successes, failures, corrections, confidence, lifecycle_state,
 user_locked, provenance, last_scan_status, last_verified_at, last_verify_ok, last_used_at, updated_at
) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(skill_id) DO UPDATE SET
 uses=excluded.uses,
 successes=excluded.successes,
 failures=excluded.failures,
 corrections=excluded.corrections,
 confidence=excluded.confidence,
 lifecycle_state=excluded.lifecycle_state,
 last_used_at=excluded.last_used_at,
 updated_at=excluded.updated_at`,
		tel.SkillID, nullStr(tel.BotID), tel.Uses, tel.Successes, tel.Failures, tel.Corrections,
		tel.Confidence, tel.LifecycleState, boolInt(tel.UserLocked), tel.Provenance, tel.LastScanStatus,
		tel.LastVerifiedAt, boolInt(tel.LastVerifyOK), tel.LastUsedAt, tel.UpdatedAt)
}

func (e *Engine) GetTelemetry(ctx context.Context, skillID string) (SkillTelemetry, error) {
	var t SkillTelemetry
	var lockedInt, okInt int
	err := e.db.QueryRowContext(ctx, `
SELECT skill_id, COALESCE(bot_id,''), uses, successes, failures, corrections, confidence,
 lifecycle_state, user_locked, provenance, last_scan_status, last_verified_at, last_verify_ok,
 last_used_at, updated_at
FROM skill_telemetry WHERE skill_id=?`, skillID).Scan(
		&t.SkillID, &t.BotID, &t.Uses, &t.Successes, &t.Failures, &t.Corrections, &t.Confidence,
		&t.LifecycleState, &lockedInt, &t.Provenance, &t.LastScanStatus, &t.LastVerifiedAt, &okInt,
		&t.LastUsedAt, &t.UpdatedAt)
	t.UserLocked = lockedInt == 1
	t.LastVerifyOK = okInt == 1
	return t, err
}

func (e *Engine) ListTelemetry(ctx context.Context) ([]SkillTelemetry, error) {
	rows, err := e.db.QueryContext(ctx, `
SELECT skill_id, COALESCE(bot_id,''), uses, successes, failures, corrections, confidence,
 lifecycle_state, user_locked, provenance, last_scan_status, last_verified_at, last_verify_ok,
 last_used_at, updated_at
FROM skill_telemetry ORDER BY confidence DESC, uses DESC, skill_id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SkillTelemetry
	for rows.Next() {
		var t SkillTelemetry
		var lockedInt, okInt int
		if err := rows.Scan(
			&t.SkillID, &t.BotID, &t.Uses, &t.Successes, &t.Failures, &t.Corrections, &t.Confidence,
			&t.LifecycleState, &lockedInt, &t.Provenance, &t.LastScanStatus, &t.LastVerifiedAt, &okInt,
			&t.LastUsedAt, &t.UpdatedAt,
		); err != nil {
			return nil, err
		}
		t.UserLocked = lockedInt == 1
		t.LastVerifyOK = okInt == 1
		out = append(out, t)
	}
	return out, rows.Err()
}

func (e *Engine) SetUserLocked(ctx context.Context, skillID string, locked bool) error {
	now := e.nowFn().Unix()
	_, err := e.db.ExecContext(ctx, `
INSERT INTO skill_telemetry(skill_id, confidence, lifecycle_state, user_locked, provenance, updated_at)
VALUES(?, 0.8, ?, ?, ?, ?)
ON CONFLICT(skill_id) DO UPDATE SET user_locked=excluded.user_locked, updated_at=excluded.updated_at`,
		skillID, StateActive, boolInt(locked), ProvenanceManual, now)
	return err
}

// FindActionableClusters groups recurring unprocessed trajectories by cluster_key when >= minCases occur.
func (e *Engine) FindActionableClusters(ctx context.Context, botID string, minCases int) (map[string][]Case, error) {
	if minCases <= 0 {
		minCases = 2
	}
	rows, err := e.db.QueryContext(ctx, `
SELECT id, bot_id, task_id, outcome, category, goal_summary, tool_chain_json,
 error_summary, correction_summary, skill_used, duration_ms, token_cost,
 cluster_key, processed, created_at
FROM evolution_cases
WHERE bot_id=? AND processed=0 AND (outcome IN ('failure','corrected','takeover') OR length(tool_chain_json) > 4)
ORDER BY created_at DESC LIMIT 120`, botID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	grouped := make(map[string][]Case)
	for rows.Next() {
		var c Case
		var tcJSON string
		var procInt int
		if err := rows.Scan(
			&c.ID, &c.BotID, &c.TaskID, &c.Outcome, &c.Category, &c.GoalSummary, &tcJSON,
			&c.ErrorSummary, &c.CorrectionSummary, &c.SkillUsed, &c.DurationMS, &c.TokenCost,
			&c.ClusterKey, &procInt, &c.CreatedAt,
		); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(tcJSON), &c.ToolChain)
		c.Processed = procInt == 1
		grouped[c.ClusterKey] = append(grouped[c.ClusterKey], c)
	}
	actionable := make(map[string][]Case)
	for k, list := range grouped {
		if len(list) >= minCases {
			actionable[k] = list
		}
	}
	return actionable, rows.Err()
}

// EvolveSkillFromCluster asks chatModel to synthesize a generalized Skill, scans it for safety,
// respects user_locked provenance (never overwriting locked manual skills), backs up prior evolved versions,
// saves into probation state cleanly, and marks cases processed.
func (e *Engine) EvolveSkillFromCluster(ctx context.Context, m model.ToolCallingChatModel, botID string, cases []Case) (skill.Item, ScanReport, error) {
	if e.skills == nil {
		return skill.Item{}, ScanReport{}, errors.New("未配置 Skill 存储")
	}
	if m == nil || len(cases) == 0 {
		return skill.Item{}, ScanReport{}, errors.New("缺少生成模型或演化样本")
	}

	var sb strings.Builder
	for i, c := range cases {
		if i >= 6 {
			break
		}
		fmt.Fprintf(&sb, "样本#%d [%s] 目标: %s | 工具链: %v | 失败: %s | 纠正: %s\n",
			i+1, c.Outcome, c.GoalSummary, c.ToolChain, c.ErrorSummary, c.CorrectionSummary)
	}

	toolFree := m
	if bound, err := m.WithTools(nil); err == nil && bound != nil {
		toolFree = bound
	}
	resp, err := toolFree.Generate(ctx, []*schema.Message{
		schema.SystemMessage(evolvePrompt),
		schema.UserMessage(sb.String()),
	})
	if err != nil {
		return skill.Item{}, ScanReport{}, err
	}
	raw := strings.TrimSpace(resp.Content)
	raw = strings.TrimPrefix(raw, "```json")
	raw = strings.TrimPrefix(raw, "```")
	raw = strings.TrimSuffix(raw, "```")
	raw = strings.TrimSpace(raw)

	var gen struct {
		ID          string `json:"id"`
		Name        string `json:"name"`
		Description string `json:"description"`
		Content     string `json:"content"`
	}
	if err := json.Unmarshal([]byte(raw), &gen); err != nil {
		return skill.Item{}, ScanReport{}, fmt.Errorf("解析进化技能 JSON 失败: %w", err)
	}
	if strings.TrimSpace(gen.ID) == "" || strings.TrimSpace(gen.Name) == "" || strings.TrimSpace(gen.Content) == "" {
		return skill.Item{}, ScanReport{}, errors.New("进化技能缺少必填字段")
	}

	scan := ScanSkill(gen.Name, gen.Description, gen.Content)
	if !scan.Safe {
		return skill.Item{}, scan, fmt.Errorf("进化技能未通过安全扫描: %s", scan.Findings[0].Detail)
	}

	// Provenance check: never overwrite a user-locked manual skill.
	if tel, err := e.GetTelemetry(ctx, gen.ID); err == nil && tel.UserLocked {
		return skill.Item{}, scan, fmt.Errorf("技能 %s 已被用户锁定，跳过自动覆盖", gen.ID)
	}

	// Atomic backup of previous version before overwrite.
	if existing, err := e.skills.GetItem(gen.ID); err == nil && existing.BaseDirectory != "" {
		backupPath := filepath.Join(existing.BaseDirectory, fmt.Sprintf("SKILL.md.bak.%d", e.nowFn().Unix()))
		_ = os.WriteFile(backupPath, []byte(existing.Content), 0600)
	}

	// Save with Enabled=true only inside probation/telemetry tracking (still obeys Bot binding allowlist).
	saved, err := e.skills.SaveItem(skill.Item{
		ID:          gen.ID,
		Name:        gen.Name,
		Description: gen.Description,
		Enabled:     true,
		Content:     gen.Content,
	})
	if err != nil {
		return skill.Item{}, scan, err
	}

	now := e.nowFn().Unix()
	_, _ = e.db.ExecContext(ctx, `
INSERT INTO skill_telemetry(
 skill_id, bot_id, uses, successes, failures, corrections, confidence, lifecycle_state,
 user_locked, provenance, last_scan_status, last_verified_at, last_verify_ok, last_used_at, updated_at
) VALUES(?,?,0,0,0,0,0.60,?,0,?,'safe',0,0,0,?)
ON CONFLICT(skill_id) DO UPDATE SET
 lifecycle_state=?,
 provenance=?,
 last_scan_status='safe',
 updated_at=excluded.updated_at`,
		saved.ID, nullStr(botID), StateProbation, ProvenanceEvolved, now, StateProbation, ProvenanceEvolved)

	for _, c := range cases {
		_, _ = e.db.ExecContext(ctx, `UPDATE evolution_cases SET processed=1 WHERE id=?`, c.ID)
	}
	if e.eventBus != nil {
		e.eventBus.Publish(bus.Event{
			Topic:  bus.TopicSkillUpdated,
			BotID:  botID,
			Source: "evolution",
			Payload: map[string]any{
				"skill_id": saved.ID,
				"state":    StateProbation,
			},
		})
	}
	return saved, scan, nil
}

// SweepLifecycle runs periodic cold-path confidence decay & archival on unused unlocked evolved skills.
func (e *Engine) SweepLifecycle(ctx context.Context, staleDays int) (int, error) {
	if staleDays <= 0 {
		staleDays = 30
	}
	cutoff := e.nowFn().Unix() - int64(staleDays)*86400
	res, err := e.db.ExecContext(ctx, `
UPDATE skill_telemetry
SET lifecycle_state = CASE
 WHEN confidence < 0.35 THEN 'archived'
 ELSE 'cold'
END,
updated_at = ?
WHERE user_locked = 0 AND provenance = 'evolved' AND lifecycle_state IN ('probation','active') AND last_used_at > 0 AND last_used_at < ?`,
		e.nowFn().Unix(), cutoff)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

func ComputeClusterKey(category, outcome string, toolChain []string, skillUsed string) string {
	norm := fmt.Sprintf("%s|%s|%s|%s",
		strings.ToLower(strings.TrimSpace(category)),
		strings.ToLower(strings.TrimSpace(outcome)),
		strings.ToLower(strings.TrimSpace(skillUsed)),
		strings.Join(toolChain, "->"),
	)
	sum := sha256.Sum256([]byte(norm))
	return hex.EncodeToString(sum[:8])
}

func nullStr(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
