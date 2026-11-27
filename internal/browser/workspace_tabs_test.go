package browser

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWorkspaceDiscoversRealPopup(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("requires Chromium")
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "bots", "b1"), 0700); err != nil {
		t.Fatal(err)
	}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/popup" {
			fmt.Fprint(w, `<title>Popup</title><p>popup content</p>`)
			return
		}
		fmt.Fprint(w, `<title>Parent</title><button onclick="window.open('/popup?secret=hidden#fragment','_blank')">Open</button>`)
	}))
	defer site.Close()
	m := New(t.Context(), os.Getenv("BOTORA_BROWSER_EXECUTABLE"), "unused", time.Second)
	defer m.Close()
	p, err := NewDirectWorkspaceProfiles(t.Context(), dir, os.Getenv("BOTORA_BROWSER_EXECUTABLE"), "unused", m)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	s, err := p.OpenWorkspace(t.Context(), "b1", site.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Finish()
	view, err := s.ObserveWorkspace(t.Context())
	if err != nil || len(view.Elements) != 1 {
		t.Fatal(view, err)
	}
	if err := s.ClickWorkspace(t.Context(), view.Elements[0].X, view.Elements[0].Y); err != nil {
		t.Fatal(err)
	}
	var tabs []WorkspaceTab
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		tabs, err = s.WorkspaceTabs(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(tabs) == 2 {
			for _, tab := range tabs {
				if strings.HasSuffix(tab.URL, "/popup") {
					goto found
				}
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
found:
	if len(tabs) != 2 {
		t.Fatalf("expected parent and popup: %+v", tabs)
	}
	for _, tab := range tabs {
		if strings.Contains(tab.URL, "secret") || strings.Contains(tab.URL, "fragment") {
			t.Fatalf("URL not redacted: %s", tab.URL)
		}
		if strings.HasSuffix(tab.URL, "/popup") {
			v, err := tab.Page.ObserveWorkspace(t.Context())
			if err != nil || !strings.Contains(v.Text, "popup content") {
				t.Fatalf("popup unavailable: %+v %v", v, err)
			}
			return
		}
	}
	t.Fatal("popup not found", tabs)
}
