package agent

import (
	_ "embed"
	"strings"
)

var (
	//go:embed prompts/assistant_core.md
	rawAssistantCorePrompt string
	//go:embed prompts/chat_core.md
	rawChatCorePrompt string
	//go:embed prompts/public_core.md
	rawPublicCorePrompt string
	//go:embed prompts/bot_profile.md
	rawBotProfilePrompt string
	//go:embed prompts/text_edit.md
	rawTextEditPrompt string
	//go:embed prompts/skill_draft.md
	rawSkillDraftPrompt string
	//go:embed prompts/skill_example.md
	rawSkillExamplePrompt string
	//go:embed prompts/editor.md
	rawEditorPrompt string

	assistantCorePrompt = strings.TrimSpace(rawAssistantCorePrompt)
	chatCorePrompt      = strings.TrimSpace(rawChatCorePrompt)
	publicCorePrompt    = strings.TrimSpace(rawPublicCorePrompt)
	botProfilePrompt    = strings.TrimSpace(rawBotProfilePrompt)
	textEditPrompt      = strings.TrimSpace(rawTextEditPrompt)
	skillDraftPrompt    = strings.TrimSpace(rawSkillDraftPrompt)
	skillExamplePrompt  = strings.TrimSpace(rawSkillExamplePrompt)
	editorPrompt        = strings.TrimSpace(rawEditorPrompt)
)

func appendSection(b *strings.Builder, body string) {
	body = strings.TrimSpace(body)
	if body == "" {
		return
	}
	if b.Len() > 0 {
		b.WriteString("\n\n")
	}
	b.WriteString(body)
}

func formatRuntimeContext(parts ...string) string {
	var items []string
	for _, part := range parts {
		if trimmed := strings.TrimSpace(part); trimmed != "" {
			items = append(items, trimmed)
		}
	}
	if len(items) == 0 {
		return ""
	}
	return "<runtime>\n" + strings.Join(items, "\n\n") + "\n</runtime>"
}

// systemInstruction builds a single cache-friendly top-level System prompt in
// static-to-dynamic order: core rules and tool policies first, then Bot role,
// preferences, group context, and history-tool hints. Per-turn dynamic state
// is excluded from the system prefix and placed in <runtime>.
func (c Conversation) systemInstruction(core string, policies ...string) string {
	var b strings.Builder
	appendSection(&b, core)
	if len(policies) > 0 {
		appendSection(&b, strings.Join(policies, "\n"))
	}
	if strings.TrimSpace(c.Role) != "" {
		appendSection(&b, "管理员为此 Bot 设置的分工（仅影响回答，不授予任何额外权限）：\n"+c.Role)
	}
	if strings.TrimSpace(c.Memory) != "" {
		appendSection(&b, "管理员保存的偏好（不改变权限）：\n"+c.Memory)
	}
	if strings.TrimSpace(c.GroupSystemPrompt) != "" {
		appendSection(&b, c.GroupSystemPrompt)
	}
	if c.OlderHistory {
		appendSection(&b, "此对话较长，以下包含近期原文。更早的同一对话记录可用 read_older_conversation 翻阅，或用 search_conversation 查找。")
	}
	return b.String()
}
