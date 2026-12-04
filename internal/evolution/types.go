package evolution

const (
	OutcomeSuccess   = "success"
	OutcomeFailure   = "failure"
	OutcomeCorrected = "corrected"
	OutcomeTakeover  = "takeover"

	StateDraft     = "draft"
	StateProbation = "probation"
	StateActive    = "active"
	StateCold      = "cold"
	StateArchived  = "archived"

	ProvenanceManual   = "manual"
	ProvenanceEvolved  = "evolved"
	ProvenanceImported = "imported"
)

type Case struct {
	ID                string   `json:"id"`
	BotID             string   `json:"bot_id"`
	TaskID            string   `json:"task_id,omitempty"`
	Outcome           string   `json:"outcome"`
	Category          string   `json:"category,omitempty"`
	GoalSummary       string   `json:"goal_summary"`
	ToolChain         []string `json:"tool_chain,omitempty"`
	ErrorSummary      string   `json:"error_summary,omitempty"`
	CorrectionSummary string   `json:"correction_summary,omitempty"`
	SkillUsed         string   `json:"skill_used,omitempty"`
	DurationMS        int64    `json:"duration_ms"`
	TokenCost         int64    `json:"token_cost"`
	ClusterKey        string   `json:"cluster_key"`
	Processed         bool     `json:"processed"`
	CreatedAt         int64    `json:"created_at"`
}

type SkillTelemetry struct {
	SkillID        string  `json:"skill_id"`
	BotID          string  `json:"bot_id,omitempty"`
	Uses           int64   `json:"uses"`
	Successes      int64   `json:"successes"`
	Failures       int64   `json:"failures"`
	Corrections    int64   `json:"corrections"`
	Confidence     float64 `json:"confidence"`
	LifecycleState string  `json:"lifecycle_state"`
	UserLocked     bool    `json:"user_locked"`
	Provenance     string  `json:"provenance"`
	LastScanStatus string  `json:"last_scan_status"`
	LastVerifiedAt int64   `json:"last_verified_at"`
	LastVerifyOK   bool    `json:"last_verify_ok"`
	LastUsedAt     int64   `json:"last_used_at"`
	UpdatedAt      int64   `json:"updated_at"`
}

type ScanFinding struct {
	Severity string `json:"severity"` // high | medium | low
	Rule     string `json:"rule"`
	Detail   string `json:"detail"`
}

type ScanReport struct {
	Safe      bool          `json:"safe"`
	RiskScore int           `json:"risk_score"`
	Findings  []ScanFinding `json:"findings,omitempty"`
}

type VerifyReport struct {
	SkillID        string     `json:"skill_id"`
	OK             bool       `json:"ok"`
	SampleExecuted bool       `json:"sample_executed"`
	Output         string     `json:"output"`
	ToolCalls      int        `json:"tool_calls"`
	ChecksPassed   int        `json:"checks_passed"`
	ChecksTotal    int        `json:"checks_total"`
	Scan           ScanReport `json:"scan"`
	DurationMS     int64      `json:"duration_ms"`
}
