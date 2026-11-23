package provider

import "github.com/cloudwego/eino/schema"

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
