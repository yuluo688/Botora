package store

import (
	"bytes"
	"database/sql"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestBotAppearancePersistenceAndIdempotentCreate(t *testing.T) {
	dir := t.TempDir()
	db, err := openWithTestBot(dir)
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
	db, err := openWithTestBot(t.TempDir())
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
			a := BotAppearance{Color: c, Shape: s, Style: "volume", Eyes: "round"}
			if !a.Valid() {
				t.Fatalf("expected valid V2 appearance for color=%s shape=%s", c, s)
			}
		}
	}
	if (BotAppearance{Color: "neon", Shape: "square", Style: "volume", Eyes: "round"}).Valid() {
		t.Fatal("expected invalid color to fail")
	}
	if (BotAppearance{Color: "blue", Shape: "octagon", Style: "volume", Eyes: "round"}).Valid() {
		t.Fatal("expected invalid shape to fail")
	}
	for _, removed := range []string{"natural", "bean", "slim", "dot", "happy", "sparkle", "calm"} {
		if (BotAppearance{Color: "blue", Shape: "square", Style: "volume", Eyes: removed}).Valid() {
			t.Fatalf("expected removed eye expression %q to fail validation", removed)
		}
	}
}

func TestUpdateBotConfigAndBotBusy(t *testing.T) {
	db, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	b, err := db.CreateBot("cfg-bot", "原名", "原分工", DefaultBotAppearance())
	if err != nil {
		t.Fatal(err)
	}
	busy, err := db.BotBusy(b.ID)
	if err != nil || busy {
		t.Fatalf("new bot should not be busy: busy=%v err=%v", busy, err)
	}

	newName := "新名称"
	newRole := "新分工"
	pinned := true
	off := false
	app := BotAppearance{Color: "mint", Shape: "cat", Style: "flat", Eyes: "wink", FollowState: &off}
	prov := "p1"
	modelID := "m1"
	effort := "high"
	mcps := []string{"mcp-a"}
	skills := []string{"skill-a"}
	hc := HostControlOff

	updated, err := db.UpdateBotConfig(b.ID, BotConfigUpdate{
		Name:            &newName,
		Role:            &newRole,
		Appearance:      &app,
		Pinned:          &pinned,
		ModelProviderID: &prov,
		ModelID:         &modelID,
		ReasoningEffort: &effort,
		MCPServers:      &mcps,
		Skills:          &skills,
		HostControl:     &hc,
	})
	if err != nil {
		t.Fatalf("UpdateBotConfig failed: %v", err)
	}
	if updated.Name != newName || updated.Role != newRole || !updated.Pinned ||
		updated.ModelProviderID != prov || updated.ModelID != modelID || updated.ReasoningEffort != effort ||
		updated.HostControl != HostControlOff || len(updated.MCPServers) != 1 || updated.MCPServers[0] != "mcp-a" ||
		len(updated.Skills) != 1 || updated.Skills[0] != "skill-a" ||
		updated.Appearance.Shape != "cat" || updated.Appearance.FollowState == nil || *updated.Appearance.FollowState {
		t.Fatalf("unexpected updated bot: %+v", updated)
	}

	// Invalid reasoning effort should be rejected.
	badEffort := "ultra"
	if _, err := db.UpdateBotConfig(b.ID, BotConfigUpdate{ReasoningEffort: &badEffort}); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict for invalid reasoning effort, got %v", err)
	}

	// Partial update preserves existing extensions, pinned state, and reasoning effort.
	onlyName := "再改名"
	partial, err := db.UpdateBotConfig(b.ID, BotConfigUpdate{Name: &onlyName})
	if err != nil {
		t.Fatalf("partial UpdateBotConfig failed: %v", err)
	}
	if partial.Name != onlyName || partial.Role != newRole || !partial.Pinned ||
		partial.ReasoningEffort != effort ||
		len(partial.MCPServers) != 1 || len(partial.Skills) != 1 {
		t.Fatalf("partial update lost existing fields: %+v", partial)
	}

	// Resetting reasoning effort back to default empty string works.
	emptyEffort := ""
	cleared, err := db.UpdateBotConfig(b.ID, BotConfigUpdate{ReasoningEffort: &emptyEffort})
	if err != nil || cleared.ReasoningEffort != "" {
		t.Fatalf("failed to clear reasoning effort: %+v err=%v", cleared, err)
	}

	// UpdateBot should also preserve MCPServers and Skills on returned Bot.
	afterSimple, err := db.UpdateBot(b.ID, "简改名", "简分工")
	if err != nil {
		t.Fatalf("UpdateBot failed: %v", err)
	}
	if len(afterSimple.MCPServers) != 1 || len(afterSimple.Skills) != 1 {
		t.Fatalf("UpdateBot dropped extensions: %+v", afterSimple)
	}

	if _, err := db.SubmitChat(b.ID, "busy-check", "hello", ""); err != nil {
		t.Fatal(err)
	}
	busy, err = db.BotBusy(b.ID)
	if err != nil || !busy {
		t.Fatalf("bot with queued task should be busy: busy=%v err=%v", busy, err)
	}
}

func tinyAvatarPNG() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	img.Set(0, 0, color.RGBA{R: 72, G: 168, B: 232, A: 255})
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func TestCustomBotAndGroupAvatars(t *testing.T) {
	dir := t.TempDir()
	db, err := openWithTestBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	pngBytes := tinyAvatarPNG()
	img1, err := db.SaveUploadedImage("owner-a", "bot1.png", "image/png", pngBytes)
	if err != nil {
		t.Fatal(err)
	}
	img2, err := db.SaveUploadedImage("owner-a", "bot2.png", "image/png", pngBytes)
	if err != nil {
		t.Fatal(err)
	}
	imgOther, err := db.SaveUploadedImage("owner-b", "other.png", "image/png", pngBytes)
	if err != nil {
		t.Fatal(err)
	}

	// Owner mismatch must fail with ErrInvalidAvatar.
	badApp := DefaultBotAppearance()
	badApp.ImageID = imgOther.ID
	if _, _, err := db.CreateBotWithRequest(BotCreation{
		Key: "bot-bad-avatar", Name: "错图", RequestedRole: "", Role: "助手",
		Config: BotConfigUpdate{Appearance: &badApp}, Owner: "owner-a",
	}); !errors.Is(err, ErrInvalidAvatar) {
		t.Fatalf("expected ErrInvalidAvatar for cross-owner image, got %v", err)
	}

	// Create Bot with custom avatar.
	app1 := DefaultBotAppearance()
	app1.ImageID = img1.ID
	b2, created, err := db.CreateBotWithRequest(BotCreation{
		Key: "bot-custom-1", Name: "头像测试Bot", RequestedRole: "", Role: "助手",
		Config: BotConfigUpdate{Appearance: &app1}, Owner: "owner-a",
	})
	if err != nil || !created || b2.Appearance.ImageID != img1.ID {
		t.Fatalf("CreateBotWithRequest failed: created=%v bot=%+v err=%v", created, b2, err)
	}

	// Cannot reuse bound image on another Bot.
	if _, err := db.UpdateBotConfig("b1", BotConfigUpdate{Appearance: &app1, Owner: "owner-a"}); !errors.Is(err, ErrInvalidAvatar) {
		t.Fatalf("expected ErrInvalidAvatar when reusing bound image, got %v", err)
	}

	// ReconcileMedia must keep bound avatar files.
	if err := db.ReconcileMedia(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, f, err := db.OpenAvatarImage(img1.ID, "other-session"); err != nil {
		t.Fatalf("bound avatar should be readable across sessions: %v", err)
	} else {
		_ = f.Close()
	}

	// Replace Bot avatar with img2 -> img1 should be removed and img2 retained.
	app2 := app1
	app2.ImageID = img2.ID
	b2, err = db.UpdateBotConfig(b2.ID, BotConfigUpdate{Appearance: &app2, Owner: "owner-a"})
	if err != nil || b2.Appearance.ImageID != img2.ID {
		t.Fatalf("UpdateBotConfig replace avatar failed: bot=%+v err=%v", b2, err)
	}
	if _, _, err := db.OpenAvatarImage(img1.ID, "owner-a"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected replaced avatar img1 to be deleted, got %v", err)
	}

	// Clear Bot avatar back to preset -> img2 should be removed.
	appClear := app2
	appClear.ImageID = ""
	b2, err = db.UpdateBotConfig(b2.ID, BotConfigUpdate{Appearance: &appClear, Owner: "owner-a"})
	if err != nil || b2.Appearance.ImageID != "" {
		t.Fatalf("UpdateBotConfig clear avatar failed: bot=%+v err=%v", b2, err)
	}
	if _, _, err := db.OpenAvatarImage(img2.ID, "owner-a"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected cleared avatar img2 to be deleted, got %v", err)
	}

	// Group avatar lifecycle: create, replace, reconcile, clear.
	gImg1, err := db.SaveUploadedImage("owner-a", "grp1.png", "image/png", pngBytes)
	if err != nil {
		t.Fatal(err)
	}
	gImg2, err := db.SaveUploadedImage("owner-a", "grp2.png", "image/png", pngBytes)
	if err != nil {
		t.Fatal(err)
	}
	grp, err := db.CreateGroupWithOptions(GroupCreation{
		Key: "grp-avatar-1", Name: "视觉设计组", Topic: "头像验证", Mode: "discuss",
		MemberIDs: []string{"b1", b2.ID}, AvatarImageID: gImg1.ID, Owner: "owner-a",
	})
	if err != nil || grp.AvatarImageID != gImg1.ID {
		t.Fatalf("CreateGroupWithOptions failed: grp=%+v err=%v", grp, err)
	}
	// Idempotent retry with same avatar succeeds; different avatar conflicts.
	retryGrp, err := db.CreateGroupWithOptions(GroupCreation{
		Key: "grp-avatar-1", Name: "视觉设计组", Topic: "头像验证", Mode: "discuss",
		MemberIDs: []string{"b1", b2.ID}, AvatarImageID: gImg1.ID, Owner: "owner-a",
	})
	if err != nil || retryGrp.ID != grp.ID {
		t.Fatalf("idempotent group create failed: grp=%+v err=%v", retryGrp, err)
	}
	if _, err := db.CreateGroupWithOptions(GroupCreation{
		Key: "grp-avatar-1", Name: "视觉设计组", Topic: "头像验证", Mode: "discuss",
		MemberIDs: []string{"b1", b2.ID}, AvatarImageID: gImg2.ID, Owner: "owner-a",
	}); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict for mismatched retry avatar, got %v", err)
	}

	grp, err = db.UpdateGroupWithOptions(grp.ID, GroupUpdate{
		Name: "视觉设计组", Topic: "更新", Mode: "mention", MemberIDs: []string{"b1", b2.ID},
		AvatarImageID: &gImg2.ID, Owner: "owner-a",
	})
	if err != nil || grp.AvatarImageID != gImg2.ID {
		t.Fatalf("UpdateGroupWithOptions failed: grp=%+v err=%v", grp, err)
	}
	if _, _, err := db.OpenAvatarImage(gImg1.ID, "owner-a"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected replaced group avatar gImg1 to be deleted, got %v", err)
	}
	if err := db.ReconcileMedia(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, f, err := db.OpenAvatarImage(gImg2.ID, "other-session"); err != nil {
		t.Fatalf("bound group avatar should survive ReconcileMedia: %v", err)
	} else {
		_ = f.Close()
	}

	empty := ""
	grp, err = db.UpdateGroupUIConfig(grp.ID, "owner-a", nil, &empty)
	if err != nil || grp.AvatarImageID != "" {
		t.Fatalf("UpdateGroupUIConfig clear failed: grp=%+v err=%v", grp, err)
	}
	if _, _, err := db.OpenAvatarImage(gImg2.ID, "owner-a"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("expected cleared group avatar gImg2 to be deleted, got %v", err)
	}
}
