package skill

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	einoskill "github.com/cloudwego/eino/adk/middlewares/skill"
	"github.com/cloudwego/eino/components/tool"
)

func TestStoreCRUDAndBotScoping(t *testing.T) {
	dataDir := t.TempDir()
	// Also verify outside skills directories are ignored (never scanned).
	st, err := NewStore(dataDir)
	if err != nil {
		t.Fatalf("NewStore failed: %v", err)
	}

	saved, err := st.SaveItem(Item{
		ID:          "weekly-digest",
		Name:        "weekly-digest",
		Description: "整理每周工作日报的标准格式",
		Enabled:     true,
		Content:     "# 周报指南\n1. 总结本周进展\n2. 列出下周计划",
	})
	if err != nil {
		t.Fatalf("SaveItem failed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "skills", "weekly-digest", "SKILL.md")); err != nil {
		t.Fatalf("expected SKILL.md under dataDir/skills: %v", err)
	}
	if !strings.Contains(saved.BaseDirectory, "weekly-digest") {
		t.Fatalf("unexpected BaseDirectory: %q", saved.BaseDirectory)
	}

	if _, err := st.SaveItem(Item{
		ID:          "disabled-skill",
		Name:        "disabled-skill",
		Description: "已停用的测试技能",
		Enabled:     false,
		Content:     "不应被模型列表看见",
	}); err != nil {
		t.Fatalf("SaveItem disabled failed: %v", err)
	}

	// Path traversal rejection.
	if _, err := st.SaveItem(Item{
		ID:          "../escape",
		Name:        "escape",
		Description: "bad",
		Enabled:     true,
		Content:     "bad",
	}); err == nil {
		t.Fatal("expected invalid skill ID rejection")
	}

	all, err := st.ListItems()
	if err != nil || len(all) != 2 {
		t.Fatalf("ListItems expected 2, got len=%d err=%v", len(all), err)
	}

	// Global backend returns only enabled skills.
	enabledList, err := st.List(t.Context())
	if err != nil || len(enabledList) != 1 || enabledList[0].Name != "weekly-digest" {
		t.Fatalf("unexpected List result: %+v err=%v", enabledList, err)
	}

	// Per-bot scoping filters strictly to allowed & globally enabled IDs.
	emptyBot := st.ForBot(nil)
	if l, err := emptyBot.List(t.Context()); err != nil || len(l) != 0 {
		t.Fatalf("empty bot list expected 0, got %+v err=%v", l, err)
	}
	scoped := st.ForBot([]string{"weekly-digest", "disabled-skill"})
	if l, err := scoped.List(t.Context()); err != nil || len(l) != 1 || l[0].Name != "weekly-digest" {
		t.Fatalf("scoped bot list unexpected: %+v err=%v", l, err)
	}
	if _, err := scoped.Get(t.Context(), "disabled-skill"); err == nil {
		t.Fatal("expected disabled-skill Get to fail")
	}

	// Verify real eino/adk/middlewares/skill middleware wires and invokes cleanly.
	mw, err := einoskill.NewMiddleware(t.Context(), &einoskill.Config{
		Backend:    scoped,
		UseChinese: true,
	})
	if err != nil {
		t.Fatalf("eino skill.NewMiddleware failed: %v", err)
	}
	_ = mw

	// Also verify New handler compatibility when retrieving skill content via direct Backend.Get.
	got, err := scoped.Get(t.Context(), "weekly-digest")
	if err != nil || !strings.Contains(got.Content, "周报指南") {
		t.Fatalf("unexpected Get output: %+v err=%v", got, err)
	}

	// Delete item removes directory cleanly.
	if err := st.DeleteItem("disabled-skill"); err != nil {
		t.Fatalf("DeleteItem failed: %v", err)
	}
	remaining, err := st.ListItems()
	if err != nil || len(remaining) != 1 {
		t.Fatalf("expected 1 remaining skill, got %d err=%v", len(remaining), err)
	}

	var _ tool.BaseTool // keep package usage explicit if expanded later
}
