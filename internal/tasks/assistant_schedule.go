package tasks

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"botora/internal/store"
	"github.com/cloudwego/eino/components/tool"
)

const (
	scheduleToolName     = "create_botora_schedule"
	listScheduleToolName = "list_botora_schedules"
)

type scheduleInput struct {
	Name            string `json:"name" jsonschema:"required" jsonschema_description:"用户能识别的简短任务名称，最多 40 字。"`
	Goal            string `json:"goal" jsonschema:"required" jsonschema_description:"站内提醒的原文，或执行时交给 Bot 的完整任务描述。"`
	Kind            string `json:"kind,omitempty" jsonschema:"enum=reminder,enum=bot" jsonschema_description:"通常省略，届时由 Bot 按任务说明执行。仅当用户只要收到固定文字时用 reminder，无需模型。"`
	Schedule        string `json:"schedule" jsonschema:"required,enum=once,enum=daily,enum=weekly,enum=interval" jsonschema_description:"once 为一次，daily 为每天，weekly 为每周指定日，interval 为按固定秒数重复。"`
	DelaySeconds    int64  `json:"delay_seconds,omitempty" jsonschema_description:"仅用于延时一次，从成功创建时开始。比如 30 秒后用 30。与 run_at 互斥。"`
	RunAt           string `json:"run_at,omitempty" jsonschema_description:"绝对触发时刻，必须含时区偏移，如 2026-11-28T09:00:00+08:00。用于绝对时间的一次性任务。"`
	At              string `json:"at,omitempty" jsonschema_description:"每日或每周的当地时间，24 小时制 HH:MM。"`
	Zone            string `json:"zone,omitempty" jsonschema_description:"每日或每周的 IANA 时区，如 Asia/Shanghai；绝对时间的一次性任务也可用它显示时间。"`
	Weekdays        []int  `json:"weekdays,omitempty" jsonschema_description:"每周触发日，0 为周日、1 为周一，依次到 6 为周六。"`
	IntervalSeconds int64  `json:"interval_seconds,omitempty" jsonschema_description:"interval 的固定秒数间隔。"`
}

type listScheduleInput struct {
	ID          string `json:"id,omitempty" jsonschema_description:"Exact schedule ID (includes recent runs)"`
	Query       string `json:"query,omitempty" jsonschema_description:"Keyword filter on name or goal"`
	Kind        string `json:"kind,omitempty" jsonschema:"enum=bot,enum=reminder" jsonschema_description:"Filter kind"`
	Schedule    string `json:"schedule,omitempty" jsonschema:"enum=once,enum=daily,enum=weekly,enum=interval" jsonschema_description:"Filter schedule type"`
	Enabled     *bool  `json:"enabled,omitempty" jsonschema_description:"Filter enabled state"`
	IncludeRuns bool   `json:"include_runs,omitempty" jsonschema_description:"Include up to 10 recent runs"`
}

type scheduleRunSummary struct {
	TaskID      string `json:"task_id"`
	ScheduledAt string `json:"scheduled_at,omitempty"`
	Attempts    int    `json:"attempts,omitempty"`
	RetryAt     string `json:"retry_at,omitempty"`
	State       string `json:"state"`
	Message     string `json:"message,omitempty"`
	UpdatedAt   string `json:"updated_at,omitempty"`
}

type scheduleListItem struct {
	ID              string               `json:"id"`
	Name            string               `json:"name"`
	Goal            string               `json:"goal"`
	Kind            string               `json:"kind"`
	Schedule        string               `json:"schedule"`
	Enabled         bool                 `json:"enabled"`
	Status          string               `json:"status"`
	StatusLabel     string               `json:"status_label"`
	Zone            string               `json:"zone,omitempty"`
	At              string               `json:"at,omitempty"`
	Weekdays        []int                `json:"weekdays,omitempty"`
	IntervalSeconds int64                `json:"interval_seconds,omitempty"`
	RunAt           string               `json:"run_at,omitempty"`
	NextAt          string               `json:"next_at,omitempty"`
	LastTaskID      string               `json:"last_task_id,omitempty"`
	LastRun         *scheduleRunSummary  `json:"last_run,omitempty"`
	RecentRuns      []scheduleRunSummary `json:"recent_runs,omitempty"`
	Site            string               `json:"site,omitempty"`
	SourceTask      string               `json:"source_task,omitempty"`
	LessonTask      string               `json:"lesson_task,omitempty"`
}

// Route standalone schedule requests into a new task when a Bot is busy.
const reminderDuration = `[0-9零一二两三四五六七八九十百半]+[ \t]*(秒钟?|分钟?|小时|天|周)`
const reminderTime = `(` + reminderDuration + `[ \t]*(之|以)?后|过[ \t]*` + reminderDuration +
	`|稍后|每[天周日]|工作日|今[天早晚]|明[天早晚]|后天|下周|上午|下午)`

var scheduleAction = regexp.MustCompile(`(?i)^(创建|新建|添加|建立|安排|设置)[ \t]*(一个|一条|个)?[ \t]*(Botora[ \t]*(里的|内的|里|内|的)?[ \t]*)?(定时任务|定时例程|提醒([，,：:]|$))`)
var scheduleQueryVerb = regexp.MustCompile(`(?i)^(查看|列出|查询|检查|看看|查)[ \t]*(一下|下)?[ \t]*(((当前|现在|目前|已有|所有|全部|这个|该|我)[ \t]*(的)?[ \t]*(Bot[ \t]*(的)?[ \t]*)?)?(Botora[ \t]*(里的|内的|里|内|的)?[ \t]*)?|(Botora[ \t]*(里的|内的|里|内|的)?[ \t]*)?((当前|现在|目前|已有|所有|全部)[ \t]*(的)?[ \t]*)?)(有哪些[ \t]*)?(定时任务|定时例程)(列表)?[ \t？?。!！]*$`)
var scheduleQueryHave = regexp.MustCompile(`(?i)^((我|当前[ \t]*Bot|这个[ \t]*Bot)[ \t]*(的)?[ \t]*)?(当前|现在|目前|还)?[ \t]*有哪些[ \t]*(Botora[ \t]*(里的|内的|里|内|的)?[ \t]*)?(定时任务|定时例程)[ \t？?。!！]*$`)
var reminderRequest = regexp.MustCompile(`^(` + reminderTime + `[^，,。！？\n]{0,12}[，, ]*提醒我|提醒我[，, \t]*` + reminderTime + `)`)
var englishScheduleRequest = regexp.MustCompile(`(?i)^(please )?(remind me\b|(create|set|add|schedule) (a |an )?(botora )?(scheduled task|reminder)\b|(list|show|check|view|get) (my |the |current |existing |all )?(botora )?(scheduled tasks|schedules|routines)\b[ \t?.!]*$)`)

func nativeScheduleRequest(goal string) bool {
	text := strings.TrimSpace(goal)
	if len(strings.FieldsFunc(text, func(r rune) bool { return r == '。' || r == '\n' })) > 1 {
		return false
	}
	lower := strings.ToLower(text)
	for _, host := range []string{"windows 计划任务", "windows计划任务", "windows task schedul", "系统计划任务", "系统任务计划", "任务计划程序", "schtasks", "crontab", "cron job"} {
		if strings.Contains(lower, host) {
			return false
		}
	}
	for _, then := range []string{"另外", "同时", "并立即", "然后现在", "and then ", "also "} {
		if strings.Contains(lower, then) {
			return false
		}
	}
	for _, prefix := range []string{"麻烦帮我", "麻烦", "请帮我", "请你", "请", "帮我", "给我"} {
		if rest, ok := strings.CutPrefix(text, prefix); ok {
			text = strings.TrimLeft(rest, " ，,")
			break
		}
	}
	return scheduleAction.MatchString(text) || scheduleQueryVerb.MatchString(text) || scheduleQueryHave.MatchString(text) || reminderRequest.MatchString(text) || englishScheduleRequest.MatchString(text)
}

func (a *assistantRun) scheduleTool(gen uint64) tool.BaseTool {
	return newGatedTool(a, gen, scheduleToolName,
		"Create a persistent Botora app schedule for the current Bot from an explicit user request. Preserve the full goal in the task description. At the specified time the Bot executes the goal and returns results in this chat. Use kind=reminder for fixed-text reminders. Never create desktop or operating system schedules.",
		a.createSchedule)
}

func (a *assistantRun) listScheduleTool(gen uint64) tool.BaseTool {
	return newGatedTool(a, gen, listScheduleToolName,
		"List or query the current Bot's Botora schedules (status, rule, next_at, last_run). Call {} for all or filter.",
		a.listSchedules)
}

func (a *assistantRun) createSchedule(ctx context.Context, in scheduleInput) (any, error) {
	var runAt int64
	zone := time.Local
	if in.RunAt != "" {
		value, err := time.Parse(time.RFC3339, in.RunAt)
		if err != nil {
			return nil, errors.New("请选择带时区偏移的触发时间")
		}
		runAt = value.Unix()
		zone = value.Location()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if a.isUntrustedTainted() {
		canonical, _ := json.Marshal(in)
		sum := sha256.Sum256(canonical)
		confirmKey := fmt.Sprintf("create_schedule:%x", sum)
		if !a.consumeHostApproval(confirmKey, "") {
			desc := fmt.Sprintf("当前任务已读取非对话框数据，为防止间接提示词注入，请确认是否创建定时任务：\n名称：%s\n周期：%s\n执行内容：%s",
				clipHostNotice(in.Name, 60), in.Schedule, clipHostDescription(in.Goal, 220))
			return a.requestActionConfirmation(ctx, confirmKey, "确认创建定时任务「"+clipHostNotice(in.Name, 40)+"」", desc, "创建定时任务「"+clipHostNotice(in.Name, 40)+"」")
		}
	}
	a.s.mu.Lock()
	task := a.r.t
	a.s.mu.Unlock()
	item, err := a.s.db.AddRoutineForTask(store.Routine{
		BotID: task.BotID, Name: in.Name, Goal: in.Goal, Kind: in.Kind, Schedule: in.Schedule,
		RunAt: runAt, IntervalSeconds: in.IntervalSeconds, Weekdays: in.Weekdays,
		Zone: in.Zone, At: in.At,
	}, task.ID, task.Version, time.Now(), in.DelaySeconds)
	if err != nil {
		if errors.Is(err, store.ErrSchedule) || errors.Is(err, store.ErrRoutineSpec) {
			return nil, err
		}
		return nil, errors.New("未能保存 Botora 定时任务")
	}
	if loc, err := time.LoadLocation(item.Zone); err == nil && item.Zone != "" {
		zone = loc
	}
	receipt := map[string]string{
		"id": item.ID, "name": item.Name, "kind": item.Kind, "schedule": item.Schedule,
		"saved_in": "Botora · 定时任务",
	}
	if item.Next > 0 {
		receipt["next_at"] = time.Unix(item.Next, 0).In(zone).Format(time.RFC3339)
	}
	return receipt, nil
}

func (a *assistantRun) listSchedules(ctx context.Context, in listScheduleInput) (any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(in.ID)
	query := strings.TrimSpace(in.Query)
	kind := strings.TrimSpace(in.Kind)
	schedule := strings.TrimSpace(in.Schedule)
	if utf8.RuneCountInString(id) > 128 || strings.ContainsRune(id, 0) {
		return nil, &toolInputError{"定时任务 ID 格式无效"}
	}
	if utf8.RuneCountInString(query) > 200 || strings.ContainsRune(query, 0) {
		return nil, &toolInputError{"查询关键字最多 200 个字符且不能包含非法字符"}
	}
	if kind != "" && kind != store.RoutineBot && kind != store.RoutineReminder {
		return nil, &toolInputError{"kind 仅支持 bot 或 reminder"}
	}
	if schedule != "" && schedule != store.ScheduleOnce && schedule != store.ScheduleDaily && schedule != store.ScheduleWeekly && schedule != store.ScheduleInterval {
		return nil, &toolInputError{"schedule 仅支持 once、daily、weekly 或 interval"}
	}

	a.s.mu.Lock()
	botID := a.r.t.BotID
	a.s.mu.Unlock()

	routines, err := a.s.db.Routines(botID)
	if err != nil {
		return nil, errors.New("无法读取当前 Bot 的定时任务列表")
	}

	now := time.Now()
	includeRuns := in.IncludeRuns || id != ""
	queryLower := strings.ToLower(query)
	items := make([]scheduleListItem, 0, len(routines))
	for _, r := range routines {
		if id != "" && r.ID != id {
			continue
		}
		if kind != "" && r.Kind != kind {
			continue
		}
		if schedule != "" && r.Schedule != schedule {
			continue
		}
		if in.Enabled != nil && r.Enabled != *in.Enabled {
			continue
		}
		if queryLower != "" &&
			!strings.Contains(strings.ToLower(r.Name), queryLower) &&
			!strings.Contains(strings.ToLower(r.Goal), queryLower) {
			continue
		}

		loc := routineLocation(r.Zone)
		status, statusLabel := routineStatusInfo(r, now)
		item := scheduleListItem{
			ID:              r.ID,
			Name:            r.Name,
			Goal:            r.Goal,
			Kind:            r.Kind,
			Schedule:        r.Schedule,
			Enabled:         r.Enabled,
			Status:          status,
			StatusLabel:     statusLabel,
			Zone:            r.Zone,
			At:              r.At,
			Weekdays:        r.Weekdays,
			IntervalSeconds: r.IntervalSeconds,
			LastTaskID:      r.Last,
			Site:            r.Site,
			SourceTask:      r.Source,
			LessonTask:      r.Lesson,
		}
		if r.RunAt > 0 {
			item.RunAt = time.Unix(r.RunAt, 0).In(loc).Format(time.RFC3339)
		}
		if r.Enabled && r.Next > 0 {
			item.NextAt = time.Unix(r.Next, 0).In(loc).Format(time.RFC3339)
		}
		if r.Last != "" {
			runs, err := a.s.db.RoutineRuns(botID, r.ID, 0)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return nil, errors.New("无法读取定时任务执行记录")
			}
			if len(runs) > 0 {
				latest := summarizeRoutineRun(runs[0], loc)
				item.LastRun = &latest
				if includeRuns {
					limit := min(len(runs), 10)
					item.RecentRuns = make([]scheduleRunSummary, 0, limit)
					for _, run := range runs[:limit] {
						item.RecentRuns = append(item.RecentRuns, summarizeRoutineRun(run, loc))
					}
				}
			} else if t, err := a.s.db.Task(r.Last); err == nil {
				item.LastRun = &scheduleRunSummary{
					TaskID:    t.ID,
					State:     t.State,
					Message:   t.Message,
					UpdatedAt: formatStoreTimestamp(t.Updated, loc),
				}
			}
		}
		items = append(items, item)
	}

	a.event("tool_step", fmt.Sprintf("已查看当前 Bot 定时任务列表（%d 条）", len(items)))
	return map[string]any{
		"bot_id":     botID,
		"saved_in":   "Botora · 定时任务",
		"current_at": now.Format(time.RFC3339),
		"total":      len(routines),
		"count":      len(items),
		"schedules":  items,
	}, nil
}

func routineLocation(zoneName string) *time.Location {
	if zoneName != "" {
		if loc, err := time.LoadLocation(zoneName); err == nil {
			return loc
		}
	}
	return time.Local
}

func routineStatusInfo(r store.Routine, now time.Time) (status, label string) {
	if r.Enabled {
		return "enabled", "已启用"
	}
	if r.Schedule == store.ScheduleOnce && r.Last != "" {
		return "triggered", "已触发"
	}
	if r.Schedule == store.ScheduleOnce && r.RunAt > 0 && r.RunAt <= now.Unix() {
		return "expired", "已过期"
	}
	return "paused", "已暂停"
}

func summarizeRoutineRun(run store.RoutineRun, loc *time.Location) scheduleRunSummary {
	summary := scheduleRunSummary{
		TaskID:    run.TaskID,
		Attempts:  run.Attempts,
		State:     run.State,
		Message:   run.Message,
		UpdatedAt: formatStoreTimestamp(run.Updated, loc),
	}
	if run.ScheduledAt > 0 {
		summary.ScheduledAt = time.Unix(run.ScheduledAt, 0).In(loc).Format(time.RFC3339)
	}
	if run.RetryAt > 0 {
		summary.RetryAt = time.Unix(run.RetryAt, 0).In(loc).Format(time.RFC3339)
	}
	return summary
}

func formatStoreTimestamp(raw string, loc *time.Location) string {
	if raw == "" {
		return ""
	}
	if parsed, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return parsed.In(loc).Format(time.RFC3339)
	}
	return raw
}
