package store

import (
	"errors"
	"slices"
	"testing"
)

func botIDs(bots []Bot) []string {
	ids := make([]string, len(bots))
	for i, b := range bots {
		ids[i] = b.ID
	}
	return ids
}

func groupIDs(groups []ChatGroup) []string {
	ids := make([]string, len(groups))
	for i, g := range groups {
		ids[i] = g.ID
	}
	return ids
}

func TestReorderBotsAndPinnedSync(t *testing.T) {
	dir := t.TempDir()
	db, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	b1, err := db.CreateBot("r-b1", "助手一", "")
	if err != nil {
		t.Fatal(err)
	}
	b2, err := db.CreateBot("r-b2", "助手二", "")
	if err != nil {
		t.Fatal(err)
	}
	b3, err := db.CreateBot("r-b3", "助手三", "")
	if err != nil {
		t.Fatal(err)
	}

	// Reorder unpinned bots and verify persistence across reopen.
	reordered, err := db.ReorderBots([]string{b3.ID, b1.ID, b2.ID}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(botIDs(reordered), []string{b3.ID, b1.ID, b2.ID}) {
		t.Fatalf("unexpected bot order: %v", botIDs(reordered))
	}

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	// Creating a new Bot appends after existing custom order.
	b4, err := db.CreateBot("r-b4", "助手四", "")
	if err != nil {
		t.Fatal(err)
	}
	bots, err := db.Bots()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(botIDs(bots), []string{b3.ID, b1.ID, b2.ID, b4.ID}) {
		t.Fatalf("unexpected order after create: %v", botIDs(bots))
	}

	// Explicit pin moves item to top; explicit unpin moves item to top of unpinned section.
	pin := true
	if _, err := db.UpdateBotUI(b2.ID, nil, &pin); err != nil {
		t.Fatal(err)
	}
	bots, err = db.Bots()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(botIDs(bots), []string{b2.ID, b3.ID, b1.ID, b4.ID}) || !bots[0].Pinned {
		t.Fatalf("unexpected order after explicit pin: %v (pinned=%v)", botIDs(bots), bots[0].Pinned)
	}

	// Dragging an unpinned Bot before a pinned Bot updates pinned status together with order.
	reordered, err = db.ReorderBots([]string{b4.ID, b2.ID, b3.ID, b1.ID}, map[string]bool{b4.ID: true})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(botIDs(reordered), []string{b4.ID, b2.ID, b3.ID, b1.ID}) || !reordered[0].Pinned || !reordered[1].Pinned {
		t.Fatalf("unexpected cross-zone pin order: %+v", reordered)
	}

	// Unpinning via drag moves item into unpinned section smoothly.
	reordered, err = db.ReorderBots([]string{b2.ID, b3.ID, b4.ID, b1.ID}, map[string]bool{b4.ID: false})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(botIDs(reordered), []string{b2.ID, b3.ID, b4.ID, b1.ID}) || reordered[2].Pinned {
		t.Fatalf("unexpected cross-zone unpin order: %+v", reordered)
	}

	// Explicit unpin moves b2 to top of unpinned items (b2, b3, b4, b1).
	unpin := false
	if _, err := db.UpdateBotUI(b2.ID, nil, &unpin); err != nil {
		t.Fatal(err)
	}
	bots, err = db.Bots()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(botIDs(bots), []string{b2.ID, b3.ID, b4.ID, b1.ID}) || bots[0].Pinned {
		t.Fatalf("unexpected order after explicit unpin: %v", botIDs(bots))
	}

	// Validation rejections.
	for _, invalid := range [][]string{{}, {"bad-id"}, {b1.ID, b1.ID}, {"b999"}} {
		if _, err := db.ReorderBots(invalid, nil); !errors.Is(err, ErrConflict) {
			t.Fatalf("expected ErrConflict for %v, got %v", invalid, err)
		}
	}
}

func TestReorderGroupsAndPinnedSync(t *testing.T) {
	db, err := openWithTestBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	b2, err := db.CreateBot("g-b2", "成员二", "")
	if err != nil {
		t.Fatal(err)
	}
	g1, err := db.CreateGroup("g-req-1", "群组一", "", "discuss", 0, []string{"b1", b2.ID})
	if err != nil {
		t.Fatal(err)
	}
	g2, err := db.CreateGroup("g-req-2", "群组二", "", "discuss", 0, []string{"b1", b2.ID})
	if err != nil {
		t.Fatal(err)
	}
	g3, err := db.CreateGroup("g-req-3", "群组三", "", "discuss", 0, []string{"b1", b2.ID})
	if err != nil {
		t.Fatal(err)
	}

	reordered, err := db.ReorderGroups([]string{g3.ID, g1.ID, g2.ID}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(groupIDs(reordered), []string{g3.ID, g1.ID, g2.ID}) {
		t.Fatalf("unexpected group order: %v", groupIDs(reordered))
	}

	pin := true
	if _, err := db.UpdateGroupUI(g2.ID, &pin); err != nil {
		t.Fatal(err)
	}
	groups, err := db.Groups()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(groupIDs(groups), []string{g2.ID, g3.ID, g1.ID}) || !groups[0].Pinned {
		t.Fatalf("unexpected group order after pin: %v", groupIDs(groups))
	}

	reordered, err = db.ReorderGroups([]string{g1.ID, g2.ID, g3.ID}, map[string]bool{g1.ID: true})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(groupIDs(reordered), []string{g1.ID, g2.ID, g3.ID}) || !reordered[0].Pinned || !reordered[1].Pinned {
		t.Fatalf("unexpected group order after cross-zone drag: %+v", reordered)
	}

	if _, err := db.ArchiveGroup(g2.ID, true); err != nil {
		t.Fatal(err)
	}
	groups, err = db.Groups()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(groupIDs(groups), []string{g1.ID, g3.ID}) {
		t.Fatalf("unexpected group order after archive: %v", groupIDs(groups))
	}
}
