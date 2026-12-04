package browser

import (
	"path/filepath"
	"testing"
	"time"

	"botora/internal/teststore"
)

func TestWorkspaceProfileDirectoriesArePrivateAndExclusive(t *testing.T) {
	// DirectWorkspace checks directory reservations without starting Chromium.
	dir := t.TempDir()
	db, err := teststore.OpenWithBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.CreateBot("other", "Second", ""); err != nil {
		t.Fatal(err)
	}
	const proxy = "http://127.0.0.1:12345"
	shared := New(t.Context(), "", proxy, time.Second)
	defer shared.Close()
	profiles, err := NewDirectWorkspaceProfiles(t.Context(), dir, "", proxy, shared)
	if err != nil {
		t.Fatal(err)
	}
	defer profiles.Close()

	b1, err := profiles.reserve(t.Context(), "b1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := profiles.reserve(t.Context(), "b1"); err == nil {
		t.Fatal("duplicate session did not respect the exclusive reservation")
	}
	b2, err := profiles.reserve(t.Context(), "b2")
	if err != nil || b1.profile == b2.profile || b1.stream != b2.stream ||
		b1.profile != filepath.Join(dir, "bots", "b1", "browser-workspace") {
		t.Fatal("Bot workspace profiles are not separated or did not share the stream cap", err)
	}
	profiles.release("b1")
	again, err := profiles.reserve(t.Context(), "b1")
	if err != nil || again.profile != b1.profile {
		t.Fatal("a new session did not reuse the same Bot workspace directory", err)
	}
	if _, err := profiles.OpenWorkspace(t.Context(), "b2", "javascript:alert(1)"); err == nil {
		t.Fatal("accepted non-http URL in OpenWorkspace")
	}
}
