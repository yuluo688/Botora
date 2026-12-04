package evolution

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync/atomic"
	"time"

	"botora/internal/agent"
	"botora/internal/tools"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
)

// Verifier validates Skill markdown via security scanning, structural validation, and
// sandboxed dry-run execution over read-only tools (never allowing privilege escalation or mutating side effects).
type Verifier struct {
	db *sql.DB
}

var (
	ErrVerifierUnavailable    = errors.New("Skill 验证服务不可用")
	ErrSampleModelUnavailable = errors.New("运行 Skill 样本需要可用的对话模型")
	ErrSampleExpectation      = errors.New("输出期望需要样本输入和非空的匹配内容")
)

func NewVerifier(db *sql.DB) *Verifier {
	return &Verifier{db: db}
}

// VerifySkill executes structural checks, static security scan, and optional sandboxed sample execution.
// Only read-only tools from sandboxTools are passed into the verification run.
func (v *Verifier) VerifySkill(
	ctx context.Context,
	m model.ToolCallingChatModel,
	botID, skillID, skillName, description, markdown, sampleInput string,
	expectContains []string,
	sandboxTools []tool.BaseTool,
) (VerifyReport, error) {
	hasSample := strings.TrimSpace(sampleInput) != ""
	for _, needle := range expectContains {
		if !hasSample || strings.TrimSpace(needle) == "" {
			return VerifyReport{}, ErrSampleExpectation
		}
	}
	if hasSample && m == nil {
		return VerifyReport{}, ErrSampleModelUnavailable
	}

	start := time.Now()
	report := VerifyReport{
		SkillID: skillID,
		Scan:    ScanSkill(skillName, description, markdown),
	}
	finish := func() (VerifyReport, error) {
		report.DurationMS = time.Since(start).Milliseconds()
		return report, v.persistVerification(ctx, botID, report)
	}

	checksTotal := 2 + len(expectContains)
	if hasSample {
		checksTotal++
	}
	report.ChecksTotal = checksTotal

	// Check 1: Non-empty structured content.
	if strings.TrimSpace(skillName) != "" && len([]rune(strings.TrimSpace(markdown))) >= 16 {
		report.ChecksPassed++
	}

	// Check 2: Security scan must pass before running any sample with the model.
	if report.Scan.Safe {
		report.ChecksPassed++
	} else {
		report.Output = "安全扫描未通过: " + report.Scan.Findings[0].Detail
		return finish()
	}
	if !hasSample {
		report.OK = report.ChecksPassed == report.ChecksTotal
		if !report.OK {
			report.Output = "Skill 名称或正文不完整"
		}
		return finish()
	}

	// Filter strictly to ReadOnly tools so autonomous verification cannot mutate host/files/vault.
	readOnlyTools := make([]tool.BaseTool, 0, len(sandboxTools))
	for _, bt := range sandboxTools {
		if bt == nil {
			continue
		}
		info, err := bt.Info(ctx)
		if err != nil || info == nil {
			continue
		}
		if tools.HeuristicReadOnly(info.Name) {
			readOnlyTools = append(readOnlyTools, bt)
		}
	}

	var toolCount atomic.Int32
	mw := func(c context.Context, name, args string, next agent.ToolEndpoint) (string, error) {
		if !tools.HeuristicReadOnly(name) {
			return "", errors.New("Skill 沙盒验证阶段禁止执行写操作工具")
		}
		toolCount.Add(1)
		return next(c, args)
	}
	conv := agent.Conversation{
		Role:   "你正在执行隔离的 Skill 验证试跑。严格按 Skill 指南处理样本输入；仅允许使用只读查证工具。",
		Memory: markdown,
	}
	out, err := agent.RunAssistant(
		ctx, m, conv, sampleInput, readOnlyTools,
		agent.WithToolMiddlewares(mw),
		agent.WithReadOnlyClassifier(tools.HeuristicReadOnly),
	)
	report.ToolCalls = int(toolCount.Load())
	if err != nil {
		report.Output = err.Error()
		return finish()
	}
	report.SampleExecuted = true
	report.Output = out
	if strings.TrimSpace(out) != "" {
		report.ChecksPassed++
	}

	for _, needle := range expectContains {
		if strings.Contains(report.Output, needle) {
			report.ChecksPassed++
		}
	}
	report.OK = report.ChecksPassed == report.ChecksTotal
	return finish()
}

func (v *Verifier) persistVerification(ctx context.Context, botID string, rep VerifyReport) error {
	if v == nil || v.db == nil || rep.SkillID == "" {
		return nil
	}
	scanStatus := "safe"
	if !rep.Scan.Safe {
		scanStatus = "blocked"
	} else if len(rep.Scan.Findings) > 0 {
		scanStatus = "warning"
	}
	okInt := 0
	if rep.OK {
		okInt = 1
	}
	now := time.Now().Unix()
	_, err := v.db.ExecContext(ctx, `
INSERT INTO skill_telemetry(
 skill_id, bot_id, uses, successes, failures, corrections, confidence, lifecycle_state,
 user_locked, provenance, last_scan_status, last_verified_at, last_verify_ok, last_used_at, updated_at
) VALUES(?, ?, 0, 0, 0, 0, 0.65, ?, 0, ?, ?, ?, ?, 0, ?)
ON CONFLICT(skill_id) DO UPDATE SET
 last_scan_status=excluded.last_scan_status,
 last_verified_at=excluded.last_verified_at,
 last_verify_ok=excluded.last_verify_ok,
 updated_at=excluded.updated_at`,
		rep.SkillID, nullStr(botID), StateProbation, ProvenanceManual, scanStatus, now, okInt, now)
	return err
}
