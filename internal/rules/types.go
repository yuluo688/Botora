package rules

import (
	"context"
	"encoding/json"
	"strings"
)

const (
	LogicSingle = "single"
	LogicAnd    = "and"
	LogicOr     = "or"
	LogicChain  = "chain"

	ActionEnqueueTask      = "enqueue_task"
	ActionSendGroupMessage = "send_group_message"
	ActionEmitEvent        = "emit_event"
	ActionSaveMemory       = "save_memory"
	ActionRunSkill         = "run_skill"

	MaxRuleHopDepth = 5
)

type TriggerSpec struct {
	Name      string `json:"name,omitempty"`
	Topic     string `json:"topic"`
	Condition string `json:"condition,omitempty"`
}

type Rule struct {
	ID                string         `json:"id"`
	Name              string         `json:"name"`
	BotID             string         `json:"bot_id,omitempty"`
	GroupID           string         `json:"group_id,omitempty"`
	Enabled           bool           `json:"enabled"`
	LogicType         string         `json:"logic_type"`
	Triggers          []TriggerSpec  `json:"triggers"`
	ConditionExpr     string         `json:"condition_expr"`
	GuardExpr         string         `json:"guard_expr,omitempty"`
	WindowSeconds     int            `json:"window_seconds"`
	CooldownSeconds   int            `json:"cooldown_seconds"`
	MaxPerHour        int            `json:"max_per_hour"`
	ActionType        string         `json:"action_type"`
	ActionConfig      map[string]any `json:"action_config"`
	ChainState        ChainState     `json:"chain_state,omitempty"`
	HitCount          int64          `json:"hit_count"`
	PassCount         int64          `json:"pass_count"`
	InhibitedCount    int64          `json:"inhibited_count"`
	ConsecutiveErrors int64          `json:"consecutive_errors"`
	CircuitOpenUntil  int64          `json:"circuit_open_until"`
	LastFiredAt       int64          `json:"last_fired_at"`
	LastError         string         `json:"last_error,omitempty"`
	CreatedAt         int64          `json:"created_at"`
	UpdatedAt         int64          `json:"updated_at"`
}

type ChainState struct {
	MatchedSteps map[int]int64 `json:"matched_steps,omitempty"`
	ChainIndex   int           `json:"chain_index,omitempty"`
	WindowStart  int64         `json:"window_start,omitempty"`
}

type RuleLog struct {
	ID         int64  `json:"id"`
	RuleID     string `json:"rule_id"`
	EventTopic string `json:"event_topic"`
	Status     string `json:"status"`
	Detail     string `json:"detail,omitempty"`
	CreatedAt  int64  `json:"created_at"`
}

type RuleAudit struct {
	RuleID         string `json:"rule_id"`
	Name           string `json:"name"`
	Status         string `json:"status"` // healthy | dead | tripped | disabled
	HitCount       int64  `json:"hit_count"`
	PassCount      int64  `json:"pass_count"`
	InhibitedCount int64  `json:"inhibited_count"`
	Reason         string `json:"reason"`
}

type EvalEnv struct {
	Ctx      context.Context `expr:"ctx"`
	Topic    string          `expr:"topic"`
	BotID    string          `json:"bot_id" expr:"bot_id"`
	GroupID  string          `expr:"group_id"`
	TaskID   string          `expr:"task_id"`
	Source   string          `expr:"source"`
	HopDepth int             `expr:"hop_depth"`
	Payload  map[string]any  `expr:"payload"`
	NowUnix  int64           `expr:"now"`
}

func MatchTopic(pattern, topic string) bool {
	pattern = strings.TrimSpace(pattern)
	topic = strings.TrimSpace(topic)
	if pattern == "" || pattern == "*" {
		return true
	}
	if strings.HasSuffix(pattern, ".*") {
		return strings.HasPrefix(topic, strings.TrimSuffix(pattern, "*"))
	}
	return pattern == topic
}

func (s ChainState) Marshal() string {
	raw, err := json.Marshal(s)
	if err != nil {
		return "{}"
	}
	return string(raw)
}
