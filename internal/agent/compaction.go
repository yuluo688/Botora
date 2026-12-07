package agent

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/cloudwego/eino/components/tool"
	toolutils "github.com/cloudwego/eino/components/tool/utils"
	"github.com/cloudwego/eino/schema"
)

const (
	preserveRecentMediaTurns = 2
	preserveRecentToolTurns  = 2
	softToolOutputCharLimit  = 1600
	softPruneBudgetRatio     = 0.72
)

// prepareModelMessages applies non-destructive, KV-cache-preserving compression across
// working messages without mutating messages[0] (the immutable system prompt prefix).
func prepareModelMessages(ctx context.Context, db *sql.DB, convID string, budget int, msgs []*schema.Message) []*schema.Message {
	if len(msgs) <= 3 {
		return msgs
	}
	out := make([]*schema.Message, len(msgs))
	for i, m := range msgs {
		out[i] = cloneMessage(m)
	}

	maxChars := 180000
	if budget > 0 {
		// Rough conservative estimate (~3 chars/token mixed CJK+code) for soft pruning trigger.
		maxChars = int(float64(budget*3) * softPruneBudgetRatio)
	}

	// 1. Delayed Image Folding (browser-use pattern): keep screenshots in last K turns, fold older images.
	out = foldHistoricalImages(out, preserveRecentMediaTurns)

	// 2. Tier-1 Zero-Cost Tool Output Pruning when approaching soft context budget.
	if maxChars > 0 && estimateMessagesChars(out) > maxChars {
		out = pruneOldToolOutputs(out, preserveRecentToolTurns, softToolOutputCharLimit)
	}

	// 3. Tier-2 Atomic Turn Dropping + Leaf Summary persistence when still above budget.
	if budget > 0 {
		hardChars := budget * 3
		for len(out) > 3 && estimateMessagesChars(out) > hardChars {
			evictedSummary, trimmed, ok := dropOldestAtomicSpan(out)
			if !ok {
				break
			}
			out = trimmed
			if db != nil && convID != "" && evictedSummary != "" {
				persistLeafSummary(ctx, db, convID, evictedSummary)
			}
		}
	}
	return out
}

func foldHistoricalImages(msgs []*schema.Message, keepLastMediaTurns int) []*schema.Message {
	mediaTurnIndices := make([]int, 0, len(msgs))
	for i, m := range msgs {
		if m != nil && messageHasImages(m) {
			mediaTurnIndices = append(mediaTurnIndices, i)
		}
	}
	if len(mediaTurnIndices) <= keepLastMediaTurns {
		return msgs
	}
	cutoffIdx := mediaTurnIndices[len(mediaTurnIndices)-keepLastMediaTurns]
	for _, idx := range mediaTurnIndices {
		if idx >= cutoffIdx {
			continue
		}
		m := msgs[idx]
		if len(m.UserInputMultiContent) > 0 {
			filtered := make([]schema.MessageInputPart, 0, len(m.UserInputMultiContent))
			removed := 0
			for _, part := range m.UserInputMultiContent {
				if part.Type == schema.ChatMessagePartTypeImageURL || part.Image != nil {
					removed++
					continue
				}
				filtered = append(filtered, part)
			}
			if removed > 0 {
				filtered = append(filtered, schema.MessageInputPart{
					Type: schema.ChatMessagePartTypeText,
					Text: fmt.Sprintf("[已折叠 %d 张早期截图以保留 KV 缓存与上下文预算]", removed),
				})
				m.UserInputMultiContent = filtered
			}
		}
		if len(m.MultiContent) > 0 {
			filtered := m.MultiContent[:0:0]
			removed := 0
			for _, part := range m.MultiContent {
				if part.Type == schema.ChatMessagePartTypeImageURL || part.ImageURL != nil {
					removed++
					continue
				}
				filtered = append(filtered, part)
			}
			if removed > 0 {
				//lint:ignore SA1019 Legacy model messages can still carry images in MultiContent.
				filtered = append(filtered, schema.ChatMessagePart{
					Type: schema.ChatMessagePartTypeText,
					Text: fmt.Sprintf("[已折叠 %d 张早期图片]", removed),
				})
				m.MultiContent = filtered
			}
		}
	}
	return msgs
}

func messageHasImages(m *schema.Message) bool {
	for _, p := range m.UserInputMultiContent {
		if p.Type == schema.ChatMessagePartTypeImageURL || p.Image != nil {
			return true
		}
	}
	for _, p := range m.MultiContent {
		if p.Type == schema.ChatMessagePartTypeImageURL || p.ImageURL != nil {
			return true
		}
	}
	return false
}

func pruneOldToolOutputs(msgs []*schema.Message, keepLastAssistantTurns, maxChars int) []*schema.Message {
	// Identify assistant turn boundaries so recent exchanges stay 100% verbatim.
	assistantCount := 0
	cutoff := 0
	for i := len(msgs) - 1; i >= 1; i-- {
		if msgs[i] != nil && msgs[i].Role == schema.Assistant {
			assistantCount++
			if assistantCount > keepLastAssistantTurns {
				cutoff = i
				break
			}
		}
	}
	if cutoff <= 1 {
		return msgs
	}
	for i := 1; i < cutoff; i++ {
		m := msgs[i]
		if m != nil && m.Role == schema.Tool && len(m.Content) > maxChars {
			preview := m.Content
			if len(preview) > 480 {
				preview = safeTruncateUTF8(preview, 480)
			}
			m.Content = fmt.Sprintf("%s\n... [早期工具 %s 输出已轻量折叠，原长 %d 字符]", preview, m.ToolName, len(m.Content))
		}
	}
	return msgs
}

// dropOldestAtomicSpan removes the earliest non-system exchange block while keeping
// Assistant(ToolCalls) + subsequent matching Tool responses together cleanly.
func dropOldestAtomicSpan(msgs []*schema.Message) (summary string, out []*schema.Message, ok bool) {
	if len(msgs) <= 3 {
		return "", msgs, false
	}
	start := len(msgs)
	for i, m := range msgs {
		if m == nil || m.Role == schema.System {
			continue
		}
		// The original goal and runtime state remain unmarked, including after handback.
		if m.Role == schema.User && m.Extra[historicalTurnKey] == nil {
			continue
		}
		start = i
		break
	}
	if start >= len(msgs)-2 {
		return "", msgs, false
	}

	end := start + 1
	first := msgs[start]
	if turn, ok := first.Extra[historicalTurnKey].(int); ok {
		for end < len(msgs) && msgs[end] != nil && msgs[end].Extra[historicalTurnKey] == turn {
			end++
		}
	} else if first.Role == schema.Assistant && len(first.ToolCalls) > 0 {
		for end < len(msgs) && msgs[end].Role == schema.Tool {
			end++
		}
	}
	if end >= len(msgs)-1 {
		return "", msgs, false
	}

	var b strings.Builder
	for i := start; i < end; i++ {
		m := msgs[i]
		if m == nil {
			continue
		}
		txt := strings.TrimSpace(m.Content)
		if txt == "" && len(m.ToolCalls) > 0 {
			txt = "调用工具 " + m.ToolCalls[0].Function.Name
		}
		if len(txt) > 300 {
			txt = safeTruncateUTF8(txt, 300) + "..."
		}
		if txt != "" {
			fmt.Fprintf(&b, "[%s] %s\n", m.Role, txt)
		}
	}

	trimmed := make([]*schema.Message, 0, len(msgs)-(end-start))
	trimmed = append(trimmed, msgs[:start]...)
	trimmed = append(trimmed, msgs[end:]...)
	return strings.TrimSpace(b.String()), trimmed, true
}

func estimateMessagesChars(msgs []*schema.Message) int {
	total := 0
	for _, m := range msgs {
		if m == nil {
			continue
		}
		total += len(m.Content) + len(m.ReasoningContent)
		for _, tc := range m.ToolCalls {
			total += len(tc.Function.Name) + len(tc.Function.Arguments)
		}
		for _, p := range m.UserInputMultiContent {
			total += len(p.Text)
			if p.Image != nil {
				total += 1200 // heuristic weight per inline image
			}
		}
	}
	return total
}

func persistLeafSummary(ctx context.Context, db *sql.DB, convID, summary string) {
	if db == nil || convID == "" || summary == "" {
		return
	}
	id := fmt.Sprintf("sum-%x", sha256.Sum256([]byte(convID+"\x00"+summary)))
	if _, err := db.ExecContext(ctx,
		`INSERT INTO context_summaries(id, conversation_id, kind, depth, start_msg_id, end_msg_id, parent_ids_json, content, token_estimate, created_at)
		 VALUES(?,?,?,?,0,0,'[]',?,?,?) ON CONFLICT(id) DO NOTHING`,
		id, convID, "leaf", 0, summary, len(summary)/3+1, time.Now().Unix()); err != nil {
		slog.WarnContext(ctx, "对话上下文摘要保存失败", "conversation_id", convID, "error", err)
	}
}

type contextGrepInput struct {
	Query string `json:"query" jsonschema:"description=要在历史归档摘要中检索的关键词"`
	Limit int    `json:"limit,omitempty" jsonschema:"description=最多返回条数, 默认 5"`
}

// NewContextGrepTool searches FTS5 trigram leaf summaries saved during compaction for lossless recall.
func NewContextGrepTool(db *sql.DB, convID string) (tool.InvokableTool, error) {
	return toolutils.InferTool(
		"context_grep",
		"检索早期已被上下文压缩归档的对话与执行摘要记录，按关键词召回遗忘细节。",
		func(ctx context.Context, in contextGrepInput) (string, error) {
			if db == nil || convID == "" {
				return `{"results":[]}`, nil
			}
			q := strings.TrimSpace(in.Query)
			if q == "" {
				return `{"results":[]}`, nil
			}
			limit := in.Limit
			if limit <= 0 || limit > 15 {
				limit = 5
			}
			var rows *sql.Rows
			var err error
			if len([]rune(q)) >= 3 {
				ftsQuery := `"` + strings.ReplaceAll(q, `"`, `""`) + `"`
				rows, err = db.QueryContext(ctx, `
SELECT cs.id, cs.kind, cs.content, cs.created_at
FROM context_summaries_fts f
JOIN context_summaries cs ON cs.rowid = f.rowid
WHERE context_summaries_fts MATCH ? AND cs.conversation_id = ?
ORDER BY cs.created_at DESC LIMIT ?`, ftsQuery, convID, limit)
			} else {
				rows, err = db.QueryContext(ctx, `
SELECT id, kind, content, created_at
FROM context_summaries
WHERE conversation_id = ? AND content LIKE ?
ORDER BY created_at DESC LIMIT ?`, convID, "%"+q+"%", limit)
			}
			if err != nil {
				b, _ := json.Marshal(map[string]string{"error": "检索归档摘要失败: " + err.Error()})
				return string(b), nil
			}
			defer rows.Close()
			type item struct {
				ID        string `json:"id"`
				Kind      string `json:"kind"`
				Content   string `json:"content"`
				CreatedAt int64  `json:"created_at"`
			}
			var items []item
			for rows.Next() {
				var it item
				if err := rows.Scan(&it.ID, &it.Kind, &it.Content, &it.CreatedAt); err != nil {
					b, _ := json.Marshal(map[string]string{"error": "读取归档摘要失败: " + err.Error()})
					return string(b), nil
				}
				items = append(items, it)
			}
			if err := rows.Err(); err != nil {
				b, _ := json.Marshal(map[string]string{"error": "遍历归档摘要失败: " + err.Error()})
				return string(b), nil
			}
			raw, _ := json.Marshal(map[string]any{"results": items})
			return string(raw), nil
		},
	)
}

func safeTruncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	for maxBytes > 0 && (s[maxBytes]&0xC0) == 0x80 {
		maxBytes--
	}
	return s[:maxBytes]
}
