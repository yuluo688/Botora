package provider

import (
	"slices"
	"strings"
	"unicode/utf8"

	"botora/internal/agent"
	"github.com/cloudwego/eino/schema"
)

func compactModelInput(msgs []*schema.Message, excess int) ([]*schema.Message, bool) {
	if out, ok := compactToolHistory(msgs); ok {
		return out, true
	}
	if out, ok := agent.DropOldestConversationTurn(msgs); ok {
		return out, true
	}
	// Preserve the latest tool call and result IDs. Shrink only the largest
	// result so small receipts in the same exchange stay readable.
	const cut = "\n[工具结果因模型上下文预算已截断。需要更多内容时请分页读取，勿重复有副作用的操作。]"
	largest, size := -1, 0
	for i, msg := range msgs {
		if msg != nil && msg.Role == schema.Tool {
			n := len(strings.TrimSuffix(msg.Content, cut))
			if n > size && len(msg.Content) > len(cut) {
				largest, size = i, n
			}
		}
	}
	if largest < 0 {
		return nil, false
	}
	result := *msgs[largest]
	end := max(0, size-max(excess, size/4, len(cut)+1))
	for end > 0 && !utf8.RuneStart(result.Content[end]) {
		end--
	}
	result.Content = result.Content[:end] + cut
	out := slices.Clone(msgs)
	out[largest] = &result
	return out, true
}

// compactToolHistory removes one oldest complete tool exchange, leaving the
// latest exchange intact. It never edits the runner's messages or replays a
// tool. Removing a call and all its results together keeps provider histories
// valid, including Responses' raw reasoning/function-call items.
func compactToolHistory(msgs []*schema.Message) ([]*schema.Message, bool) {
	last := -1
	for i, msg := range msgs {
		if msg != nil && msg.Role == schema.Assistant && len(msg.ToolCalls) > 0 {
			last = i
		}
	}
	for i, msg := range msgs {
		if i >= last {
			break
		}
		if msg == nil || msg.Role != schema.Assistant || len(msg.ToolCalls) == 0 {
			continue
		}
		pending := make(map[string]bool, len(msg.ToolCalls))
		for _, call := range msg.ToolCalls {
			if call.ID == "" || pending[call.ID] {
				return nil, false
			}
			pending[call.ID] = true
		}
		end := i + 1
		for end < len(msgs) && msgs[end] != nil && msgs[end].Role == schema.Tool {
			if !pending[msgs[end].ToolCallID] {
				return nil, false
			}
			delete(pending, msgs[end].ToolCallID)
			end++
		}
		if len(pending) != 0 {
			return nil, false
		}
		out := make([]*schema.Message, 0, len(msgs)-(end-i)+1)
		out = append(out, msgs[:i]...)
		const note = "[较早的工具调用及结果已从模型上下文省略，并非未执行。不要重复可能产生副作用的操作；继续前重新观察当前状态。]"
		if i == 0 || msgs[i-1].Role != schema.Assistant || msgs[i-1].Content != note {
			out = append(out, schema.AssistantMessage(note, nil))
		}
		out = append(out, msgs[end:]...)
		return out, true
	}
	return nil, false
}
