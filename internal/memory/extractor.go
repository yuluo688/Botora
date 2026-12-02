package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

const extractReconcileSystemPrompt = `你是 Botora 的长期记忆整理引擎。
请从提供的对话中提炼有长期价值的信息（用户偏好、客观事实、项目约定、可复用流程、排错经验），并与“现有记忆列表（按整数编号）”对照，输出严格 JSON：
{"operations":[{"op":"ADD|UPDATE|DELETE|NONE","id":0,"kind":"fact|preference|episodic|procedural|lesson","content":"完整陈述句，把‘昨天/今天/本周’锚定为具体日期","keywords":"逗号分隔关键词","importance":0.7,"scope":"bot|group"}]}

规则：
1. op="ADD"：全新有价值记忆（忽略 id）。
2. op="UPDATE"：新信息补充、修正或覆盖现有编号为 id 的记忆（必须使用给定整数 id，切勿编造 UUID）。
3. op="DELETE"：明确失效或被推翻的现有编号为 id 的记忆。
4. 忽略一次性寒暄、无事实价值的内容，绝不保存 API Key、密码、Token 等机密信息。
5. 若无须变更，返回 {"operations":[]}。仅输出合法 JSON，不要 markdown 代码块。`

type ReconcileOp struct {
	Op         string  `json:"op"`
	ID         int     `json:"id"`
	Kind       string  `json:"kind"`
	Content    string  `json:"content"`
	Keywords   string  `json:"keywords"`
	Importance float64 `json:"importance"`
	Scope      string  `json:"scope"`
}

type ExtractionReport struct {
	Added   int
	Updated int
	Deleted int
	Skipped bool
}

// Extractor performs async, cancellable Mem0-style fact extraction & integer-ID reconciliation.
type Extractor struct {
	store *Store

	mu      sync.Mutex
	cancels map[string]context.CancelFunc // botID -> active background extraction cancel
}

func NewExtractor(st *Store) *Extractor {
	return &Extractor{
		store:   st,
		cancels: make(map[string]context.CancelFunc),
	}
}

// CancelBotExtraction stops any pending background extraction when a new foreground turn begins.
func (e *Extractor) CancelBotExtraction(botID string) {
	if e == nil || botID == "" {
		return
	}
	e.mu.Lock()
	cancel, ok := e.cancels[botID]
	delete(e.cancels, botID)
	e.mu.Unlock()
	if ok && cancel != nil {
		cancel()
	}
}

// ScheduleAsync enqueues a non-blocking post-turn extraction canceling any prior superseded worker for this Bot.
func (e *Extractor) ScheduleAsync(parent context.Context, m model.ToolCallingChatModel, botID, groupID, taskID, prompt, reply string) {
	if e == nil || e.store == nil || m == nil || IsTrivialTurn(prompt, reply) {
		return
	}
	e.CancelBotExtraction(botID)

	ctx, cancel := context.WithTimeout(parent, 25*time.Second)
	e.mu.Lock()
	e.cancels[botID] = cancel
	e.mu.Unlock()

	go func() {
		defer func() {
			cancel()
			e.mu.Lock()
			delete(e.cancels, botID)
			e.mu.Unlock()
		}()
		_, _ = e.ExtractAndReconcile(ctx, m, botID, groupID, taskID, prompt, reply)
	}()
}

// ExtractAndReconcile extracts structured facts anchored in time and reconciles with top-K existing memories.
func (e *Extractor) ExtractAndReconcile(
	ctx context.Context,
	m model.ToolCallingChatModel,
	botID, groupID, taskID, prompt, reply string,
) (ExtractionReport, error) {
	if e == nil || e.store == nil || m == nil {
		return ExtractionReport{Skipped: true}, nil
	}
	if IsTrivialTurn(prompt, reply) {
		return ExtractionReport{Skipped: true}, nil
	}
	cleanPrompt, _ := ScrubSensitiveText(prompt)
	cleanReply, _ := ScrubSensitiveText(reply)
	if len(cleanPrompt) > 4000 {
		cleanPrompt = clipRunes(cleanPrompt, 4000)
	}
	if len(cleanReply) > 4000 {
		cleanReply = clipRunes(cleanReply, 4000)
	}

	// Fetch similar existing memories + top recent/pinned preferences, mapping cleanly to integer slots [0..N-1].
	seenMem := make(map[string]bool)
	var existing []Memory
	searched, _ := e.store.Search(ctx, SearchQuery{
		Query:   cleanPrompt + " " + clipRunes(cleanReply, 200),
		BotID:   botID,
		GroupID: groupID,
		Limit:   6,
	})
	for _, mem := range searched {
		if !seenMem[mem.ID] {
			seenMem[mem.ID] = true
			existing = append(existing, mem)
		}
	}
	recent, _ := e.store.List(ctx, SearchQuery{
		BotID:   botID,
		GroupID: groupID,
		Limit:   8,
	})
	for _, mem := range recent {
		if len(existing) >= 10 {
			break
		}
		if !seenMem[mem.ID] {
			seenMem[mem.ID] = true
			existing = append(existing, mem)
		}
	}
	idMap := make(map[int]Memory, len(existing))
	var existingText strings.Builder
	for i, mem := range existing {
		idMap[i] = mem
		fmt.Fprintf(&existingText, "[%d] (%s/%s) %s\n", i, mem.Scope, mem.Kind, mem.Content)
	}
	if len(existing) == 0 {
		existingText.WriteString("(无现有相关记忆)\n")
	}

	today := e.store.nowFn().Format("2006-01-02")
	userMsg := fmt.Sprintf("[对话日期: %s]\n[当前环境: bot_id=%s, group_id=%s]\n\n现有记忆列表（整数编号）:\n%s\n本轮用户提问:\n%s\n\n本轮助手回复:\n%s",
		today, botID, groupID, existingText.String(), cleanPrompt, cleanReply)

	toolFree := m
	if bound, err := m.WithTools(nil); err == nil && bound != nil {
		toolFree = bound
	}
	resp, err := toolFree.Generate(ctx, []*schema.Message{
		schema.SystemMessage(extractReconcileSystemPrompt),
		schema.UserMessage(userMsg),
	})
	if err != nil {
		return ExtractionReport{}, err
	}
	raw := strings.TrimSpace(resp.Content)
	raw = strings.TrimPrefix(raw, "```json")
	raw = strings.TrimPrefix(raw, "```")
	raw = strings.TrimSuffix(raw, "```")
	raw = strings.TrimSpace(raw)

	var parsed struct {
		Operations []ReconcileOp `json:"operations"`
	}
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		return ExtractionReport{}, fmt.Errorf("解析记忆提炼输出失败: %w", err)
	}

	var report ExtractionReport
	for _, op := range parsed.Operations {
		verb := strings.ToUpper(strings.TrimSpace(op.Op))
		kind := normalizeMemoryKind(op.Kind)
		scope := ScopeBot
		if groupID != "" && strings.EqualFold(strings.TrimSpace(op.Scope), ScopeGroup) {
			scope = ScopeGroup
		}
		switch verb {
		case "ADD":
			if strings.TrimSpace(op.Content) == "" {
				continue
			}
			targetBot := botID
			targetGroup := ""
			if scope == ScopeGroup {
				targetGroup = groupID
				targetBot = ""
			}
			_, err := e.store.Save(ctx, Memory{
				BotID:        targetBot,
				GroupID:      targetGroup,
				Scope:        scope,
				Kind:         kind,
				Content:      op.Content,
				Keywords:     op.Keywords,
				Importance:   op.Importance,
				SourceType:   SourceAuto,
				SourceTaskID: taskID,
				TrustLevel:   TrustTrusted,
			})
			if err == nil {
				report.Added++
			}
		case "UPDATE":
			target, ok := idMap[op.ID]
			if !ok || strings.TrimSpace(op.Content) == "" {
				continue
			}
			if _, err := e.store.UpdateContent(ctx, target.ID, op.Content, kind, "auto_extract", "新对话更新记忆"); err == nil {
				report.Updated++
			}
		case "DELETE":
			target, ok := idMap[op.ID]
			if !ok {
				continue
			}
			if target.Pinned {
				// Respect explicitly pinned user preferences; soft-archive isn't applied silently either.
				continue
			}
			if err := e.store.Archive(ctx, target.ID, "auto_extract", "新对话确认该信息已过时"); err == nil {
				report.Deleted++
			}
		}
	}
	return report, nil
}

func normalizeMemoryKind(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case KindPreference:
		return KindPreference
	case KindEpisodic:
		return KindEpisodic
	case KindProcedural:
		return KindProcedural
	case KindLesson:
		return KindLesson
	default:
		return KindFact
	}
}
