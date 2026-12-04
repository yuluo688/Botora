package skill

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"unicode/utf8"

	"botora/internal/limits"
)

func DraftID(taskID string) string {
	sum := sha256.Sum256([]byte(taskID))
	return "task-skill-" + hex.EncodeToString(sum[:12])
}

// DraftMarkdown renders a model-generated definition through the same
// SKILL.md format used by imported Skills.
func DraftMarkdown(in Item) (string, error) {
	in.Enabled = true
	in, err := normalizeItem(in)
	if err != nil {
		return "", err
	}
	data, err := renderItem(in)
	return string(data), err
}

func ParseDraft(taskID, markdown string) (Item, string, error) {
	return ParseDraftWithLimit(taskID, markdown, limits.Default().SkillMaxBytes)
}

func ParseDraftWithLimit(taskID, markdown string, maxBytes int64) (Item, string, error) {
	if maxBytes <= 0 {
		maxBytes = limits.Default().SkillMaxBytes
	}
	markdown = strings.ReplaceAll(strings.TrimPrefix(markdown, "\uFEFF"), "\r\n", "\n")
	if !strings.HasSuffix(markdown, "\n") {
		markdown += "\n"
	}
	if int64(len(markdown)) > maxBytes || !utf8.ValidString(markdown) || strings.ContainsRune(markdown, 0) {
		return Item{}, "", fmt.Errorf("SKILL.md 草稿须为 %s 以内的 UTF-8 文本", limits.FormatBytes(maxBytes))
	}
	item, err := FromMarkdownWithLimit(DraftID(taskID), markdown, maxBytes)
	return item, markdown, err
}
