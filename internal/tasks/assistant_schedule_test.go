package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"botora/internal/store"
	"botora/internal/teststore"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

const reminderRequestText = "创建一个定时任务，30秒后提醒我任务完毕"

type scheduleModel struct{}

func (m scheduleModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	var schedule, listSchedule, host bool
	for _, tool := range tools {
		schedule = schedule || tool.Name == scheduleToolName
		listSchedule = listSchedule || tool.Name == listScheduleToolName
		host = host || tool.Name == "host_exec"
	}
	if !schedule || !listSchedule || !host {
		return nil, errors.New("schedule request did not retain the configured tools")
	}
	return m, nil
}

func (m scheduleModel) Stream(ctx context.Context, messages []*schema.Message, options ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	result, err := m.Generate(ctx, messages, options...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{result}), nil
}

func (m scheduleModel) Generate(_ context.Context, messages []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	var hasPrompt, hasPolicy bool
	var receipts []string
	for _, message := range messages {
		switch message.Role {
		case schema.User:
			hasPrompt = hasPrompt || message.Content == reminderRequestText
		case schema.System:
			hasPolicy = hasPolicy || strings.Contains(message.Content, scheduleToolName) && strings.Contains(message.Content, "默认指 Botora")
		case schema.Tool:
			var result struct {
				ID      string `json:"id"`
				Next    string `json:"next_at"`
				SavedIn string `json:"saved_in"`
			}
			if err := json.Unmarshal([]byte(message.Content), &result); err != nil ||
				result.ID == "" || result.Next == "" || !strings.HasPrefix(result.SavedIn, "Botora") {
				return nil, fmt.Errorf("invalid persisted schedule receipt: %s", message.Content)
			}
			receipts = append(receipts, result.ID)
		}
	}
	if !hasPrompt || !hasPolicy {
		return nil, errors.New("missing natural-language request or Botora schedule policy")
	}
	if len(receipts) >= 2 {
		if receipts[0] != receipts[1] {
			return nil, errors.New("replayed tool call created a second schedule")
		}
		return schema.AssistantMessage("已在 Botora 创建 30 秒后的提醒。", nil), nil
	}
	return schema.AssistantMessage("", []schema.ToolCall{{
		ID: fmt.Sprintf("schedule-%d", len(receipts)), Type: "function",
		Function: schema.FunctionCall{
			Name: scheduleToolName, Arguments: `{"name":"任务完毕","goal":"任务完毕","kind":"reminder","schedule":"once","delay_seconds":30}`,
		},
	}}), nil
}

func TestDirectChatCreatesAndDeliversNativeSchedule(t *testing.T) {
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.UpdateBotHostControl("b1", store.HostControlFull); err != nil {
		t.Fatal(err)
	}
	service := New(t.Context(), db, nil, Options{ProductionModel: scheduleModel{}, Interval: 10 * time.Millisecond})
	defer service.Close()
	start := time.Now().Unix()
	task, err := service.SubmitMessage("b1", "", "native-schedule-test", reminderRequestText, nil, nil, true, "")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	poll := time.NewTicker(20 * time.Millisecond)
	defer poll.Stop()
	for {
		task, err = db.Task(task.ID)
		if err != nil || task.State == "failed" {
			t.Fatalf("chat task failed: %+v %v", task, err)
		}
		if task.State == "succeeded" {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("chat task did not finish: %+v", task)
		case <-poll.C:
		}
	}
	list, err := db.Routines("b1")
	if err != nil || len(list) != 1 {
		t.Fatalf("expected a single persisted schedule: %+v %v", list, err)
	}
	item := list[0]
	if item.Kind != store.RoutineReminder || item.Schedule != store.ScheduleOnce ||
		item.Goal != "任务完毕" || item.Next < start+30 || item.Next > time.Now().Unix()+31 {
		t.Fatalf("wrong reminder: %+v", item)
	}
	if err := service.ApplySettings(Options{}, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	for _, instant := range []int64{item.Next - 1, item.Next, item.Next + 1} {
		if err := db.FireAvailableRoutines(time.Unix(instant, 0), service.ChatEnabled()); err != nil {
			t.Fatal(err)
		}
	}
	conversation, err := db.Conversation("b1", 0)
	if err != nil || len(conversation.Turns) != 2 {
		t.Fatalf("expected original turn and single reminder: %+v %v", conversation, err)
	}
	turn := conversation.Turns[1]
	if turn.Reply != "任务完毕" || !turn.PromptDeleted || turn.Prompt != "" || turn.State != "succeeded" {
		t.Fatalf("reminder did not arrive in the Bot's direct conversation: %+v", turn)
	}
	list, err = db.Routines("b1")
	if err != nil || len(list) != 1 || list[0].Enabled || list[0].Last != turn.TaskID {
		t.Fatalf("one-time reminder is not marked complete: %+v %v", list, err)
	}
}

func TestNativeScheduleRequestsUseToolEnabledQueue(t *testing.T) {
	a := newTestAssistant(t)
	a.s.active = map[string]*run{a.r.t.ID: a.r}
	for i, prompt := range []string{reminderRequestText, "提醒我 30 秒后关火", "请帮我 30 秒后提醒我取文件", "查看当前 Bot 的定时任务列表", "查询现在有哪些定时任务"} {
		queued, err := a.s.SubmitMessage("b1", "", fmt.Sprintf("queued-reminder-%d", i), prompt, nil, nil, true, "")
		if err != nil || queued.State != "queued" || a.r.gen != 1 {
			t.Fatalf("request %q was routed into an active task's tool-free interjection: %+v %v", prompt, queued, err)
		}
	}
	for text, want := range map[string]bool{
		"麻烦帮我过五分钟提醒我关火":            true,
		"提醒我下周一早上例会":               true,
		"请 新建 一个 Botora 里的定时任务":    true,
		"请帮我每天 9 点提醒我喝水":           true,
		"remind me in 30 seconds":  true,
		"查看当前 Bot 的定时任务列表":         true,
		"列出已有定时任务":                 true,
		"查询现在有哪些定时任务":              true,
		"我有哪些定时任务？":                true,
		"帮我查一下当前 Bot 有哪些定时例程":      true,
		"list botora schedules":    true,
		"check my scheduled tasks": true,
		"请在 Windows 任务计划程序创建计划任务":  false,
		"查看 Windows 计划任务":          false,
		"创建一个定时任务，30秒后提醒我下班。另外，看看本地文件。": false,
		"如何创建定时任务？": false,
		"如何查看定时任务？": false,
		"查看定时任务的源码": false,
		"请帮我打包本地文件": false,
	} {
		if got := nativeScheduleRequest(text); got != want {
			t.Errorf("nativeScheduleRequest(%q) = %v, want %v", text, got, want)
		}
	}
}

func TestListBotoraSchedulesFiltersIsolationAndRuns(t *testing.T) {
	_, db, r, a := newHostTestRun(t, store.HostControlStandard)
	botID := r.t.BotID
	otherBot := "b1"
	if otherBot == botID {
		created, err := db.CreateBot("另一个助手", "协作者", "")
		if err != nil {
			t.Fatal(err)
		}
		otherBot = created.ID
	}

	tools := testToolsMap(t, a)
	listTool := tools[listScheduleToolName]
	if listTool == nil {
		t.Fatalf("missing %s", listScheduleToolName)
	}

	emptyRaw, err := listTool.InvokableRun(t.Context(), "")
	if err != nil {
		t.Fatalf("empty list failed: %v", err)
	}
	var emptyOut struct {
		BotID     string             `json:"bot_id"`
		Total     int                `json:"total"`
		Count     int                `json:"count"`
		CurrentAt string             `json:"current_at"`
		Schedules []scheduleListItem `json:"schedules"`
	}
	if err := json.Unmarshal([]byte(emptyRaw), &emptyOut); err != nil ||
		emptyOut.BotID != botID || emptyOut.Total != 0 || emptyOut.Count != 0 || emptyOut.CurrentAt == "" || len(emptyOut.Schedules) != 0 {
		t.Fatalf("unexpected empty schedule output: raw=%s err=%v", emptyRaw, err)
	}

	now := time.Now()
	daily, err := db.AddRoutine(store.Routine{
		BotID:    botID,
		Name:     "每日早报",
		Goal:     "整理今天要闻",
		Kind:     store.RoutineBot,
		Schedule: store.ScheduleDaily,
		Zone:     "Asia/Shanghai",
		At:       "09:00",
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	weekly, err := db.AddRoutine(store.Routine{
		BotID:    botID,
		Name:     "周会提醒",
		Goal:     "准备周会材料",
		Kind:     store.RoutineReminder,
		Schedule: store.ScheduleWeekly,
		Zone:     "Asia/Shanghai",
		At:       "14:30",
		Weekdays: []int{1, 5},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ToggleRoutine(botID, weekly.ID, false, now); err != nil {
		t.Fatal(err)
	}
	onceReminder, err := db.AddRoutineWithDelay(store.Routine{
		BotID:    botID,
		Name:     "喝水提醒",
		Goal:     "记得喝水",
		Kind:     store.RoutineReminder,
		Schedule: store.ScheduleOnce,
	}, now, 10)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.FireAvailableRoutines(time.Unix(onceReminder.Next, 0), false); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AddRoutine(store.Routine{
		BotID:    otherBot,
		Name:     "其他 Bot 任务",
		Goal:     "不应被当前 Bot 看到",
		Kind:     store.RoutineBot,
		Schedule: store.ScheduleDaily,
		Zone:     "Asia/Shanghai",
		At:       "10:00",
	}, now); err != nil {
		t.Fatal(err)
	}

	allRaw, err := listTool.InvokableRun(t.Context(), `{}`)
	if err != nil {
		t.Fatalf("list all failed: %v", err)
	}
	var allOut struct {
		Total     int                `json:"total"`
		Count     int                `json:"count"`
		Schedules []scheduleListItem `json:"schedules"`
	}
	if err := json.Unmarshal([]byte(allRaw), &allOut); err != nil {
		t.Fatalf("unmarshal all schedules failed: %v (%s)", err, allRaw)
	}
	if allOut.Total != 3 || allOut.Count != 3 || len(allOut.Schedules) != 3 {
		t.Fatalf("expected 3 schedules for %s only, got %+v", botID, allOut)
	}
	byID := map[string]scheduleListItem{}
	for _, item := range allOut.Schedules {
		if item.Name == "其他 Bot 任务" {
			t.Fatalf("leaked other bot schedule: %+v", item)
		}
		byID[item.ID] = item
	}
	if item := byID[daily.ID]; item.Status != "enabled" || item.StatusLabel != "已启用" || item.NextAt == "" || len(item.RecentRuns) != 0 {
		t.Fatalf("unexpected daily schedule item: %+v", item)
	}
	if item := byID[weekly.ID]; item.Status != "paused" || item.StatusLabel != "已暂停" || item.NextAt != "" || len(item.Weekdays) != 2 {
		t.Fatalf("unexpected paused weekly schedule item: %+v", item)
	}
	if item := byID[onceReminder.ID]; item.Status != "triggered" || item.StatusLabel != "已触发" || item.LastTaskID == "" || item.LastRun == nil || item.LastRun.State != "succeeded" || len(item.RecentRuns) != 0 {
		t.Fatalf("unexpected triggered once reminder item: %+v", item)
	}

	// Query by exact ID automatically includes recent_runs.
	idRaw, err := listTool.InvokableRun(t.Context(), fmt.Sprintf(`{"id":%q}`, onceReminder.ID))
	if err != nil {
		t.Fatalf("query by id failed: %v", err)
	}
	var idOut struct {
		Total     int                `json:"total"`
		Count     int                `json:"count"`
		Schedules []scheduleListItem `json:"schedules"`
	}
	if err := json.Unmarshal([]byte(idRaw), &idOut); err != nil || idOut.Total != 3 || idOut.Count != 1 || len(idOut.Schedules[0].RecentRuns) != 1 {
		t.Fatalf("expected single match with recent_runs: raw=%s err=%v", idRaw, err)
	}

	// Query by keyword, enabled, kind, schedule, and include_runs.
	filteredRaw, err := listTool.InvokableRun(t.Context(), `{"query":"喝水","kind":"reminder","schedule":"once","enabled":false,"include_runs":true}`)
	if err != nil {
		t.Fatalf("filtered query failed: %v", err)
	}
	if !strings.Contains(filteredRaw, `"count":1`) || !strings.Contains(filteredRaw, `"recent_runs"`) || !strings.Contains(filteredRaw, onceReminder.ID) {
		t.Fatalf("unexpected filtered output: %s", filteredRaw)
	}

	// Invalid filter value returns clean tool error.
	badRaw, err := listTool.InvokableRun(t.Context(), `{"kind":"unknown"}`)
	if err != nil || !strings.Contains(badRaw, `"error"`) {
		t.Fatalf("expected clean tool error for invalid kind, got out=%s err=%v", badRaw, err)
	}

	// Listing own schedules must not taint the task or block creating a schedule in the same turn.
	if a.isUntrustedTainted() {
		t.Fatal("listing own schedules must not taint assistant run")
	}
	createdRaw, err := tools[scheduleToolName].InvokableRun(t.Context(), `{"name":"续建提醒","goal":"收尾","kind":"reminder","schedule":"once","delay_seconds":30}`)
	if err != nil || strings.Contains(createdRaw, `"waiting_for_user_confirmation":true`) || !strings.Contains(createdRaw, `"saved_in"`) {
		t.Fatalf("expected create after list without taint pause, got out=%s err=%v", createdRaw, err)
	}
	events, err := db.Events(r.t.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	foundStep := false
	for _, ev := range events {
		if ev.Type == "tool_step" && strings.Contains(ev.Message, "已查看当前 Bot 定时任务列表") {
			foundStep = true
			break
		}
	}
	if !foundStep {
		t.Fatalf("expected tool_step event for list_botora_schedules, got %+v", events)
	}
}

const listScheduleRequestText = "查看当前 Bot 的定时任务列表"

type listScheduleModel struct{}

func (m listScheduleModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	for _, tool := range tools {
		if tool.Name == listScheduleToolName {
			return m, nil
		}
	}
	return nil, errors.New("missing list_botora_schedules tool")
}

func (m listScheduleModel) Stream(ctx context.Context, messages []*schema.Message, options ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	result, err := m.Generate(ctx, messages, options...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{result}), nil
}

func (m listScheduleModel) Generate(_ context.Context, messages []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	var hasPolicy bool
	var toolReplies []string
	for _, message := range messages {
		switch message.Role {
		case schema.System:
			hasPolicy = hasPolicy || strings.Contains(message.Content, listScheduleToolName)
		case schema.Tool:
			toolReplies = append(toolReplies, message.Content)
		}
	}
	if !hasPolicy {
		return nil, errors.New("missing list_botora_schedules instruction in system prompt")
	}
	if len(toolReplies) == 0 {
		return schema.AssistantMessage("", []schema.ToolCall{{
			ID: "list-0", Type: "function",
			Function: schema.FunctionCall{Name: listScheduleToolName, Arguments: `{}`},
		}}), nil
	}
	if !strings.Contains(toolReplies[0], `"早间巡检"`) || strings.Contains(toolReplies[0], `"其他Bot任务"`) {
		return nil, fmt.Errorf("unexpected schedule list result: %s", toolReplies[0])
	}
	return schema.AssistantMessage("当前 Bot 有 1 个已启用的定时任务：早间巡检。", nil), nil
}

func TestDirectChatListsCurrentBotSchedules(t *testing.T) {
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	b2, err := db.CreateBot("二号", "协作", "")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if _, err := db.AddRoutine(store.Routine{
		BotID: "b1", Name: "早间巡检", Goal: "检查日志", Kind: store.RoutineBot,
		Schedule: store.ScheduleDaily, Zone: "Asia/Shanghai", At: "08:30",
	}, now); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AddRoutine(store.Routine{
		BotID: b2.ID, Name: "其他Bot任务", Goal: "隔离测试", Kind: store.RoutineBot,
		Schedule: store.ScheduleDaily, Zone: "Asia/Shanghai", At: "09:30",
	}, now); err != nil {
		t.Fatal(err)
	}
	service := New(t.Context(), db, nil, Options{ProductionModel: listScheduleModel{}, Interval: 10 * time.Millisecond})
	defer service.Close()
	task, err := service.SubmitMessage("b1", "", "list-schedule-test", listScheduleRequestText, nil, nil, true, "")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	poll := time.NewTicker(20 * time.Millisecond)
	defer poll.Stop()
	for {
		task, err = db.Task(task.ID)
		if err != nil || task.State == "failed" {
			t.Fatalf("list schedule chat task failed: %+v %v", task, err)
		}
		if task.State == "succeeded" {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("list schedule chat task did not finish: %+v", task)
		case <-poll.C:
		}
	}
	reply, err := db.ChatReply(task.ID)
	if err != nil || !strings.Contains(reply, "早间巡检") {
		t.Fatalf("unexpected reply: %q err=%v", reply, err)
	}
}
