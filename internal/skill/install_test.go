package skill

import (
	"errors"
	"os"
	"testing"
)

func TestInstallItemRollbackAndRetry(t *testing.T) {
	const raw = "---\r\nname: draft-check\r\ndescription: Review a draft\r\n---\r\nRead the draft."
	item, err := FromMarkdown("", raw)
	if err != nil {
		t.Fatal(err)
	}
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bindFailed := errors.New("failed to bind Bot")
	if err := st.InstallItem(item, func(created bool) error {
		if !created {
			t.Fatal("treated new Skill as an existing definition")
		}
		return bindFailed
	}); !errors.Is(err, bindFailed) {
		t.Fatalf("expected bind failure, got %v", err)
	}
	if _, err := st.GetItem(item.ID); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed Skill install left a definition: %v", err)
	}
	if err := st.InstallItem(item, func(created bool) error {
		if !created {
			t.Fatal("retry did not create the definition")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.InstallItem(item, func(created bool) error {
		if created {
			t.Fatal("matching definition was rewritten")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	changed := item
	changed.Content = "Replace it.\n"
	if err := st.InstallItem(changed, func(bool) error { t.Fatal("unexpected binding of changed Skill"); return nil }); !errors.Is(err, ErrSkillExists) {
		t.Fatalf("expected collision, got %v", err)
	}
	saved, err := st.GetItem(item.ID)
	if err != nil || !item.SameDefinition(saved) {
		t.Fatalf("the existing Skill changed: %+v, %v", saved, err)
	}
}

func TestSkillSourceURL(t *testing.T) {
	const blob = "https://github.com/example/skills/blob/a1b2c3/skills/draft-check/SKILL.md"
	const raw = "https://raw.githubusercontent.com/example/skills/a1b2c3/skills/draft-check/SKILL.md"
	if got, err := MarkdownURL(blob); err != nil || got != raw {
		t.Fatalf("convert %q = %q, %v", blob, got, err)
	}
	for _, address := range []string{"file:///SKILL.md", "https://127.0.0.1/SKILL.md", "https://github.com/example/skills"} {
		if _, err := DownloadMarkdown(t.Context(), address); err == nil {
			t.Fatalf("accepted invalid Skill source %q", address)
		}
	}
}
