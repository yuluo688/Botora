package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"bothub/internal/botid"
)

func TestCreateBotsKeepsIsolatedDirectoriesAndAllowsUnlimitedCount(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if bots, err := db.Bots(); err != nil || len(bots) != 1 || bots[0].ID != "b1" {
		t.Fatalf("fresh install should have one Bot: %+v %v", bots, err)
	}
	for i := 2; i <= 40; i++ {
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
	for _, id := range []string{"b2", "b33", "b40"} {
		bytes, err := os.ReadFile(filepath.Join(dir, "bots", id, "workspace", "marker"))
		if err != nil || string(bytes) != id {
			t.Fatalf("%s workspace: %q %v", id, bytes, err)
		}
	}
}

func TestTaskHistoryIncludesDiagnosticsAndUsesScopedCursor(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	addSampleBots(t, db)
	old, err := db.Submit("b1", "old-fixture", "historical task")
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
	if err != nil || len(next.Tasks) != 1 || next.Tasks[0].ID != old.ID || next.Tasks[0].Kind != KindFixture || next.Next != "" {
		t.Fatal("historical task missing or reclassified", next, err)
	}
	if _, err = db.BotTasks("b2", first.Next); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("cursor escaped Bot", err)
	}
}
