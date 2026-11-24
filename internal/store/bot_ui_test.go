package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestBotAppearancePersistenceAndIdempotentCreate(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	off := false
	a := BotAppearance{Color: "pink", Shape: "triangle", Style: "flat", Eyes: "sideeye", FollowState: &off}
	b, err := db.CreateBot("appearance-request", "助手", "资料核对", a)
	if err != nil {
		t.Fatal(err)
	}
	retry, err := db.CreateBot("appearance-request", "助手", "资料核对", a)
	if err != nil || retry.ID != b.ID {
		t.Fatal("create retry changed identity", err)
	}
	other := a
	other.Eyes = "wink"
	if _, err = db.CreateBot("appearance-request", "助手", "资料核对", other); !errors.Is(err, ErrConflict) {
		t.Fatal("same request accepted a different appearance", err)
	}
	pinned := true
	if _, err = db.UpdateBotUI(b.ID, nil, &pinned); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	saved, err := db.Bot(b.ID)
	if err != nil || !sameAppearance(saved.Appearance, a) || !saved.Pinned {
		t.Fatal("appearance and pin were not persistent", saved, err)
	}
	marker := filepath.Join(dir, "bots", b.ID, "workspace", "retained.txt")
	if err = os.WriteFile(marker, []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = db.ArchiveBot(b.ID, true); err != nil {
		t.Fatal(err)
	}
	list, err := db.Bots()
	if err != nil || len(list) != 1 {
		t.Fatal("removed bot still listed", list, err)
	}
	if _, err = db.SubmitChat(b.ID, "archived-task", "must not run", ""); err == nil {
		t.Fatal("archived bot accepted new work")
	}
	if _, err = db.ArchiveBot(b.ID, false); err != nil {
		t.Fatal(err)
	}
	saved, err = db.Bot(b.ID)
	if err != nil || saved.Archived || !sameAppearance(saved.Appearance, a) {
		t.Fatal("restore lost bot", saved, err)
	}
	if content, err := os.ReadFile(marker); err != nil || string(content) != "preserve" {
		t.Fatal("removal changed files", err)
	}
}

func TestMessageDeletionIsScopedAndInvalidatesContext(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	b, err := db.CreateBot("another", "另一个", "")
	if err != nil {
		t.Fatal(err)
	}
	task, err := db.SubmitChat("b1", "delete-test", "private prompt", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.ArchiveBot("b1", true); !errors.Is(err, ErrConflict) {
		t.Fatal("removed busy bot", err)
	}
	if err = db.DeleteChatMessage("b1", task.ID, "user"); !errors.Is(err, ErrConflict) {
		t.Fatal("deleted during active work", err)
	}
	task, err = db.Claim(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.CompleteChat(task.ID, task.Version, "private reply"); err != nil {
		t.Fatal(err)
	}
	if err = db.DeleteChatMessage(b.ID, task.ID, "user"); err == nil {
		t.Fatal("deleted across bots")
	}
	if _, err = db.db.Exec(`INSERT INTO conversation_summaries SELECT id,?,? FROM conversations WHERE bot_id='b1'`, 1, "cached private prompt"); err != nil {
		t.Fatal(err)
	}
	if err = db.DeleteChatMessage("b1", task.ID, "assistant"); err != nil {
		t.Fatal(err)
	}
	c, err := db.Conversation("b1", 0)
	if err != nil || len(c.Turns) != 1 || c.Turns[0].Reply != "" || !c.Turns[0].ReplyDeleted || c.Turns[0].Prompt != "private prompt" {
		t.Fatal("message deletion removed wrong side", c, err)
	}
	var summaries int
	_ = db.db.QueryRow(`SELECT count(*) FROM conversation_summaries`).Scan(&summaries)
	if summaries != 0 {
		t.Fatal("deleted message retained in summary")
	}
	if err = db.DeleteChatMessage("b1", task.ID, "user"); err != nil {
		t.Fatal(err)
	}
	c, err = db.Conversation("b1", 0)
	if err != nil || len(c.Turns) != 0 {
		t.Fatal("fully deleted turn retained", c, err)
	}
	next, err := db.SubmitChat("b1", "next-test", "new prompt", "")
	if err != nil {
		t.Fatal(err)
	}
	_, history, _, err := db.ChatContext(next)
	if err != nil || len(history) != 0 {
		t.Fatal("deleted messages entered model context", history, err)
	}
}

func TestBotAppearanceV2ColorsAndShapesValid(t *testing.T) {
	colors := []string{
		"blue", "sky", "teal", "mint", "lime", "yellow", "orange", "red", "pink",
		"navy", "indigo", "purple", "lavender", "blush", "crimson", "caramel", "sand", "silver",
	}
	shapes := []string{
		"square", "round", "capsule", "triangle", "hexagon", "flower",
		"droplet", "cloud", "diamond", "shield", "cat", "star",
	}
	for _, c := range colors {
		for _, s := range shapes {
			a := BotAppearance{Color: c, Shape: s, Style: "volume", Eyes: "natural"}
			if !a.Valid() {
				t.Fatalf("expected valid V2 appearance for color=%s shape=%s", c, s)
			}
		}
	}
	if (BotAppearance{Color: "neon", Shape: "square", Style: "volume", Eyes: "natural"}).Valid() {
		t.Fatal("expected invalid color to fail")
	}
	if (BotAppearance{Color: "blue", Shape: "octagon", Style: "volume", Eyes: "natural"}).Valid() {
		t.Fatal("expected invalid shape to fail")
	}
}
