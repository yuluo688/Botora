package skill

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"

	"botora/internal/workspace"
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
	markdown = strings.ReplaceAll(strings.TrimPrefix(markdown, "\uFEFF"), "\r\n", "\n")
	if !strings.HasSuffix(markdown, "\n") {
		markdown += "\n"
	}
	if !workspace.ValidContent(markdown) {
		return Item{}, "", errors.New("SKILL.md 草稿须为 24 KiB 以内的 UTF-8 文本")
	}
	item, err := FromMarkdown(DraftID(taskID), markdown)
	return item, markdown, err
}
