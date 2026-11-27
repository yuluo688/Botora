package tasks

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"botora/internal/store"
	"github.com/cloudwego/eino/components/tool"
)

const scheduleToolName = "create_botora_schedule"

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
	Site            string `json:"site,omitempty" jsonschema_description:"兼容旧的固定公开网页流程。新任务直接在 goal 保留用户提供的网址，无需填写此字段。"`
}

// Route standalone schedule requests into a new task when a Bot is busy.
const reminderDuration = `[0-9零一二两三四五六七八九十百半]+[ \t]*(秒钟?|分钟?|小时|天|周)`
const reminderTime = `(` + reminderDuration + `[ \t]*(之|以)?后|过[ \t]*` + reminderDuration +
	`|稍后|每[天周日]|工作日|今[天早晚]|明[天早晚]|后天|下周|上午|下午)`

var scheduleAction = regexp.MustCompile(`(?i)^(创建|新建|添加|建立|安排|设置)[ \t]*(一个|一条|个)?[ \t]*(Botora[ \t]*(里的|内的|里|内|的)?[ \t]*)?(定时任务|定时例程|提醒([，,：:]|$))`)
var reminderRequest = regexp.MustCompile(`^(` + reminderTime + `[^，,。！？\n]{0,12}[，, ]*提醒我|提醒我[，, \t]*` + reminderTime + `)`)
var englishScheduleRequest = regexp.MustCompile(`(?i)^(please )?(remind me\b|(create|set|add|schedule) (a |an )?(botora )?(scheduled task|reminder)\b)`)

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
	return scheduleAction.MatchString(text) || reminderRequest.MatchString(text) || englishScheduleRequest.MatchString(text)
}

func (a *assistantRun) scheduleTool(gen uint64) tool.BaseTool {
	return newGatedTool(a, gen, scheduleToolName,
		"Create a persistent Botora app schedule for the current Bot from an explicit user request. Preserve the full goal in the task description. At the specified time the Bot executes the goal and returns results in this chat. Use kind=reminder for fixed-text reminders. Never create desktop or operating system schedules.",
		a.createSchedule)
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
	if in.Site != "" && !a.s.ChatOpenEnabled() {
		return nil, errors.New("这条公开网页任务需要可用的 Bot 浏览器")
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
		Zone: in.Zone, At: in.At, Site: in.Site,
	}, task.ID, task.Version, time.Now(), in.DelaySeconds)
	if err != nil {
		if errors.Is(err, store.ErrSchedule) || errors.Is(err, store.ErrRoutineSpec) || errors.Is(err, store.ErrRoutineSite) {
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
