package tasks

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"botora/internal/mcp"
	"botora/internal/skill"
	"botora/internal/store"
	"botora/internal/teststore"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

type factoryMockModel struct {
	step     *atomic.Int32
	hasTools bool
}

func (m factoryMockModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	m.hasTools = len(tools) > 0
	return m, nil
}

func (m factoryMockModel) Stream(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	reply, err := m.Generate(ctx, input, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{reply}), nil
}

func (m factoryMockModel) Generate(_ context.Context, input []*schema.Message, opts ...model.Option) (*schema.Message, error) {
	hasTools := m.hasTools || len(model.GetCommonOptions(&model.Options{}, opts...).Tools) > 0
	if !hasTools {
		return schema.AssistantMessage(`{"role":"专注代码评审、重构优化与缺陷排查的专家助手。","greeting":"你好！我是代码审校员，擅长帮你发现代码隐患并给出简洁修改方案，随时把代码发给我吧。"}`, nil), nil
	}
	switch m.step.Add(1) {
	case 1:
		return schema.AssistantMessage("", []schema.ToolCall{{
			ID:       "call-bot",
			Type:     "function",
			Function: schema.FunctionCall{Name: createBotToolName, Arguments: `{"name":"代码审校员"}`},
		}}), nil
	case 2:
		return schema.AssistantMessage("", []schema.ToolCall{{
			ID:       "call-group",
			Type:     "function",
			Function: schema.FunctionCall{Name: createGroupToolName, Arguments: `{"name":"研发评审组","topic":"协作审校新需求","member_ids":["b1","b2"]}`},
		}}), nil
	default:
		var lastTool string
		for _, msg := range input {
			if msg.Role == schema.Tool {
				lastTool = msg.Content
			}
		}
		return schema.AssistantMessage("已为你创建新 Bot 并拉好群聊："+lastTool, nil), nil
	}
}

func TestBotCanCreateBotAndGroupWithAutoRoleRandomAppearanceAndWelcome(t *testing.T) {
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	mock := factoryMockModel{step: &atomic.Int32{}}
	svc := New(t.Context(), db, nil, Options{ProductionModel: mock})
	defer svc.Close()

	task, err := svc.SubmitMessage("b1", "", "create-team-task", "帮我建一个叫代码审校员的新 Bot，再建个群聊一起协作", nil, nil, true, "")
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		current, err := db.Task(task.ID)
		if err != nil {
			t.Fatal(err)
		}
		if current.State == "succeeded" {
			break
		}
		if current.State == "failed" || current.State == "cancelled" || current.State == "interrupted" {
			events, _ := db.Events(task.ID, 0)
			t.Fatalf("task ended in unexpected state %q: %s (events=%+v)", current.State, current.Message, events)
		}
	}
	finalTask, err := db.Task(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if finalTask.State != "succeeded" {
		t.Fatalf("timed out waiting for task completion, state=%q msg=%s", finalTask.State, finalTask.Message)
	}
	b1Conv, err := db.Conversation("b1", 0)
	if err != nil || len(b1Conv.Turns) == 0 || !strings.Contains(b1Conv.Turns[len(b1Conv.Turns)-1].Reply, "已为你创建新 Bot 并拉好群聊") {
		t.Fatalf("unexpected b1 conversation: %+v err=%v", b1Conv, err)
	}

	b2, err := db.Bot("b2")
	if err != nil {
		t.Fatalf("expected created bot b2: %v", err)
	}
	if b2.Name != "代码审校员" || b2.Role != "专注代码评审、重构优化与缺陷排查的专家助手。" || !b2.Appearance.Valid() {
		t.Fatalf("unexpected b2 profile: %+v", b2)
	}
	conv, err := db.Conversation("b2", 0)
	if err != nil || len(conv.Turns) != 1 || conv.Turns[0].Prompt != "" || !strings.Contains(conv.Turns[0].Reply, "代码审校员") {
		t.Fatalf("expected b2 proactive welcome message, got %+v err=%v", conv, err)
	}

	groups, err := db.Groups()
	if err != nil || len(groups) != 1 || groups[0].Name != "研发评审组" || len(groups[0].MemberIDs) != 2 {
		t.Fatalf("expected created group with 2 members, got %+v err=%v", groups, err)
	}
	events, err := db.Events(task.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	var sawBotsChanged, sawGroupsChanged bool
	for _, ev := range events {
		switch ev.Type {
		case "bots_changed":
			sawBotsChanged = true
		case "groups_changed":
			sawGroupsChanged = true
		}
	}
	if !sawBotsChanged || !sawGroupsChanged {
		t.Fatalf("expected bots_changed and groups_changed events, got %+v", events)
	}

	// Ensure bot cannot escalate privileges by passing host_control=full.
	a := &assistantRun{s: svc, r: &run{t: finalTask, ctx: t.Context(), opt: svc.opt.Load(), gen: 1}, runID: finalTask.ID, hostControl: store.HostControlStandard}
	_, err = a.runCreateBotTool(t.Context(), createBotToolInput{Name: "越权助手", HostControl: store.HostControlFull})
	if err == nil {
		t.Fatal("expected create_bot with host_control=full to be rejected")
	}

	// Ensure created Bot conversation JSON serialization keeps welcome message intact.
	if _, err := json.Marshal(conv); err != nil {
		t.Fatal(err)
	}
}

func TestBotEditDeleteToolSchemasAndDelegationRestriction(t *testing.T) {
	a := &assistantRun{
		s: &Service{},
		r: &run{t: store.Task{BotID: "b1"}, opt: &Options{}},
	}
	for _, base := range []struct {
		name     string
		required string
		tool     interface {
			Info(context.Context) (*schema.ToolInfo, error)
		}
	}{
		{updateBotToolName, "bot_id", a.updateBotTool(1)},
		{deleteBotToolName, "bot_id", a.deleteBotTool(1)},
		{deleteGroupToolName, "group_id", a.deleteGroupTool(1)},
	} {
		info, err := base.tool.Info(t.Context())
		if err != nil || info == nil || info.ParamsOneOf == nil {
			t.Fatalf("%s invalid tool info: %+v err=%v", base.name, info, err)
		}
		js, err := info.ParamsOneOf.ToJSONSchema()
		if err != nil || js == nil {
			t.Fatalf("%s ToJSONSchema failed: %v", base.name, err)
		}
		raw, err := json.Marshal(js)
		if err != nil {
			t.Fatal(err)
		}
		text := string(raw)
		if strings.Contains(text, `"$defs"`) || strings.Contains(text, `"$ref"`) {
			t.Fatalf("%s schema unexpectedly uses $defs/$ref: %s", base.name, text)
		}
		if len(js.Required) != 1 || js.Required[0] != base.required {
			t.Fatalf("%s required = %v, want [%s]", base.name, js.Required, base.required)
		}
	}

	// Delegated runs and sub-consultations must not receive create/update/delete bot or group tools.
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a.s.db = db
	a.isDelegated = true
	for _, base := range a.tools(1) {
		info, _ := base.Info(t.Context())
		if info.Name == createBotToolName || info.Name == updateBotToolName || info.Name == deleteBotToolName || info.Name == createGroupToolName || info.Name == deleteGroupToolName {
			t.Fatalf("delegated run unexpectedly received bot management tool %q", info.Name)
		}
	}
	consultTools := a.consultToolsForBot(t.Context(), store.Bot{ID: "b1"}, []string{"b2", "b1"})
	for _, base := range consultTools {
		info, _ := base.Info(t.Context())
		if info.Name == createBotToolName || info.Name == updateBotToolName || info.Name == deleteBotToolName || info.Name == createGroupToolName || info.Name == deleteGroupToolName {
			t.Fatalf("consult run unexpectedly received bot management tool %q", info.Name)
		}
	}
}

func TestBotCanInspectAndUpdateSelfAndCollaboratorBots(t *testing.T) {
	dir := t.TempDir()
	db, err := teststore.OpenWithBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	skills, err := skill.NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := skills.SaveItem(skill.Item{ID: "writer-skill", Name: "写作规范", Description: "规范排版", Enabled: true, Content: "请保持简洁"}); err != nil {
		t.Fatal(err)
	}
	if _, err := skills.SaveItem(skill.Item{ID: "disabled-skill", Name: "停用技能", Description: "已关闭", Enabled: false, Content: "停用"}); err != nil {
		t.Fatal(err)
	}

	b2, err := db.CreateBot("target-bot", "初号助手", "负责资料初筛", store.DefaultBotAppearance())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateGroup("list-group", "测试群聊", "检查列表", "discuss", 0, []string{"b1", b2.ID}); err != nil {
		t.Fatal(err)
	}
	mock := factoryMockModel{step: &atomic.Int32{}}
	opt := Options{
		ProductionModel: mock,
		Models: map[string]model.ToolCallingChatModel{
			ModelKey("prov-alt", "alt-model"): mock,
		},
		ModelCatalog: []ModelChoice{
			{ProviderID: "prov-alt", ProviderName: "备用提供商", ModelID: "alt-model"},
		},
		DefaultProviderID: "prov-main",
		DefaultModelID:    "main-model",
		MCPServers: []mcp.ServerConfig{
			{ID: "mcp-1", Name: "检索服务", Enabled: true, Transport: "http", URL: "https://example.com/mcp"},
			{ID: "mcp-off", Name: "停用服务", Enabled: false, Transport: "http", URL: "https://example.com/off"},
		},
		Skills: skills,
	}
	svc := &Service{db: db}

	task, err := db.SubmitChat("b1", "edit-run", "编辑助手测试", "")
	if err != nil {
		t.Fatal(err)
	}
	claimed, err := db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	a := &assistantRun{
		s:           svc,
		r:           &run{t: claimed, ctx: t.Context(), opt: &opt, gen: 1},
		runID:       task.ID,
		hostControl: store.HostControlStandard,
	}

	// Direct list_collaborator_bots exposes full metadata without secrets.
	listedRaw, err := a.listCollaboratorBots(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	listedBytes, _ := json.Marshal(listedRaw)
	listedText := string(listedBytes)
	for _, want := range []string{`"self_bot_id":"b1"`, `"self":`, `"groups":`, `"测试群聊"`, `"available_models":`, `"prov-alt"`, `"available_mcp_servers":`, `"mcp-1"`, `"available_skills":`, `"writer-skill"`} {
		if !strings.Contains(listedText, want) {
			t.Fatalf("expected %s in list_collaborator_bots output: %s", want, listedText)
		}
	}
	if strings.Contains(listedText, "mcp-off") {
		t.Fatalf("disabled MCP server unexpectedly listed: %s", listedText)
	}

	// Update b2 by unique name with partial appearance, model, extensions, and pin.
	newName := "终极写手"
	newRole := "专注深度写作与校对"
	color := "mint"
	shape := "cat"
	style := "flat"
	eyes := "wink"
	follow := false
	pinned := true
	prov := "prov-alt"
	modelID := "alt-model"
	mcps := []string{"mcp-1"}
	skillIDs := []string{"writer-skill"}
	res, err := a.runUpdateBotTool(t.Context(), updateBotToolInput{
		BotID:                 "初号助手",
		Name:                  &newName,
		Role:                  &newRole,
		AppearanceColor:       &color,
		AppearanceShape:       &shape,
		AppearanceStyle:       &style,
		AppearanceEyes:        &eyes,
		AppearanceFollowState: &follow,
		Pinned:                &pinned,
		ModelProviderID:       &prov,
		ModelID:               &modelID,
		MCPServers:            &mcps,
		Skills:                &skillIDs,
	})
	if err != nil {
		t.Fatalf("runUpdateBotTool failed: %v", err)
	}
	resMap := res.(map[string]any)
	if resMap["updated_self"] != false || resMap["name"] != newName {
		t.Fatalf("unexpected update result: %+v", resMap)
	}
	updatedB2, err := db.Bot(b2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updatedB2.Name != newName || updatedB2.Role != newRole || !updatedB2.Pinned ||
		updatedB2.ModelProviderID != prov || updatedB2.ModelID != modelID ||
		updatedB2.Appearance.Color != "mint" || updatedB2.Appearance.Shape != "cat" ||
		updatedB2.Appearance.Style != "flat" || updatedB2.Appearance.Eyes != "wink" ||
		updatedB2.Appearance.FollowState == nil || *updatedB2.Appearance.FollowState ||
		len(updatedB2.MCPServers) != 1 || updatedB2.MCPServers[0] != "mcp-1" ||
		len(updatedB2.Skills) != 1 || updatedB2.Skills[0] != "writer-skill" {
		t.Fatalf("persisted b2 mismatch: %+v", updatedB2)
	}

	// Self edit with randomize_appearance and reset model back to default.
	randTrue := true
	selfRole := "大管家"
	selfRes, err := a.runUpdateBotTool(t.Context(), updateBotToolInput{
		BotID:               "b1",
		Role:                &selfRole,
		RandomizeAppearance: &randTrue,
		ModelProviderID:     &prov,
		ModelID:             &modelID,
	})
	if err != nil {
		t.Fatalf("self update failed: %v", err)
	}
	selfMap := selfRes.(map[string]any)
	if selfMap["updated_self"] != true || !strings.Contains(selfMap["note"].(string), "下一次新任务时生效") {
		t.Fatalf("expected self update note, got %+v", selfMap)
	}
	emptyStr := ""
	if _, err := a.runUpdateBotTool(t.Context(), updateBotToolInput{
		BotID:           "b1",
		ModelProviderID: &emptyStr,
		ModelID:         &emptyStr,
	}); err != nil {
		t.Fatalf("resetting model to default failed: %v", err)
	}
	b1After, err := db.Bot("b1")
	if err != nil || b1After.ModelProviderID != "" || b1After.ModelID != "" {
		t.Fatalf("expected b1 model cleared to default: %+v err=%v", b1After, err)
	}

	// Reject invalid parameters.
	badHC := "root"
	if _, err := a.runUpdateBotTool(t.Context(), updateBotToolInput{BotID: b2.ID, HostControl: &badHC}); err == nil {
		t.Fatal("expected invalid host_control to be rejected")
	}
	badColor := "neon"
	if _, err := a.runUpdateBotTool(t.Context(), updateBotToolInput{BotID: b2.ID, AppearanceColor: &badColor}); err == nil {
		t.Fatal("expected invalid appearance color to be rejected")
	}
	badModel := "missing-model"
	if _, err := a.runUpdateBotTool(t.Context(), updateBotToolInput{BotID: b2.ID, ModelProviderID: &prov, ModelID: &badModel}); err == nil {
		t.Fatal("expected unknown model to be rejected")
	}
	badMCP := []string{"mcp-off"}
	if _, err := a.runUpdateBotTool(t.Context(), updateBotToolInput{BotID: b2.ID, MCPServers: &badMCP}); err == nil {
		t.Fatal("expected disabled MCP server to be rejected")
	}
	badSkill := []string{"disabled-skill"}
	if _, err := a.runUpdateBotTool(t.Context(), updateBotToolInput{BotID: b2.ID, Skills: &badSkill}); err == nil {
		t.Fatal("expected disabled skill to be rejected")
	}

	// Downgrade b2 host_control -> off directly, and require confirmation when elevating to full
	// even if caller's own host_control is off.
	offHC := store.HostControlOff
	if _, err := a.runUpdateBotTool(t.Context(), updateBotToolInput{BotID: b2.ID, HostControl: &offHC}); err != nil {
		t.Fatalf("downgrade host_control failed: %v", err)
	}
	fullHC := store.HostControlFull
	a.hostControl = store.HostControlOff
	confirmRes, err := a.runUpdateBotTool(t.Context(), updateBotToolInput{BotID: b2.ID, HostControl: &fullHC})
	if err != nil {
		t.Fatalf("upgrade confirmation returned error: %v", err)
	}
	if m, ok := confirmRes.(map[string]any); !ok || m["waiting_for_user_confirmation"] != true {
		t.Fatalf("expected confirmation prompt when elevating off->full, got %#v", confirmRes)
	}
}

type deleteBotMockModel struct {
	targetID string
}

func (m deleteBotMockModel) WithTools(_ []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return m, nil
}

func (m deleteBotMockModel) Stream(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	reply, err := m.Generate(ctx, input, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{reply}), nil
}

func (m deleteBotMockModel) Generate(_ context.Context, input []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	var approved, denied bool
	var lastTool string
	for _, msg := range input {
		if msg.Role == schema.User && strings.Contains(msg.Content, "<runtime>") {
			if strings.Contains(msg.Content, "用户已批准执行这一次操作") {
				approved = true
			}
			if strings.Contains(msg.Content, "用户已拒绝执行操作") {
				denied = true
			}
		}
		if msg.Role == schema.Tool {
			lastTool = msg.Content
		}
	}
	if denied {
		return schema.AssistantMessage("已取消删除。", nil), nil
	}
	if strings.Contains(lastTool, `"deleted":true`) {
		return schema.AssistantMessage("已完成删除："+lastTool, nil), nil
	}
	if approved {
		return schema.AssistantMessage("", []schema.ToolCall{{
			ID:       "del-approved",
			Type:     "function",
			Function: schema.FunctionCall{Name: deleteBotToolName, Arguments: `{"bot_id":"` + m.targetID + `"}`},
		}}), nil
	}
	if strings.Contains(lastTool, `"waiting_for_user_confirmation":true`) {
		return schema.AssistantMessage("请在卡片上确认是否删除。", nil), nil
	}
	return schema.AssistantMessage("", []schema.ToolCall{{
		ID:       "del-req",
		Type:     "function",
		Function: schema.FunctionCall{Name: deleteBotToolName, Arguments: `{"bot_id":"` + m.targetID + `"}`},
	}}), nil
}

func TestBotDeleteRequiresConfirmationAndBlocksSelfOrBusy(t *testing.T) {
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	b2, err := db.CreateBot("removable", "待删助手", "临时测试")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.AddRoutine(store.Routine{
		BotID: b2.ID, Name: "定时检查", Goal: "汇报", Schedule: store.ScheduleInterval, IntervalSeconds: 60,
	}, time.Now()); err != nil {
		t.Fatal(err)
	}

	b3, err := db.CreateBot("busy-bot", "忙碌助手", "排队中")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SubmitChat(b3.ID, "b3-busy", "占位任务", ""); err != nil {
		t.Fatal(err)
	}

	svc := New(t.Context(), db, nil, Options{ProductionModel: deleteBotMockModel{targetID: b2.ID}})
	defer svc.Close()

	b1Task, err := svc.SubmitMessage("b1", "", "check-guard", "删除待删助手", nil, nil, true, "")
	if err != nil {
		t.Fatal(err)
	}
	waiting := waitAssistantState(t, db, b1Task.ID, "waiting_user")
	if waiting.PendingInput == nil || !strings.Contains(waiting.PendingInput.Title, "待删助手") {
		t.Fatalf("unexpected waiting prompt: %+v", waiting)
	}
	if got, err := db.Bot(b2.ID); err != nil || got.Archived {
		t.Fatalf("b2 must not be archived before confirmation: %+v err=%v", got, err)
	}

	// Verify self-deletion and busy-bot deletion are rejected before confirmation.
	guardRun := &assistantRun{s: svc, r: &run{t: waiting, ctx: t.Context(), opt: svc.opt.Load(), gen: 1}}
	if _, err := guardRun.runDeleteBotTool(t.Context(), deleteBotToolInput{BotID: "b1"}); err == nil {
		t.Fatal("expected self-deletion to be rejected")
	}
	if _, err := guardRun.runDeleteBotTool(t.Context(), deleteBotToolInput{BotID: b3.ID}); err == nil {
		t.Fatal("expected busy bot deletion to be rejected")
	}

	if _, err := svc.SubmitTaskInput(waiting.ID, waiting.Version, store.UserInputSubmission{
		PromptID: waiting.PendingInput.PromptID, SelectedOptions: []string{"approve"},
	}); err != nil {
		t.Fatal(err)
	}
	waitAssistantState(t, db, waiting.ID, "succeeded")

	after, err := db.Bot(b2.ID)
	if err != nil || !after.Archived {
		t.Fatalf("expected b2 to be archived after approval: %+v err=%v", after, err)
	}
	routines, err := db.Routines(b2.ID)
	if err != nil || len(routines) != 1 || routines[0].Enabled {
		t.Fatalf("expected b2 routines to be disabled: %+v err=%v", routines, err)
	}

	// Verify denial leaves target bot intact.
	b4, err := db.CreateBot("keep-bot", "保留助手", "不删")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.ApplySettings(Options{ProductionModel: deleteBotMockModel{targetID: b4.ID}}, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	denyTask, err := svc.SubmitMessage("b1", "", "deny-del", "删除保留助手", nil, nil, true, "")
	if err != nil {
		t.Fatal(err)
	}
	denyWait := waitAssistantState(t, db, denyTask.ID, "waiting_user")
	if _, err := svc.SubmitTaskInput(denyWait.ID, denyWait.Version, store.UserInputSubmission{
		PromptID: denyWait.PendingInput.PromptID, SelectedOptions: []string{"deny"},
	}); err != nil {
		t.Fatal(err)
	}
	waitAssistantState(t, db, denyTask.ID, "succeeded")
	kept, err := db.Bot(b4.ID)
	if err != nil || kept.Archived {
		t.Fatalf("denied deletion still archived b4: %+v err=%v", kept, err)
	}
}

type updateBotE2EModel struct {
	targetID string
}

func (m updateBotE2EModel) WithTools(_ []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return m, nil
}

func (m updateBotE2EModel) Stream(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	reply, err := m.Generate(ctx, input, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{reply}), nil
}

func (m updateBotE2EModel) Generate(_ context.Context, input []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	var approved bool
	var lastTool string
	for _, msg := range input {
		if msg.Role == schema.User && strings.Contains(msg.Content, "<runtime>") && strings.Contains(msg.Content, "用户已批准执行这一次操作") {
			approved = true
		}
		if msg.Role == schema.Tool {
			lastTool = msg.Content
		}
	}
	if strings.Contains(lastTool, `"bot_id":"`+m.targetID+`"`) && strings.Contains(lastTool, `"host_control":"standard"`) {
		return schema.AssistantMessage("已确认并完成更新："+lastTool, nil), nil
	}
	args := `{"bot_id":"` + m.targetID + `","name":"新编排助手","appearance_color":"purple","appearance_shape":"star","host_control":"standard"}`
	if approved {
		return schema.AssistantMessage("", []schema.ToolCall{{
			ID:       "upd-approved",
			Type:     "function",
			Function: schema.FunctionCall{Name: updateBotToolName, Arguments: args},
		}}), nil
	}
	if strings.Contains(lastTool, `"waiting_for_user_confirmation":true`) {
		return schema.AssistantMessage("请确认开启宿主机控制权限。", nil), nil
	}
	return schema.AssistantMessage("", []schema.ToolCall{{
		ID:       "upd-req",
		Type:     "function",
		Function: schema.FunctionCall{Name: updateBotToolName, Arguments: args},
	}}), nil
}

func TestBotUpdateToolEndToEndWithHostControlApproval(t *testing.T) {
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	b2, err := db.CreateBot("e2e-edit", "原编排助手", "待升级")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpdateBotHostControl(b2.ID, store.HostControlOff); err != nil {
		t.Fatal(err)
	}

	svc := New(t.Context(), db, nil, Options{ProductionModel: updateBotE2EModel{targetID: b2.ID}})
	defer svc.Close()

	task, err := svc.SubmitMessage("b1", "", "e2e-update-task", "把原编排助手改成紫色星星并开启宿主机权限", nil, nil, true, "")
	if err != nil {
		t.Fatal(err)
	}
	waiting := waitAssistantState(t, db, task.ID, "waiting_user")
	if waiting.PendingInput == nil || !strings.Contains(waiting.PendingInput.Title, "宿主机控制权限") {
		t.Fatalf("unexpected waiting prompt: %+v", waiting)
	}
	if _, err := svc.SubmitTaskInput(waiting.ID, waiting.Version, store.UserInputSubmission{
		PromptID: waiting.PendingInput.PromptID, SelectedOptions: []string{"approve"},
	}); err != nil {
		t.Fatal(err)
	}
	waitAssistantState(t, db, waiting.ID, "succeeded")

	updated, err := db.Bot(b2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Name != "新编排助手" || updated.Appearance.Color != "purple" || updated.Appearance.Shape != "star" || updated.HostControl != store.HostControlStandard {
		t.Fatalf("unexpected updated bot after e2e flow: %+v", updated)
	}
}

type updateFullHostControlModel struct {
	targetID string
}

func (m updateFullHostControlModel) WithTools(_ []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return m, nil
}

func (m updateFullHostControlModel) Stream(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	reply, err := m.Generate(ctx, input, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{reply}), nil
}

func (m updateFullHostControlModel) Generate(_ context.Context, input []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	var approved, denied bool
	var lastTool string
	for _, msg := range input {
		if msg.Role == schema.User && strings.Contains(msg.Content, "<runtime>") {
			if strings.Contains(msg.Content, "用户已批准执行这一次操作") {
				approved = true
			}
			if strings.Contains(msg.Content, "用户已拒绝执行操作") {
				denied = true
			}
		}
		if msg.Role == schema.Tool {
			lastTool = msg.Content
		}
	}
	if denied {
		return schema.AssistantMessage("已取消切换为完全控制。", nil), nil
	}
	if strings.Contains(lastTool, `"host_control":"full"`) {
		return schema.AssistantMessage("已确认并启用完全控制："+lastTool, nil), nil
	}
	args := `{"bot_id":"` + m.targetID + `","host_control":"full"}`
	if approved {
		return schema.AssistantMessage("", []schema.ToolCall{{
			ID:       "upd-full-approved",
			Type:     "function",
			Function: schema.FunctionCall{Name: updateBotToolName, Arguments: args},
		}}), nil
	}
	if strings.Contains(lastTool, `"waiting_for_user_confirmation":true`) {
		return schema.AssistantMessage("请确认是否授予完全电脑控制权限。", nil), nil
	}
	return schema.AssistantMessage("", []schema.ToolCall{{
		ID:       "upd-full-req",
		Type:     "function",
		Function: schema.FunctionCall{Name: updateBotToolName, Arguments: args},
	}}), nil
}

func TestBotUpdateToolEndToEndFullHostControlFromOffAndDowngrade(t *testing.T) {
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	if _, err := db.UpdateBotHostControl("b1", store.HostControlOff); err != nil {
		t.Fatal(err)
	}

	svc := New(t.Context(), db, nil, Options{ProductionModel: updateFullHostControlModel{targetID: "b1"}})
	defer svc.Close()

	// 1. Deny elevation off -> full leaves host_control=off.
	denyTask, err := svc.SubmitMessage("b1", "", "deny-full", "开启完全电脑控制权限", nil, nil, true, "")
	if err != nil {
		t.Fatal(err)
	}
	denyWait := waitAssistantState(t, db, denyTask.ID, "waiting_user")
	if denyWait.PendingInput == nil || !strings.Contains(denyWait.PendingInput.Title, "完全电脑控制权限") || !strings.Contains(denyWait.PendingInput.Description, "full") {
		t.Fatalf("unexpected full host control confirmation prompt: %+v", denyWait.PendingInput)
	}
	if _, err := svc.SubmitTaskInput(denyWait.ID, denyWait.Version, store.UserInputSubmission{
		PromptID: denyWait.PendingInput.PromptID, SelectedOptions: []string{"deny"},
	}); err != nil {
		t.Fatal(err)
	}
	waitAssistantState(t, db, denyTask.ID, "succeeded")
	b1AfterDeny, err := db.Bot("b1")
	if err != nil || b1AfterDeny.HostControl != store.HostControlOff {
		t.Fatalf("denied elevation modified host_control: %+v err=%v", b1AfterDeny, err)
	}

	// 2. Approve elevation off -> full updates b1 to full.
	okTask, err := svc.SubmitMessage("b1", "", "approve-full", "确认把电脑控制权限改成 full", nil, nil, true, "")
	if err != nil {
		t.Fatal(err)
	}
	okWait := waitAssistantState(t, db, okTask.ID, "waiting_user")
	if _, err := svc.SubmitTaskInput(okWait.ID, okWait.Version, store.UserInputSubmission{
		PromptID: okWait.PendingInput.PromptID, SelectedOptions: []string{"approve"},
	}); err != nil {
		t.Fatal(err)
	}
	waitAssistantState(t, db, okTask.ID, "succeeded")
	b1Full, err := db.Bot("b1")
	if err != nil || b1Full.HostControl != store.HostControlFull {
		t.Fatalf("expected b1 host_control=full after approval, got %+v err=%v", b1Full, err)
	}

	// 3. Downgrading full -> standard without taint succeeds directly without confirmation.
	a := &assistantRun{
		s:           svc,
		r:           &run{t: okTask, ctx: t.Context(), opt: svc.opt.Load(), gen: 1},
		runID:       okTask.ID,
		hostControl: store.HostControlFull,
	}
	stdHC := store.HostControlStandard
	downRes, err := a.runUpdateBotTool(t.Context(), updateBotToolInput{BotID: "b1", HostControl: &stdHC})
	if err != nil {
		t.Fatalf("downgrade full->standard failed: %v", err)
	}
	if m := downRes.(map[string]any); m["host_control"] != store.HostControlStandard {
		t.Fatalf("unexpected downgrade result: %+v", m)
	}
}

type deleteGroupMockModel struct {
	targetID string
}

func (m deleteGroupMockModel) WithTools(_ []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	return m, nil
}

func (m deleteGroupMockModel) Stream(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	reply, err := m.Generate(ctx, input, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{reply}), nil
}

func (m deleteGroupMockModel) Generate(_ context.Context, input []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	var approved, denied bool
	var lastTool string
	for _, msg := range input {
		if msg.Role == schema.User && strings.Contains(msg.Content, "<runtime>") {
			if strings.Contains(msg.Content, "用户已批准执行这一次操作") {
				approved = true
			}
			if strings.Contains(msg.Content, "用户已拒绝执行操作") {
				denied = true
			}
		}
		if msg.Role == schema.Tool {
			lastTool = msg.Content
		}
	}
	if denied {
		return schema.AssistantMessage("已取消删除群聊。", nil), nil
	}
	if strings.Contains(lastTool, `"deleted":true`) {
		return schema.AssistantMessage("已完成群聊删除："+lastTool, nil), nil
	}
	if approved {
		return schema.AssistantMessage("", []schema.ToolCall{{
			ID:       "del-group-approved",
			Type:     "function",
			Function: schema.FunctionCall{Name: deleteGroupToolName, Arguments: `{"group_id":"` + m.targetID + `"}`},
		}}), nil
	}
	if strings.Contains(lastTool, `"waiting_for_user_confirmation":true`) {
		return schema.AssistantMessage("请在卡片上确认是否删除群聊。", nil), nil
	}
	return schema.AssistantMessage("", []schema.ToolCall{{
		ID:       "del-group-req",
		Type:     "function",
		Function: schema.FunctionCall{Name: deleteGroupToolName, Arguments: `{"group_id":"` + m.targetID + `"}`},
	}}), nil
}

func TestBotDeleteGroupRequiresConfirmationAndBlocksRunning(t *testing.T) {
	db, err := teststore.OpenWithBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	b2, err := db.CreateBot("peer", "协作助手", "协作")
	if err != nil {
		t.Fatal(err)
	}
	gIdle, err := db.CreateGroup("idle-group", "闲置测试群", "讨论后待删", "discuss", 0, []string{"b1", b2.ID})
	if err != nil {
		t.Fatal(err)
	}
	gBusy, err := db.CreateGroup("busy-group", "进行中群聊", "正在讨论", "discuss", 0, []string{"b1", b2.ID})
	if err != nil {
		t.Fatal(err)
	}
	gKeep, err := db.CreateGroup("keep-group", "保留群聊", "拒绝删除测试", "discuss", 0, []string{"b1", b2.ID})
	if err != nil {
		t.Fatal(err)
	}
	// Create a running group run on gBusy and verify guards before starting service dispatch.
	if _, _, _, err := db.SubmitGroupMessage(gBusy.ID, "", "busy-run-req", "开始讨论", nil, nil, true); err != nil {
		t.Fatal(err)
	}
	guardRun := &assistantRun{s: &Service{db: db}, r: &run{t: store.Task{BotID: "b1"}, ctx: t.Context(), gen: 1}}
	if _, err := guardRun.runDeleteGroupTool(t.Context(), deleteGroupToolInput{GroupID: gBusy.ID}); err == nil || !strings.Contains(err.Error(), "正在讨论") {
		t.Fatalf("expected busy group deletion to be rejected, got %v", err)
	}
	if _, err := db.CreateGroup("dup-1", "重名群", "", "discuss", 0, []string{"b1", b2.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateGroup("dup-2", "重名群", "", "discuss", 0, []string{"b1", b2.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := guardRun.runDeleteGroupTool(t.Context(), deleteGroupToolInput{GroupID: "重名群"}); err == nil || !strings.Contains(err.Error(), "group_id") {
		t.Fatalf("expected duplicate group name to be rejected, got %v", err)
	}
	stoppedIDs, err := db.StopGroupRun(gBusy.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, tid := range stoppedIDs {
		if st, gErr := db.Task(tid); gErr == nil {
			_, _ = db.Transition(st.ID, st.Version, "cancelled", "停止测试群聊")
		}
	}

	svc := New(t.Context(), db, nil, Options{ProductionModel: deleteGroupMockModel{targetID: gIdle.Name}})
	defer svc.Close()

	// 1. Deleting idle group by unique name pauses for confirmation.
	delTask, err := svc.SubmitMessage("b1", "", "del-idle-group", "删除闲置测试群", nil, nil, true, "")
	if err != nil {
		t.Fatal(err)
	}
	waiting := waitAssistantState(t, db, delTask.ID, "waiting_user")
	if waiting.PendingInput == nil || !strings.Contains(waiting.PendingInput.Title, gIdle.Name) {
		t.Fatalf("unexpected waiting prompt: %+v", waiting.PendingInput)
	}
	if cur, err := db.Group(gIdle.ID); err != nil || cur.Archived {
		t.Fatalf("group must not be archived before confirmation: %+v err=%v", cur, err)
	}

	// 2. Approving deletes gIdle and emits groups_changed.
	if _, err := svc.SubmitTaskInput(waiting.ID, waiting.Version, store.UserInputSubmission{
		PromptID: waiting.PendingInput.PromptID, SelectedOptions: []string{"approve"},
	}); err != nil {
		t.Fatal(err)
	}
	waitAssistantState(t, db, waiting.ID, "succeeded")
	after, err := db.Group(gIdle.ID)
	if err != nil || !after.Archived {
		t.Fatalf("expected gIdle to be archived after approval: %+v err=%v", after, err)
	}
	events, err := db.Events(waiting.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	var sawGroupsChanged bool
	for _, ev := range events {
		if ev.Type == "groups_changed" {
			sawGroupsChanged = true
		}
	}
	if !sawGroupsChanged {
		t.Fatalf("expected groups_changed event after delete_group, got %+v", events)
	}

	// 5. Denying leaves gKeep intact.
	if err := svc.ApplySettings(Options{ProductionModel: deleteGroupMockModel{targetID: gKeep.ID}}, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	denyTask, err := svc.SubmitMessage("b1", "", "deny-del-group", "删除保留群聊", nil, nil, true, "")
	if err != nil {
		t.Fatal(err)
	}
	denyWait := waitAssistantState(t, db, denyTask.ID, "waiting_user")
	if _, err := svc.SubmitTaskInput(denyWait.ID, denyWait.Version, store.UserInputSubmission{
		PromptID: denyWait.PendingInput.PromptID, SelectedOptions: []string{"deny"},
	}); err != nil {
		t.Fatal(err)
	}
	waitAssistantState(t, db, denyTask.ID, "succeeded")
	kept, err := db.Group(gKeep.ID)
	if err != nil || kept.Archived {
		t.Fatalf("denied deletion still archived gKeep: %+v err=%v", kept, err)
	}
}
