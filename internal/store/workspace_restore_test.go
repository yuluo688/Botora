package store

import (
	"database/sql"
	"errors"
	"testing"
)

func TestWorkspaceRestoreScopedAndValidated(t *testing.T) {
	db, err := openWithTestBot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	good := RestoreCandidates{Origins: []string{"https://example.com/"}, Selected: 0, Omitted: 1}
	if err := db.SaveWorkspaceRestore("b1", good); err != nil {
		t.Fatal(err)
	}
	a, err := db.WorkspaceRestore("b1")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SaveWorkspaceRestore("b1", good); err != nil {
		t.Fatal(err)
	}
	b, err := db.WorkspaceRestore("b1")
	if err != nil || a.Revision != b.Revision {
		t.Fatal("unchanged checkpoint changed revision", err)
	}
	for _, raw := range []string{"https://example.com/path", "https://example.com/?token=secret", "https://example.com/#secret", "https://user:secret@example.com/"} {
		if err := db.SaveWorkspaceRestore("b1", RestoreCandidates{Origins: []string{raw}, Selected: 0}); !errors.Is(err, ErrConflict) {
			t.Fatalf("accepted %s: %v", raw, err)
		}
	}
	if _, err := db.WorkspaceRestore("b2"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("checkpoint leaked across bots", err)
	}
	got, err := db.WorkspaceRestore("b1")
	if err != nil || got.Revision != a.Revision {
		t.Fatal("invalid checkpoint replaced valid checkpoint", err)
	}
}
