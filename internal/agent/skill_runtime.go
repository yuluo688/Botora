package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"botora/internal/skill"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	toolutils "github.com/cloudwego/eino/components/tool/utils"
)

// SkillDeliveryCache prevents re-delivering identical skill instruction bodies inside a session
// while remaining thread-safe across parallel/forked turns (openclaw pattern).
type SkillDeliveryCache struct {
	mu        sync.Mutex
	delivered map[string]string // skillName -> content fingerprint
}

func NewSkillDeliveryCache() *SkillDeliveryCache {
	return &SkillDeliveryCache{delivered: make(map[string]string)}
}

func (c *SkillDeliveryCache) MarkAndCheck(name, content string, force bool) bool {
	if c == nil || force {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if prev, ok := c.delivered[name]; ok && prev == content {
		return true
	}
	c.delivered[name] = content
	return false
}

// RenderSkillDirectory renders a compact directory prompt listing enabled skills (progressive disclosure).
func RenderSkillDirectory(frontMatters []skill.FrontMatter) string {
	if len(frontMatters) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n[可用专用技能目录（按需调用 skill 工具读取完整步骤）]\n")
	for _, fm := range frontMatters {
		if strings.TrimSpace(fm.Name) == "" {
			continue
		}
		fmt.Fprintf(&b, "- %s: %s\n", fm.Name, strings.TrimSpace(fm.Description))
	}
	return strings.TrimSpace(b.String())
}

type readSkillInput struct {
	Skill     string `json:"skill" jsonschema:"description=要读取或执行的技能名称"`
	Goal      string `json:"goal,omitempty" jsonschema:"description=当该技能为 fork 子任务模式时传入具体执行目标"`
	ForceRead bool   `json:"force_read,omitempty" jsonschema:"description=强制重新读取完整技能正文"`
}

// NewNativeSkillTool builds a native skill loader & fork-subturn executor replacing Eino's adk/middlewares/skill.
func NewNativeSkillTool(
	backend skill.Backend,
	chatModel model.ToolCallingChatModel,
	subTools []tool.BaseTool,
	cache *SkillDeliveryCache,
	extraForkOpts ...LoopOption,
) (tool.InvokableTool, error) {
	return toolutils.InferTool(
		"skill",
		"读取指定技能的完整操作说明；若技能声明为 fork 隔离模式，则在受限子回合中直接执行并返回结果。",
		func(ctx context.Context, in readSkillInput) (string, error) {
			name := strings.TrimSpace(in.Skill)
			if name == "" {
				return `{"error":"skill 名称不能为空"}`, nil
			}
			sk, err := backend.Get(ctx, name)
			if err != nil {
				return fmt.Sprintf(`{"error":"读取技能 %s 失败: %v"}`, name, err), nil
			}
			// Fork-context isolated execution without adk.NewChatModelAgent bloat.
			mode := strings.ToLower(strings.TrimSpace(string(sk.Context)))
			if (mode == string(skill.ContextModeFork) || mode == string(skill.ContextModeForkWithContext)) && chatModel != nil {
				forkGoal := strings.TrimSpace(in.Goal)
				if forkGoal == "" {
					forkGoal = "严格按照以下技能指南完成当前任务。"
				}
				subConv := Conversation{
					Role: sk.Content,
				}
				runCtx := ctx
				if len(extraForkOpts) > 0 {
					runCtx = WithLoopOptions(ctx, extraForkOpts...)
				}
				reply, runErr := RunAssistant(runCtx, chatModel, subConv, forkGoal, subTools)
				if runErr != nil {
					return fmt.Sprintf(`{"error":"技能子回合执行失败: %v"}`, runErr), nil
				}
				raw, _ := json.Marshal(map[string]any{
					"skill": sk.Name,
					"mode":  "fork",
					"reply": reply,
				})
				return string(raw), nil
			}

			if cache != nil && cache.MarkAndCheck(sk.Name, sk.Content, in.ForceRead) {
				raw, _ := json.Marshal(map[string]any{
					"skill":             sk.Name,
					"already_delivered": true,
					"note":              "本轮对话前文已提供过该技能的完整说明，请直接按此前步骤执行；如被压缩可设 force_read=true 重读。",
				})
				return string(raw), nil
			}

			raw, _ := json.Marshal(map[string]any{
				"skill":       sk.Name,
				"description": sk.Description,
				"content":     sk.Content,
			})
			return string(raw), nil
		},
	)
}
