package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"botora/internal/botid"
	"botora/internal/i18n"
)

func TestBotConfigurationFailureRollsBackCreateAndEdit(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	off := HostControlOff
	_, err = db.db.Exec(`CREATE TRIGGER fixture_reject_host BEFORE UPDATE OF host_control ON bots
		WHEN NEW.host_control='off' BEGIN SELECT RAISE(ABORT, 'fixture write failure'); END`)
	if err != nil {
		t.Fatal(err)
	}
	req := BotCreation{Key: "atomic", Name: "原始名称", Role: "原始角色", Welcome: "问候",
		Config: BotConfigUpdate{HostControl: &off}}
	if _, _, err := db.CreateBotWithRequest(req); err == nil {
		t.Fatal("create reported success after configuration failure")
	}
	if _, found, err := db.FindBotRequest(req); err != nil || found {
		t.Fatal("failed create left an idempotency record", err)
	}
	bot, err := db.CreateBot("valid", "原始名称", "原始角色")
	if err != nil {
		t.Fatal(err)
	}
	newName := "改后的名称"
	if _, err := db.UpdateBotConfig(bot.ID, BotConfigUpdate{Name: &newName, HostControl: &off}); err == nil {
		t.Fatal("edit reported success after configuration failure")
	}
	saved, err := db.Bot(bot.ID)
	if err != nil || saved.Name != bot.Name || saved.HostControl != bot.HostControl {
		t.Fatal(saved, err)
	}
}

func TestCreateBotsKeepsIsolatedDirectoriesAndAllowsUnlimitedCount(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if bots, err := db.Bots(); err != nil || len(bots) != 0 {
		t.Fatalf("fresh install should have no Bots: %+v %v", bots, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "bots")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("fresh install should have no Bot workspace directories: %v", err)
	}
	for i := 1; i <= 40; i++ {
		id := botid.Of(i)
		bot, err := db.CreateBot(id, fmt.Sprintf("Bot %02d", i), "")
		if err != nil || bot.ID != id {
			t.Fatalf("creating %s: %+v %v", id, bot, err)
		}
		if err := os.WriteFile(filepath.Join(dir, "bots", id, "workspace", "marker"), []byte(id), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if bot, err := db.CreateBot("b40", "Bot 40", ""); err != nil || bot.ID != "b40" {
		t.Fatal("idempotent retry should still succeed", bot, err)
	}
	if _, err := db.Conversation("b40", 0); err != nil {
		t.Fatal("larger ID has no conversation", err)
	}
	if _, err := db.Conversation("b41", 0); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("uncreated ID should return ErrNoRows", err)
	}
	for _, id := range []string{"b1", "b33", "b40"} {
		bytes, err := os.ReadFile(filepath.Join(dir, "bots", id, "workspace", "marker"))
		if err != nil || string(bytes) != id {
			t.Fatalf("%s workspace: %q %v", id, bytes, err)
		}
	}
}

func TestTaskHistoryIncludesDiagnosticsAndUsesScopedCursor(t *testing.T) {
	db, err := openWithTestBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	addSampleBots(t, db)
	old, err := db.SubmitChat("b1", "old-fixture", "historical task", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Transition(old.ID, old.Version, "succeeded", "past result"); err != nil {
		t.Fatal(err)
	}
	for i := range 20 {
		if _, err = db.SubmitChat("b1", fmt.Sprint(i), "chat", ""); err != nil {
			t.Fatal(err)
		}
	}
	first, err := db.BotTasks("b1", "")
	if err != nil || len(first.Tasks) != 20 || first.Next != first.Tasks[19].ID {
		t.Fatal("invalid first page", first, err)
	}
	next, err := db.BotTasks("b1", first.Next)
	if err != nil || len(next.Tasks) != 1 || next.Tasks[0].ID != old.ID || next.Tasks[0].Kind != KindChat || next.Next != "" {
		t.Fatal("historical task missing or reclassified", next, err)
	}
	if _, err = db.BotTasks("b2", first.Next); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("cursor escaped Bot", err)
	}
}

func TestRandomAppearanceRoleAndWelcomeMessage(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	seen := map[string]bool{}
	for range 20 {
		a := RandomBotAppearance()
		if !a.Valid() {
			t.Fatalf("invalid random appearance: %+v", a)
		}
		seen[appearanceJSON(a)] = true
	}
	if len(seen) < 2 {
		t.Fatalf("expected randomized appearances to vary, got %d unique", len(seen))
	}

	role := GenerateDefaultRole("前端设计助手")
	if role == "" || role == "前端设计助手" {
		t.Fatalf("unexpected generated role: %q", role)
	}
	welcome := DefaultBotWelcome("前端设计助手", role)
	req := BotCreation{Key: "req-welcome-1", Name: "前端设计助手", Role: role, Welcome: welcome}
	bot, created, err := db.CreateBotWithRequest(req)
	if err != nil || !created || bot.Role != role {
		t.Fatalf("CreateBotWithRequest failed: bot=%+v created=%v err=%v", bot, created, err)
	}
	req.Welcome = "ignored duplicate"
	if retried, created, err := db.CreateBotWithRequest(req); err != nil || created || retried.ID != bot.ID {
		t.Fatalf("retry created another Bot: %+v %v %v", retried, created, err)
	}

	conv, err := db.Conversation(bot.ID, 0)
	if err != nil || len(conv.Turns) != 1 || conv.Turns[0].Prompt != "" || conv.Turns[0].Reply != welcome {
		t.Fatalf("unexpected welcome conversation: %+v err=%v", conv, err)
	}
	bots, err := db.Bots()
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, b := range bots {
		if b.ID == bot.ID && b.Preview != "" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected welcome preview in Bots(): %+v", bots)
	}

	if err := db.DeleteChatMessage(bot.ID, conv.Turns[0].TaskID, "assistant"); err != nil {
		t.Fatal(err)
	}
	afterDel, err := db.Conversation(bot.ID, 0)
	if err != nil || len(afterDel.Turns) != 0 {
		t.Fatalf("expected deleted welcome turn to be removed cleanly, got %+v err=%v", afterDel, err)
	}
}

func TestBotDefaultsAndUILocalePersistence(t *testing.T) {
	roleCN := GenerateDefaultRoleForLocale("Frontend Helper", i18n.ZhCN)
	roleTW := GenerateDefaultRoleForLocale("Frontend Helper", i18n.ZhTW)
	roleEN := GenerateDefaultRoleForLocale("Frontend Helper", i18n.En)
	roleJA := GenerateDefaultRoleForLocale("Frontend Helper", i18n.Ja)
	if roleCN == "" || roleTW == "" || roleEN == "" || roleJA == "" {
		t.Fatalf("unexpected empty generated roles: cn=%q tw=%q en=%q ja=%q", roleCN, roleTW, roleEN, roleJA)
	}
	if roleEN == roleCN || roleJA == roleCN || roleTW == roleCN {
		t.Fatalf("expected distinct localized roles, got cn=%q tw=%q en=%q ja=%q", roleCN, roleTW, roleEN, roleJA)
	}

	welcomeCN := DefaultBotWelcomeForLocale("Frontend Helper", roleCN, i18n.ZhCN)
	welcomeTW := DefaultBotWelcomeForLocale("Frontend Helper", roleTW, i18n.ZhTW)
	welcomeEN := DefaultBotWelcomeForLocale("Frontend Helper", roleEN, i18n.En)
	welcomeJA := DefaultBotWelcomeForLocale("Frontend Helper", roleJA, i18n.Ja)
	if welcomeEN == welcomeCN || welcomeJA == welcomeCN || welcomeTW == welcomeCN {
		t.Fatalf("expected distinct localized welcomes, got cn=%q tw=%q en=%q ja=%q", welcomeCN, welcomeTW, welcomeEN, welcomeJA)
	}

	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	for _, pref := range []string{"en", "ja", "zh-TW", "system"} {
		if err := db.SaveUILocale(pref); err != nil {
			t.Fatalf("SaveUILocale(%q): %v", pref, err)
		}
		got, err := db.UILocale()
		if err != nil || got != pref {
			t.Fatalf("UILocale() after %q = (%q, %v)", pref, got, err)
		}
	}
}
