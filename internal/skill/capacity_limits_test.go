package skill

import (
	"fmt"
	"strings"
	"testing"

	"botora/internal/limits"
)

func TestSkillMarkdownOneMiBCapacityLimit(t *testing.T) {
	def := limits.Default()
	maxBytes := int(def.SkillMaxBytes)
	if maxBytes != 1<<20 {
		t.Fatalf("SkillMaxBytes = %d, want 1 MiB", maxBytes)
	}

	header := "---\nname: large-skill\ndescription: 1 MiB capacity check\n---\n\n"
	okBody := header + strings.Repeat("s", maxBytes-len(header)-1) + "\n"
	if len(okBody) != maxBytes {
		t.Fatalf("unexpected fixture size: %d", len(okBody))
	}

	item, err := FromMarkdown("large-skill", okBody)
	if err != nil {
		t.Fatalf("expected exact 1 MiB SKILL.md to succeed: %v", err)
	}
	if _, _, err := ParseDraft("task-1", okBody); err != nil {
		t.Fatalf("expected exact 1 MiB ParseDraft to succeed: %v", err)
	}

	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SaveItem(item); err != nil {
		t.Fatalf("expected SaveItem at 1 MiB limit to succeed: %v", err)
	}

	overBody := okBody + "x"
	if _, err := FromMarkdown("large-skill", overBody); err == nil {
		t.Fatal("expected >1 MiB FromMarkdown to fail")
	}
	if _, _, err := ParseDraft("task-1", overBody); err == nil {
		t.Fatal("expected >1 MiB ParseDraft to fail")
	}
	item.Content += strings.Repeat("x", maxBytes)
	if _, err := st.SaveItem(item); err == nil {
		t.Fatalf("expected >1 MiB SaveItem to fail (%d bytes)", len(item.Content))
	}
	_ = fmt.Sprintf("verified %d", maxBytes)
}
