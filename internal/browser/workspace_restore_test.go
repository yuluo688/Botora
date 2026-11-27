package browser

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRestoreOriginRejectsSensitiveOrAmbiguousAddresses(t *testing.T) {
	for _, raw := range []string{"https://example.com/path", "https://example.com/?token=secret", "https://example.com/#secret", "https://u:p@example.com/", "https://example.com/?", "file:///tmp/a", "javascript:alert(1)", "https://example.com/%2f"} {
		if _, ok := restoreOrigin(raw); ok {
			t.Errorf("accepted %q", raw)
		}
	}
	for _, raw := range []string{"https://example.com/", "http://127.0.0.1:8765/"} {
		if got, ok := restoreOrigin(raw); !ok || got != raw {
			t.Errorf("rejected %q: %q", raw, got)
		}
	}
}

func TestWorkspaceRestoreReopensSafeOriginsWithProfile(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("requires Chromium")
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "bots", "b1"), 0700); err != nil {
		t.Fatal(err)
	}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<title>fixture</title><input id="draft">`)
	}))
	defer site.Close()
	manager := New(t.Context(), os.Getenv("BOTORA_BROWSER_EXECUTABLE"), "unused", time.Second)
	defer manager.Close()
	profiles, err := NewDirectWorkspaceProfiles(t.Context(), dir, os.Getenv("BOTORA_BROWSER_EXECUTABLE"), "unused", manager)
	if err != nil {
		t.Fatal(err)
	}
	defer profiles.Close()
	session, err := profiles.OpenWorkspace(t.Context(), "b1", site.URL+"/")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = session.EvaluateWorkspace(t.Context(), `localStorage.setItem('persistent', 'yes'); document.querySelector('#draft').value='unsaved'`); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/?token=secret", "/"} {
		page, err := session.workspaceGroup.newTab(t.Context(), PublicWidth, PublicHeight)
		if err != nil {
			t.Fatal(err)
		}
		page.trackWorkspaceNavigation()
		if err = page.configureWorkspace(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err = page.WorkspaceNavigate(t.Context(), site.URL+path); err != nil {
			t.Fatal(err)
		}
	}
	var saved WorkspaceRestore
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		saved, err = session.WorkspaceRestoreCandidates(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(saved.Origins) == 2 && saved.Omitted == 1 {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if len(saved.Origins) != 2 || saved.Omitted != 1 || saved.Selected < 0 {
		t.Fatalf("unexpected candidates: %+v", saved)
	}
	if err = session.Finish(); err != nil {
		t.Fatal(err)
	}
	session, err = profiles.RestoreWorkspace(t.Context(), "b1", saved)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	tabs, err := session.WorkspaceTabs(t.Context())
	if err != nil || len(tabs) != 2 {
		t.Fatalf("tabs: %+v %v", tabs, err)
	}
	value, err := session.EvaluateWorkspace(t.Context(), `[localStorage.getItem('persistent'),document.querySelector('#draft').value]`)
	if err != nil || fmt.Sprint(value) != "[yes ]" {
		t.Fatalf("profile or form state: %v %v", value, err)
	}
}
