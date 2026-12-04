package store

import (
	"errors"
	"slices"
	"testing"
)

func TestInstallMCPCommitsSettingsAndSelfBindingTogether(t *testing.T) {
	db, err := openWithTestBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	other, err := db.CreateBot("other-install-scope", "其他 Bot", "")
	if err != nil {
		t.Fatal(err)
	}
	stale := []string{"removed-server"}
	if _, err := db.UpdateBotExtensions(other.ID, &stale, nil); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveAppSettings("old-encrypted-settings"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SubmitMessage("b1", "", "install-extension", "安装 MCP", nil, nil, true, ""); err != nil {
		t.Fatal(err)
	}
	task, err := db.ClaimNext(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SaveAppSettingsWithBotMCP(t.Context(), task, "removed-server", "new-encrypted-settings"); !errors.Is(err, ErrExtensionIDInUse) {
		t.Fatalf("a new MCP would have activated a stale binding: %v", err)
	}
	if saved, err := db.AppSettings(); err != nil || saved != "old-encrypted-settings" {
		t.Fatalf("failed install wrote settings: %q, %v", saved, err)
	}
	if err := db.SaveAppSettingsWithBotMCP(t.Context(), task, "new-server", "new-encrypted-settings"); err != nil {
		t.Fatal(err)
	}
	if saved, err := db.AppSettings(); err != nil || saved != "new-encrypted-settings" {
		t.Fatalf("settings were not committed: %q, %v", saved, err)
	}
	if bot, err := db.Bot(task.BotID); err != nil || !slices.Equal(bot.MCPServers, []string{"new-server"}) {
		t.Fatalf("self binding was not committed: %v, %v", bot.MCPServers, err)
	}
}
