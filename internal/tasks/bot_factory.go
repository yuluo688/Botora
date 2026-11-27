package tasks

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"botora/internal/agent"
	"botora/internal/botid"
	"botora/internal/skill"
	"botora/internal/store"
	"github.com/cloudwego/eino/components/tool"
)

const (
	createBotToolName   = "create_bot"
	updateBotToolName   = "update_bot"
	deleteBotToolName   = "delete_bot"
	createGroupToolName = "create_group"
)

type createBotToolInput struct {
	Name        string `json:"name" jsonschema:"required" jsonschema_description:"新建 Bot 的名称，1–40 个字符，如「前端助手」「调研专员」"`
	Role        string `json:"role,omitempty" jsonschema_description:"可选的分工职责描述，最多 500 个字符；留空时将根据 Bot 名称自动生成"`
	HostControl string `json:"host_control,omitempty" jsonschema:"enum=off,enum=standard" jsonschema_description:"可选宿主机权限级别（off 或 standard），默认 standard"`
	Greeting    string `json:"greeting,omitempty" jsonschema_description:"可选，新 Bot 主动发送给用户的第一条消息；留空将自动生成"`
}

type createGroupToolInput struct {
	Name      string   `json:"name" jsonschema:"required" jsonschema_description:"新建群聊名称，1–40 个字符"`
	Topic     string   `json:"topic,omitempty" jsonschema_description:"可选群聊主题或背景说明，最多 500 个字符"`
	Mode      string   `json:"mode,omitempty" jsonschema:"enum=discuss,enum=mention" jsonschema_description:"协作模式：discuss（成员依次接力讨论，默认）或 mention（仅被 @ 的成员回复）"`
	MaxRounds int      `json:"max_rounds,omitempty" jsonschema_description:"可选最大讨论轮次（>= 0，0 表示自动）"`
	MemberIDs []string `json:"member_ids" jsonschema:"required" jsonschema_description:"参与群聊的活跃 Bot ID 列表，至少 2 个、最多 16 个，例如 [\"b1\", \"b2\"]"`
}

type updateBotToolInput struct {
	BotID                 string    `json:"bot_id" jsonschema:"required" jsonschema_description:"Target active Bot ID (e.g. b1, b2) or unique Bot name"`
	Name                  *string   `json:"name,omitempty" jsonschema_description:"New Bot name (1-40 chars)"`
	Role                  *string   `json:"role,omitempty" jsonschema_description:"New role description (0-500 chars; empty clears)"`
	AppearanceColor       *string   `json:"appearance_color,omitempty" jsonschema:"enum=blue,enum=sky,enum=teal,enum=mint,enum=lime,enum=yellow,enum=orange,enum=red,enum=pink,enum=navy,enum=indigo,enum=purple,enum=lavender,enum=blush,enum=crimson,enum=caramel,enum=sand,enum=silver" jsonschema_description:"Avatar color"`
	AppearanceShape       *string   `json:"appearance_shape,omitempty" jsonschema:"enum=square,enum=round,enum=capsule,enum=triangle,enum=hexagon,enum=flower,enum=droplet,enum=cloud,enum=diamond,enum=shield,enum=cat,enum=star" jsonschema_description:"Avatar shape"`
	AppearanceStyle       *string   `json:"appearance_style,omitempty" jsonschema:"enum=flat,enum=volume" jsonschema_description:"Avatar style"`
	AppearanceEyes        *string   `json:"appearance_eyes,omitempty" jsonschema:"enum=natural,enum=round,enum=bean,enum=slim,enum=dot,enum=focused,enum=curious,enum=happy,enum=sleepy,enum=surprised,enum=wink,enum=sideeye,enum=sparkle,enum=playful,enum=calm,enum=concerned" jsonschema_description:"Avatar eyes"`
	AppearanceFollowState *bool     `json:"appearance_follow_state,omitempty" jsonschema_description:"Whether eyes follow task state"`
	RandomizeAppearance   *bool     `json:"randomize_appearance,omitempty" jsonschema_description:"Randomize avatar before applying overrides"`
	Pinned                *bool     `json:"pinned,omitempty" jsonschema_description:"Pin or unpin Bot"`
	ModelProviderID       *string   `json:"model_provider_id,omitempty" jsonschema_description:"Provider ID (pair with model_id; empty resets default)"`
	ModelID               *string   `json:"model_id,omitempty" jsonschema_description:"Model ID (pair with model_provider_id)"`
	MCPServers            *[]string `json:"mcp_servers,omitempty" jsonschema_description:"Enabled MCP server IDs ([] clears)"`
	Skills                *[]string `json:"skills,omitempty" jsonschema_description:"Enabled Skill IDs ([] clears)"`
	HostControl           *string   `json:"host_control,omitempty" jsonschema:"enum=off,enum=standard,enum=full" jsonschema_description:"Host control (off or standard; full forbidden via chat)"`
	Memory                *string   `json:"memory,omitempty" jsonschema_description:"Long-term memory (<=1200 chars; empty clears)"`
}

type deleteBotToolInput struct {
	BotID string `json:"bot_id" jsonschema:"required" jsonschema_description:"Target idle Bot ID or unique name (cannot delete self or busy Bot)"`
}

// PrepareBotProfile resolves a role (generating from name via model or fallback
// when blank) and builds an initial greeting message for a newly created Bot.
func (s *Service) PrepareBotProfile(ctx context.Context, name, role, providerID, modelID string) (effectiveRole, welcome string) {
	name = strings.TrimSpace(name)
	role = strings.TrimSpace(role)
	if role != "" {
		return role, store.DefaultBotWelcome(name, role)
	}
	if s != nil {
		if opt := s.opt.Load(); opt != nil {
			if m := opt.ModelForBot(providerID, modelID); m != nil {
				genCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
				draft, err := agent.GenerateBotProfile(genCtx, m, name, "")
				cancel()
				if err == nil {
					if utf8.RuneCountInString(draft.Role) > 0 && utf8.RuneCountInString(draft.Role) <= 500 && !strings.ContainsRune(draft.Role, 0) {
						effectiveRole = draft.Role
					}
					if utf8.RuneCountInString(draft.Greeting) > 0 && utf8.RuneCountInString(draft.Greeting) <= 1000 && !strings.ContainsRune(draft.Greeting, 0) {
						welcome = draft.Greeting
					}
				}
			}
		}
	}
	if effectiveRole == "" {
		effectiveRole = store.GenerateDefaultRole(name)
	}
	if welcome == "" {
		welcome = store.DefaultBotWelcome(name, effectiveRole)
	}
	return effectiveRole, welcome
}

func (a *assistantRun) createBotTool(gen uint64) tool.BaseTool {
	return newGatedTool(a, gen, createBotToolName,
		"Create a new specialized Bot in this workspace with a randomized avatar. If role is omitted, automatically generate a matching specialization from the Bot name. The newly created Bot proactively sends an introductory greeting message to the user.",
		a.runCreateBotTool)
}

func (a *assistantRun) updateBotTool(gen uint64) tool.BaseTool {
	return newGatedTool(a, gen, updateBotToolName,
		"Edit an active Bot's name, role, avatar, pin, model, MCP/skills, host_control, or memory (partial update). Check list_collaborator_bots first.",
		a.runUpdateBotTool)
}

func (a *assistantRun) deleteBotTool(gen uint64) tool.BaseTool {
	return newGatedTool(a, gen, deleteBotToolName,
		"Delete another idle Bot (pauses its schedules) after user confirmation. Cannot delete self or a busy Bot.",
		a.runDeleteBotTool)
}

func (a *assistantRun) createGroupTool(gen uint64) tool.BaseTool {
	return newGatedTool(a, gen, createGroupToolName,
		"Create a new multi-Bot group chat with 2 to 16 active Bots (you may include your own Bot ID and any newly created or existing collaborator Bots). Use list_collaborator_bots to check existing Bot IDs.",
		a.runCreateGroupTool)
}

func (a *assistantRun) runCreateBotTool(ctx context.Context, in createBotToolInput) (any, error) {
	name := strings.TrimSpace(in.Name)
	role := strings.TrimSpace(in.Role)
	greeting := strings.TrimSpace(in.Greeting)
	if name == "" || utf8.RuneCountInString(name) > 40 || strings.ContainsAny(name, "\r\n\x00") {
		return nil, errors.New("Bot 名称需为 1–40 个字符且不能包含换行")
	}
	if utf8.RuneCountInString(role) > 500 || strings.ContainsRune(role, 0) {
		return nil, errors.New("Bot 分工最多 500 个字符")
	}
	if utf8.RuneCountInString(greeting) > 1000 || strings.ContainsRune(greeting, 0) {
		return nil, errors.New("Bot 首条问候语最多 1000 个字符")
	}
	hostControl := strings.TrimSpace(in.HostControl)
	if hostControl == "" {
		hostControl = store.HostControlStandard
	}
	if hostControl == store.HostControlFull {
		return nil, errors.New("出于安全限制，通过对话创建的 Bot 不能直接授予完全控制权限；如需完全控制请在界面设置中手动开启")
	}
	if !store.ValidHostControl(hostControl) {
		return nil, errors.New("宿主机控制级别仅支持 off 或 standard")
	}
	if a.hostControl == store.HostControlOff {
		hostControl = store.HostControlOff
	}
	if a.isUntrustedTainted() {
		canonical, _ := json.Marshal(struct {
			Name        string `json:"name"`
			Role        string `json:"role"`
			HostControl string `json:"host_control"`
			Greeting    string `json:"greeting"`
		}{Name: name, Role: role, HostControl: hostControl, Greeting: greeting})
		sum := sha256.Sum256(canonical)
		confirmKey := fmt.Sprintf("create_bot:%x", sum)
		if !a.consumeHostApproval(confirmKey, "") {
			desc := fmt.Sprintf("当前任务已读取非对话框数据，为防止间接提示词注入，请确认是否新建以下 Bot：\n名称：%s\n宿主机权限：%s\n分工：%s",
				name, hostControl, clipHostNotice(role, 200))
			return a.requestActionConfirmation(ctx, confirmKey, "确认新建 Bot「"+name+"」", desc, "新建 Bot「"+name+"」")
		}
	}

	effectiveRole := role
	welcome := greeting
	if role == "" {
		genRole, genWelcome := a.s.PrepareBotProfile(ctx, name, "", "", "")
		effectiveRole = genRole
		if welcome == "" {
			welcome = genWelcome
		}
	} else if welcome == "" {
		if m := a.botModel(); m != nil {
			genCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
			draft, err := agent.GenerateBotProfile(genCtx, m, name, role)
			cancel()
			if err == nil && draft.Greeting != "" && utf8.RuneCountInString(draft.Greeting) <= 1000 && !strings.ContainsRune(draft.Greeting, 0) {
				welcome = draft.Greeting
			}
		}
		if welcome == "" {
			welcome = store.DefaultBotWelcome(name, effectiveRole)
		}
	}

	appearance := store.RandomBotAppearance()
	key := "tool:" + a.r.t.ID + ":" + store.ID()
	bot, _, err := a.s.db.CreateBotWithRequest(key, name, role, effectiveRole, appearance)
	if err != nil {
		return nil, err
	}
	if hostControl != store.HostControlStandard {
		if updated, uErr := a.s.db.UpdateBotHostControl(bot.ID, hostControl); uErr == nil {
			bot = updated
		}
	}
	_ = a.s.db.SaveBotWelcome(bot.ID, welcome)
	a.event("tool_step", "已新建 Bot「"+bot.Name+"」("+bot.ID+")")
	return map[string]any{
		"bot_id":          bot.ID,
		"name":            bot.Name,
		"role":            bot.Role,
		"appearance":      bot.Appearance,
		"host_control":    bot.HostControl,
		"welcome_message": welcome,
	}, nil
}

func (a *assistantRun) activeBotIndex() (map[string]store.Bot, map[string]string, map[string]bool, error) {
	bots, err := a.s.db.Bots()
	if err != nil {
		return nil, nil, nil, errors.New("无法读取当前工作台 Bot 列表")
	}
	byID := make(map[string]store.Bot, len(bots))
	byName := make(map[string]string, len(bots))
	dupName := make(map[string]bool)
	for _, b := range bots {
		if b.Archived {
			continue
		}
		byID[b.ID] = b
		if _, exists := byName[b.Name]; exists {
			dupName[b.Name] = true
		} else {
			byName[b.Name] = b.ID
		}
	}
	return byID, byName, dupName, nil
}

func resolveBotToken(raw string, byID map[string]store.Bot, byName map[string]string, dupName map[string]bool, label string) (store.Bot, error) {
	token := strings.TrimSpace(strings.TrimPrefix(raw, "@"))
	if token == "" {
		return store.Bot{}, errors.New("请提供有效的" + label + " ID")
	}
	id := token
	if !botid.Valid(id) {
		matched, ok := byName[token]
		if !ok || dupName[token] {
			return store.Bot{}, errors.New("未找到唯一匹配的" + label + "「" + token + "」，请使用准确的 Bot ID")
		}
		id = matched
	}
	b, ok := byID[id]
	if !ok {
		return store.Bot{}, errors.New(label + " " + id + " 不存在或已删除")
	}
	return b, nil
}

func (a *assistantRun) resolveActiveBot(raw string) (store.Bot, error) {
	byID, byName, dupName, err := a.activeBotIndex()
	if err != nil {
		return store.Bot{}, err
	}
	b, err := resolveBotToken(raw, byID, byName, dupName, "Bot")
	if err != nil {
		return store.Bot{}, err
	}
	full, err := a.s.db.Bot(b.ID)
	if err != nil || full.Archived {
		return store.Bot{}, errors.New("Bot " + b.ID + " 不存在或已删除")
	}
	return full, nil
}

func cleanToolIDList(raw []string, isSkill bool) ([]string, error) {
	if len(raw) > 64 {
		return nil, errors.New("扩展列表数量不能超过 64 个")
	}
	cleaned := make([]string, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, item := range raw {
		v := strings.TrimSpace(item)
		if v == "" || seen[v] {
			continue
		}
		if isSkill && !skill.ValidID(v) {
			return nil, errors.New("Skill ID「" + v + "」格式无效")
		}
		if utf8.RuneCountInString(v) > 80 || strings.ContainsRune(v, 0) {
			return nil, errors.New("扩展 ID 格式无效")
		}
		seen[v] = true
		cleaned = append(cleaned, v)
	}
	return cleaned, nil
}

func (a *assistantRun) runUpdateBotTool(ctx context.Context, in updateBotToolInput) (any, error) {
	target, err := a.resolveActiveBot(in.BotID)
	if err != nil {
		return nil, err
	}

	randomize := in.RandomizeAppearance != nil && *in.RandomizeAppearance
	appearanceChanged := randomize ||
		in.AppearanceColor != nil ||
		in.AppearanceShape != nil ||
		in.AppearanceStyle != nil ||
		in.AppearanceEyes != nil ||
		in.AppearanceFollowState != nil

	hasUpdate := in.Name != nil ||
		in.Role != nil ||
		appearanceChanged ||
		in.Pinned != nil ||
		in.ModelProviderID != nil ||
		in.ModelID != nil ||
		in.MCPServers != nil ||
		in.Skills != nil ||
		in.HostControl != nil ||
		in.Memory != nil
	if !hasUpdate {
		return nil, errors.New("请至少指定一个要修改的 Bot 字段")
	}

	var patch store.BotConfigUpdate
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" || utf8.RuneCountInString(name) > 40 || strings.ContainsAny(name, "\r\n\x00") {
			return nil, errors.New("Bot 名称需为 1–40 个字符且不能包含换行")
		}
		patch.Name = &name
	}
	if in.Role != nil {
		role := strings.TrimSpace(*in.Role)
		if utf8.RuneCountInString(role) > 500 || strings.ContainsRune(role, 0) {
			return nil, errors.New("Bot 分工最多 500 个字符")
		}
		patch.Role = &role
	}
	if appearanceChanged {
		nextApp := target.Appearance
		if randomize {
			nextApp = store.RandomBotAppearance()
		}
		if in.AppearanceColor != nil {
			nextApp.Color = strings.TrimSpace(*in.AppearanceColor)
		}
		if in.AppearanceShape != nil {
			nextApp.Shape = strings.TrimSpace(*in.AppearanceShape)
		}
		if in.AppearanceStyle != nil {
			nextApp.Style = strings.TrimSpace(*in.AppearanceStyle)
		}
		if in.AppearanceEyes != nil {
			nextApp.Eyes = strings.TrimSpace(*in.AppearanceEyes)
		}
		if in.AppearanceFollowState != nil {
			if *in.AppearanceFollowState {
				nextApp.FollowState = nil
			} else {
				off := false
				nextApp.FollowState = &off
			}
		}
		if !nextApp.Valid() {
			return nil, errors.New("头像外观选项无效，请使用允许的颜色、造型、风格与眼神取值")
		}
		nextApp = nextApp.Normalized()
		patch.Appearance = &nextApp
	}
	if in.Pinned != nil {
		pinned := *in.Pinned
		patch.Pinned = &pinned
	}
	if in.ModelProviderID != nil || in.ModelID != nil {
		if in.ModelProviderID == nil || in.ModelID == nil {
			return nil, errors.New("model_provider_id 与 model_id 必须同时提供")
		}
		p, m := strings.TrimSpace(*in.ModelProviderID), strings.TrimSpace(*in.ModelID)
		if (p == "") != (m == "") {
			return nil, errors.New("model_provider_id 与 model_id 必须同时为空（恢复全局默认）或同时指定")
		}
		if p != "" {
			if !utf8.ValidString(p) || utf8.RuneCountInString(p) > 128 || strings.ContainsRune(p, 0) ||
				!utf8.ValidString(m) || utf8.RuneCountInString(m) > 256 || strings.ContainsRune(m, 0) {
				return nil, errors.New("模型标识格式无效")
			}
			if a.r != nil && a.r.opt != nil && a.r.opt.Models[ModelKey(p, m)] == nil {
				return nil, errors.New("未找到已配置的模型，请先用 list_collaborator_bots 查看 available_models")
			}
		} else if a.r != nil && a.r.opt != nil && a.r.opt.ModelForBot("", "") == nil {
			return nil, errors.New("当前未启用全局默认模型，无法将模型重置为全局默认")
		}
		patch.ModelProviderID = &p
		patch.ModelID = &m
	}
	if in.MCPServers != nil {
		cleaned, err := cleanToolIDList(*in.MCPServers, false)
		if err != nil {
			return nil, err
		}
		if len(cleaned) > 0 && a.r != nil && a.r.opt != nil {
			servers := a.r.opt.mcpServers()
			enabled := make(map[string]bool, len(servers))
			for _, srv := range servers {
				if srv.Enabled {
					enabled[srv.ID] = true
				}
			}
			for _, id := range cleaned {
				if !enabled[id] && !slices.Contains(target.MCPServers, id) {
					return nil, errors.New("未找到已启用的 MCP 服务「" + id + "」，请先用 list_collaborator_bots 查看 available_mcp_servers")
				}
			}
		}
		patch.MCPServers = &cleaned
	}
	if in.Skills != nil {
		cleaned, err := cleanToolIDList(*in.Skills, true)
		if err != nil {
			return nil, err
		}
		if len(cleaned) > 0 {
			st := a.skillStore()
			if st == nil {
				return nil, errors.New("当前 Skill 存储不可用")
			}
			items, err := st.ListItems()
			if err != nil {
				return nil, errors.New("无法读取 Skill 列表")
			}
			enabled := make(map[string]bool, len(items))
			for _, item := range items {
				if item.Enabled {
					enabled[item.ID] = true
				}
			}
			for _, id := range cleaned {
				if !enabled[id] && !slices.Contains(target.Skills, id) {
					return nil, errors.New("未找到已启用的 Skill「" + id + "」，请先用 list_collaborator_bots 查看 available_skills")
				}
			}
		}
		patch.Skills = &cleaned
	}
	needsConfirmation := false
	upgradeConfirm := false
	if in.HostControl != nil {
		hc := strings.TrimSpace(*in.HostControl)
		if !store.ValidHostControl(hc) {
			return nil, errors.New("宿主机控制级别仅支持 off、standard 或 full")
		}
		currentHC := store.NormalizeHostControl(target.HostControl)
		if hc == store.HostControlFull && currentHC != store.HostControlFull {
			return nil, errors.New("出于安全限制，不能通过对话将宿主机控制权限设为完全控制（full）；如需完全控制请在界面设置中手动开启")
		}
		if hc == store.HostControlStandard && currentHC == store.HostControlOff {
			if a.hostControl == store.HostControlOff {
				return nil, errors.New("当前 Bot 未启用宿主机控制权限，无法通过对话为 Bot 开启宿主机控制；请在界面设置中手动开启")
			}
			needsConfirmation = true
			upgradeConfirm = true
		}
		patch.HostControl = &hc
	}
	if in.Memory != nil {
		mem := strings.TrimSpace(*in.Memory)
		if utf8.RuneCountInString(mem) > 1200 || strings.ContainsRune(mem, 0) {
			return nil, errors.New("长期偏好最多 1200 个字符")
		}
		patch.Memory = &mem
	}

	if a.isUntrustedTainted() {
		needsConfirmation = true
	}

	if needsConfirmation {
		canonical, _ := json.Marshal(struct {
			TargetID string             `json:"target_id"`
			Input    updateBotToolInput `json:"input"`
		}{TargetID: target.ID, Input: in})
		sum := sha256.Sum256(canonical)
		key := fmt.Sprintf("update_bot:%x", sum)
		if !a.consumeHostApproval(key, "") {
			title := "确认修改 Bot「" + target.Name + "」配置"
			desc := fmt.Sprintf("当前任务已读取非对话框数据，为防止间接提示词注入，请确认对 Bot「%s」(%s) 的配置修改：%s",
				target.Name, target.ID, summarizeBotUpdateFields(patch))
			summary := "修改 Bot「" + target.Name + "」配置"
			if upgradeConfirm {
				title = "确认开启宿主机控制权限"
				desc = fmt.Sprintf("即将把 Bot「%s」(%s) 的宿主机控制权限从 off 调整为 standard。\n请确认是否继续。", target.Name, target.ID)
				summary = "开启 Bot「" + target.Name + "」宿主机控制"
			}
			return a.requestActionConfirmation(ctx, key, title, desc, summary)
		}
	}

	updated, err := a.s.db.UpdateBotConfig(target.ID, patch)
	if err != nil {
		return nil, err
	}
	a.event("tool_step", "已更新 Bot「"+updated.Name+"」("+updated.ID+")")

	res := map[string]any{
		"bot_id":            updated.ID,
		"name":              updated.Name,
		"role":              updated.Role,
		"appearance":        updated.Appearance,
		"pinned":            updated.Pinned,
		"model_provider_id": updated.ModelProviderID,
		"model_id":          updated.ModelID,
		"mcp_servers":       updated.MCPServers,
		"skills":            updated.Skills,
		"host_control":      updated.HostControl,
		"updated_self":      updated.ID == a.r.t.BotID,
	}
	if patch.Memory != nil {
		mem, _ := a.s.db.Memory(updated.ID)
		res["memory"] = mem
	}
	if updated.ID == a.r.t.BotID && (patch.ModelProviderID != nil || patch.MCPServers != nil || patch.Skills != nil || patch.HostControl != nil) {
		res["note"] = "部分运行配置（模型、MCP 服务、Skill 与宿主机权限）已保存，将在下一次新任务时生效。"
	}
	return res, nil
}

func (a *assistantRun) runDeleteBotTool(ctx context.Context, in deleteBotToolInput) (any, error) {
	target, err := a.resolveActiveBot(in.BotID)
	if err != nil {
		return nil, err
	}
	if target.ID == a.r.t.BotID {
		return nil, errors.New("无法在当前对话中删除正在执行本次任务的 Bot 自身；请切换其他 Bot 执行或直接在界面侧边栏菜单中删除")
	}
	if err := a.s.CheckArchiveBot(target.ID); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, errors.New("Bot「" + target.Name + "」(" + target.ID + ") 当前正在工作、排队或等待人工接管，请先结束任务并交还浏览器后再删除")
		}
		return nil, err
	}

	key := "delete_bot:" + target.ID
	if !a.consumeHostApproval(key, "") {
		title := "确认删除 Bot「" + target.Name + "」"
		desc := fmt.Sprintf("将从工作台列表移除 Bot「%s」(%s)，并停用其名下的所有定时任务。\n此操作在界面中不可撤销，请确认是否继续。", target.Name, target.ID)
		return a.requestActionConfirmation(ctx, key, title, desc, "删除 Bot「"+target.Name+"」("+target.ID+")")
	}

	latest, err := a.s.db.Bot(target.ID)
	if err != nil || latest.Archived {
		return nil, errors.New("Bot " + target.ID + " 不存在或已删除")
	}
	archived, err := a.s.ArchiveBot(target.ID)
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			return nil, errors.New("Bot「" + target.Name + "」(" + target.ID + ") 当前正在工作、排队或等待人工接管，请先结束任务并交还浏览器后再删除")
		}
		return nil, err
	}
	a.event("tool_step", "已删除 Bot「"+archived.Name+"」("+archived.ID+")")
	return map[string]any{
		"deleted": true,
		"bot_id":  archived.ID,
		"name":    archived.Name,
	}, nil
}

func (a *assistantRun) runCreateGroupTool(ctx context.Context, in createGroupToolInput) (any, error) {
	name := strings.TrimSpace(in.Name)
	topic := strings.TrimSpace(in.Topic)
	mode := strings.TrimSpace(in.Mode)
	if mode == "" {
		mode = "discuss"
	}
	if name == "" || utf8.RuneCountInString(name) > 40 || strings.ContainsAny(name, "\r\n\x00") {
		return nil, errors.New("群聊名称需为 1–40 个字符且不能包含换行")
	}
	if utf8.RuneCountInString(topic) > 500 || strings.ContainsRune(topic, 0) {
		return nil, errors.New("群聊主题最多 500 个字符")
	}
	if mode != "discuss" && mode != "mention" {
		return nil, errors.New("协作模式仅支持 discuss 或 mention")
	}
	if in.MaxRounds < 0 {
		return nil, errors.New("最大讨论轮次不能小于 0")
	}

	byID, byName, dupName, err := a.activeBotIndex()
	if err != nil {
		return nil, err
	}

	resolved := make([]string, 0, len(in.MemberIDs))
	seen := make(map[string]bool, len(in.MemberIDs))
	for _, raw := range in.MemberIDs {
		if strings.TrimSpace(strings.TrimPrefix(raw, "@")) == "" {
			continue
		}
		b, err := resolveBotToken(raw, byID, byName, dupName, "群成员")
		if err != nil {
			return nil, err
		}
		if !seen[b.ID] {
			seen[b.ID] = true
			resolved = append(resolved, b.ID)
		}
	}
	if len(resolved) < 2 || len(resolved) > 16 {
		return nil, errors.New("群聊需要 2 至 16 个不同的活跃 Bot 成员")
	}

	if a.isUntrustedTainted() {
		canonical, _ := json.Marshal(struct {
			Name      string   `json:"name"`
			Topic     string   `json:"topic"`
			Mode      string   `json:"mode"`
			MaxRounds int      `json:"max_rounds"`
			Members   []string `json:"members"`
		}{Name: name, Topic: topic, Mode: mode, MaxRounds: in.MaxRounds, Members: resolved})
		sum := sha256.Sum256(canonical)
		confirmKey := fmt.Sprintf("create_group:%x", sum)
		if !a.consumeHostApproval(confirmKey, "") {
			desc := fmt.Sprintf("当前任务已读取非对话框数据，为防止间接提示词注入，请确认是否新建群聊：\n名称：%s\n成员：%s\n主题：%s",
				name, strings.Join(resolved, "、"), clipHostNotice(topic, 160))
			return a.requestActionConfirmation(ctx, confirmKey, "确认新建群聊「"+name+"」", desc, "新建群聊「"+name+"」")
		}
	}

	key := "tool:" + a.r.t.ID + ":" + store.ID()
	group, err := a.s.db.CreateGroup(key, name, topic, mode, in.MaxRounds, resolved)
	if err != nil {
		return nil, err
	}
	a.event("tool_step", "已新建群聊「"+group.Name+"」("+group.ID+")")
	return map[string]any{
		"group_id":   group.ID,
		"name":       group.Name,
		"topic":      group.Topic,
		"mode":       group.Mode,
		"max_rounds": group.MaxRounds,
		"member_ids": group.MemberIDs,
	}, nil
}

func summarizeBotUpdateFields(patch store.BotConfigUpdate) string {
	var fields []string
	if patch.Name != nil {
		fields = append(fields, "名称="+*patch.Name)
	}
	if patch.Role != nil {
		fields = append(fields, "分工="+clipHostNotice(*patch.Role, 60))
	}
	if patch.Memory != nil {
		fields = append(fields, "长期偏好="+clipHostNotice(*patch.Memory, 60))
	}
	if patch.HostControl != nil {
		fields = append(fields, "电脑控制权限="+*patch.HostControl)
	}
	if patch.ModelProviderID != nil || patch.ModelID != nil {
		fields = append(fields, "模型")
	}
	if patch.MCPServers != nil {
		fields = append(fields, "MCP 服务")
	}
	if patch.Skills != nil {
		fields = append(fields, "Skill 技能")
	}
	if patch.Appearance != nil {
		fields = append(fields, "外观")
	}
	if patch.Pinned != nil {
		fields = append(fields, "置顶")
	}
	if len(fields) == 0 {
		return "无变更字段"
	}
	return strings.Join(fields, "、")
}
