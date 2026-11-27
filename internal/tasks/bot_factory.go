package tasks

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"bothub/internal/agent"
	"bothub/internal/botid"
	"bothub/internal/store"
	"github.com/cloudwego/eino/components/tool"
)

const (
	createBotToolName   = "create_bot"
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

func (a *assistantRun) runCreateGroupTool(_ context.Context, in createGroupToolInput) (any, error) {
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

	bots, err := a.s.db.Bots()
	if err != nil {
		return nil, errors.New("无法读取当前工作台 Bot 列表")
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

	resolved := make([]string, 0, len(in.MemberIDs))
	seen := make(map[string]bool, len(in.MemberIDs))
	for _, raw := range in.MemberIDs {
		token := strings.TrimSpace(strings.TrimPrefix(raw, "@"))
		if token == "" {
			continue
		}
		id := token
		if !botid.Valid(id) {
			matched, ok := byName[token]
			if !ok || dupName[token] {
				return nil, errors.New("未找到唯一匹配的群成员「" + token + "」，请使用准确的 Bot ID")
			}
			id = matched
		}
		if _, ok := byID[id]; !ok {
			return nil, errors.New("群成员 " + id + " 不存在或已删除")
		}
		if !seen[id] {
			seen[id] = true
			resolved = append(resolved, id)
		}
	}
	if len(resolved) < 2 || len(resolved) > 16 {
		return nil, errors.New("群聊需要 2 至 16 个不同的活跃 Bot 成员")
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
