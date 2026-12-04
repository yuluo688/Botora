package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/cloudwego/eino/components/tool"
	toolutils "github.com/cloudwego/eino/components/tool/utils"
)

type memSearchInput struct {
	Query string `json:"query" jsonschema:"description=检索关键词或问题"`
	Scope string `json:"scope,omitempty" jsonschema:"description=可选过滤范围: bot、group、global 或留空自动范围"`
	Kind  string `json:"kind,omitempty" jsonschema:"description=可选记忆类别: fact、preference、episodic、procedural、lesson"`
	Limit int    `json:"limit,omitempty" jsonschema:"description=返回条数上限, 默认 8"`
}

type memSaveInput struct {
	Content    string  `json:"content" jsonschema:"required,description=要长期记住的跨会话用户偏好、稳定事实或可复用流程；勿记单次任务产物、临时参数、Bot自身设定或机密"`
	Kind       string  `json:"kind,omitempty" jsonschema:"description=类别: fact(默认)、preference、episodic、procedural、lesson"`
	Scope      string  `json:"scope,omitempty" jsonschema:"description=作用域: bot(默认)、group(在群聊共享)、global"`
	Keywords   string  `json:"keywords,omitempty" jsonschema:"description=可选逗号分隔检索关键词"`
	Importance float64 `json:"importance,omitempty" jsonschema:"description=重要度 0.1~1.0"`
	Pinned     bool    `json:"pinned,omitempty" jsonschema:"description=是否置顶防止自动遗忘"`
}

type memManageInput struct {
	Action  string `json:"action" jsonschema:"required,description=操作类型: update、archive 或 restore"`
	ID      string `json:"id" jsonschema:"required,description=目标记忆 ID"`
	Content string `json:"content,omitempty" jsonschema:"description=当 action=update 时填写更新后的内容"`
	Reason  string `json:"reason,omitempty" jsonschema:"description=操作原因"`
}

// NewMemoryTools constructs structured memory search/save/manage tools scoped strictly to the caller Bot & Group.
func NewMemoryTools(st *Store, botID, groupID, taskID string) ([]tool.BaseTool, error) {
	if st == nil {
		return nil, nil
	}

	searchTool, err := toolutils.InferTool(
		"memory_search",
		"在长期结构化记忆中检索相关事实、偏好、跨会话经验及群组共享知识。",
		func(ctx context.Context, in memSearchInput) (string, error) {
			q := SearchQuery{
				Query:         in.Query,
				BotID:         botID,
				GroupID:       groupID,
				IncludeGlobal: true,
				Limit:         in.Limit,
			}
			if sc := strings.TrimSpace(in.Scope); sc != "" {
				q.Scopes = []string{sc}
			}
			if kd := strings.TrimSpace(in.Kind); kd != "" {
				q.Kinds = []string{kd}
			}
			hits, err := st.Search(ctx, q)
			if err != nil {
				return fmt.Sprintf(`{"error":%q}`, err.Error()), nil
			}
			raw, _ := json.Marshal(map[string]any{"memories": hits})
			return string(raw), nil
		},
	)
	if err != nil {
		return nil, err
	}

	saveTool, err := toolutils.InferTool(
		"memory_save",
		"仅将具有跨会话长期复用价值的用户偏好、稳定环境事实或通用排错经验保存到长期记忆（自动脱敏与去重）。勿保存 Bot 自身既定角色/系统规则、单次任务产物文件名、视频/测试参数、临时页面结构或一次性需求。",
		func(ctx context.Context, in memSaveInput) (string, error) {
			scope := ScopeBot
			targetBot := botID
			targetGroup := ""
			switch strings.ToLower(strings.TrimSpace(in.Scope)) {
			case ScopeGroup:
				if groupID == "" {
					return `{"error":"当前不在群聊环境中，无法写入 group 作用域记忆"}`, nil
				}
				scope = ScopeGroup
				targetBot = ""
				targetGroup = groupID
			case ScopeGlobal:
				scope = ScopeGlobal
				targetBot = ""
			}
			saved, err := st.Save(ctx, Memory{
				BotID:        targetBot,
				GroupID:      targetGroup,
				Scope:        scope,
				Kind:         normalizeMemoryKind(in.Kind),
				Content:      in.Content,
				Keywords:     in.Keywords,
				Importance:   in.Importance,
				Pinned:       in.Pinned,
				SourceType:   SourceTool,
				SourceTaskID: taskID,
				TrustLevel:   TrustTrusted,
			})
			if err != nil {
				return fmt.Sprintf(`{"error":%q}`, err.Error()), nil
			}
			raw, _ := json.Marshal(map[string]any{"saved": saved})
			return string(raw), nil
		},
	)
	if err != nil {
		return nil, err
	}

	manageTool, err := toolutils.InferTool(
		"memory_manage",
		"更新、归档遗忘或恢复指定的长期记忆条目（需提供 memory_search 返回的 id）。",
		func(ctx context.Context, in memManageInput) (string, error) {
			id := strings.TrimSpace(in.ID)
			cur, err := st.Get(ctx, id)
			if err != nil {
				return `{"error":"找不到指定的记忆条目"}`, nil
			}
			// Scope boundary: Bots may only mutate their own Bot memory or current Group memory.
			if cur.Scope == ScopeBot && cur.BotID != botID {
				return `{"error":"无权修改其他 Bot 的私有记忆"}`, nil
			}
			if cur.Scope == ScopeGroup && cur.GroupID != groupID {
				return `{"error":"无权修改其他群聊的共享记忆"}`, nil
			}
			switch strings.ToLower(strings.TrimSpace(in.Action)) {
			case "update":
				updated, err := st.UpdateContent(ctx, id, in.Content, "", "tool", in.Reason)
				if err != nil {
					return fmt.Sprintf(`{"error":%q}`, err.Error()), nil
				}
				raw, _ := json.Marshal(map[string]any{"updated": updated})
				return string(raw), nil
			case "archive":
				if err := st.Archive(ctx, id, "tool", in.Reason); err != nil {
					return fmt.Sprintf(`{"error":%q}`, err.Error()), nil
				}
				return `{"status":"archived"}`, nil
			case "restore":
				if err := st.Restore(ctx, id, "tool"); err != nil {
					return fmt.Sprintf(`{"error":%q}`, err.Error()), nil
				}
				return `{"status":"restored"}`, nil
			default:
				return `{"error":"不支持的 action，仅支持 update/archive/restore"}`, nil
			}
		},
	)
	if err != nil {
		return nil, err
	}

	return []tool.BaseTool{searchTool, saveTool, manageTool}, nil
}
