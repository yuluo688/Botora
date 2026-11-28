package browser

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"botora/internal/teststore"
	"github.com/chromedp/chromedp"
)

func TestWorkspaceProfilesPersistAndAreIsolated(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("requires local Chromium")
	}
	dir := t.TempDir()
	db, err := teststore.OpenWithBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.CreateBot("other", "other", ""); err != nil {
		t.Fatal(err)
	}
	site := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" {
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "private", Path: "/", Secure: true, HttpOnly: true, Expires: time.Now().Add(time.Hour)})
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		state := "signed out"
		if _, err := r.Cookie("session"); err == nil {
			state = "signed in"
		}
		fmt.Fprintf(w, `<title>Fixture</title><main><p>%s</p><a href="/login" target="_blank">Log in</a><input placeholder="message"><button>Submit</button></main>`, state)
	}))
	defer site.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Host != "example.org:443" {
			http.Error(w, "denied", http.StatusForbidden)
			return
		}
		remote, err := net.DialTimeout("tcp", site.Listener.Addr().String(), time.Second)
		if err != nil {
			return
		}
		defer remote.Close()
		local, wire, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer local.Close()
		_, _ = wire.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n")
		if wire.Flush() != nil {
			return
		}
		done := make(chan struct{})
		go func() { _, _ = io.Copy(remote, wire.Reader); _ = remote.Close(); close(done) }()
		_, _ = io.Copy(local, remote)
		_ = local.Close()
		<-done
	}))
	defer proxy.Close()
	manager := NewWithConfig(t.Context(), os.Getenv("BOTORA_BROWSER_EXECUTABLE"), "", time.Second, ManagerConfig{Allocator: []chromedp.ExecAllocatorOption{chromedp.Flag("ignore-certificate-errors", true)}})
	defer manager.Close()
	profiles, err := NewWorkspaceProfiles(t.Context(), dir, os.Getenv("BOTORA_BROWSER_EXECUTABLE"), proxy.URL, manager)
	if err != nil {
		t.Fatal(err)
	}
	defer profiles.Close()
	first, err := profiles.OpenWorkspace(t.Context(), "b1", "https://example.org/")
	if err != nil {
		t.Fatal(err)
	}
	view, err := first.ObserveWorkspace(t.Context())
	if err != nil || !strings.Contains(view.Text, "signed out") {
		t.Fatalf("initial page: %+v %v", view, err)
	}
	if _, err := profiles.OpenWorkspace(t.Context(), "b1", "https://example.org/"); err == nil {
		t.Fatal("same Bot profile was opened twice")
	}
	var login WorkspaceElement
	for _, e := range view.Elements {
		if e.Label == "Log in" {
			login = e
		}
	}
	if login.X == 0 {
		t.Fatal("login control missing")
	}
	if err := first.ClickWorkspace(t.Context(), login.X, login.Y); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
login:
	for {
		// The fixture intentionally opens login in a popup. Its original
		// parent is a static signed-out document; follow the actual login tab.
		tabs, err := first.WorkspaceTabs(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		for _, tab := range tabs {
			view, err = tab.Page.ObserveWorkspace(t.Context())
			if err == nil && strings.Contains(view.Text, "signed in") {
				first.Page = tab.Page
				break login
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("click did not log in: %+v %v", view, err)
		}
		time.Sleep(30 * time.Millisecond)
	}
	if err := first.run(t.Context(), 5*time.Second, chromedp.Evaluate[chromedp.Void](`localStorage.setItem('botora-persistence-test', 'saved')`)); err != nil {
		t.Fatal(err)
	}
	if result, err := first.EvaluateWorkspace(t.Context(), `new Promise((resolve,reject)=>{
	 const r=indexedDB.open('botora-persistence',1);r.onupgradeneeded=()=>r.result.createObjectStore('values');r.onerror=()=>reject(r.error);
	 r.onsuccess=()=>{const db=r.result,tx=db.transaction('values','readwrite');tx.objectStore('values').put('saved','test');tx.oncomplete=()=>{db.close();resolve(true)};tx.onerror=()=>reject(tx.error)}
	})`); err != nil || result != true {
		t.Fatal("IndexedDB write failed", result, err)
	}
	if err := first.Finish(); err != nil {
		t.Fatal(err)
	}
	// Simulate rebuilding the workspace profile manager after a service restart.
	// Only the on-disk Chromium profile, not an in-memory browser, can survive.
	profiles.Close()
	profiles, err = NewWorkspaceProfiles(t.Context(), dir, os.Getenv("BOTORA_BROWSER_EXECUTABLE"), proxy.URL, manager)
	if err != nil {
		t.Fatal(err)
	}
	defer profiles.Close()
	second, err := profiles.OpenWorkspace(t.Context(), "b1", "https://example.org/")
	if err != nil {
		t.Fatal(err)
	}
	view, err = second.ObserveWorkspace(t.Context())
	if err != nil || !strings.Contains(view.Text, "signed in") {
		t.Fatalf("persisted page: %+v %v", view, err)
	}
	if stored, err := pageRun(t.Context(), second.Page, 5*time.Second, chromedp.Evaluate[string](`localStorage.getItem('botora-persistence-test')`)); err != nil || stored != "saved" {
		t.Fatalf("local storage not persisted: %q %v", stored, err)
	}
	if result, err := second.EvaluateWorkspace(t.Context(), `new Promise((resolve,reject)=>{
	 const r=indexedDB.open('botora-persistence',1);r.onerror=()=>reject(r.error);
	 r.onsuccess=()=>{const db=r.result,q=db.transaction('values').objectStore('values').get('test');q.onsuccess=()=>{db.close();resolve(q.result)};q.onerror=()=>reject(q.error)}
	})`); err != nil || result != "saved" {
		t.Fatal("IndexedDB did not survive browser restart", result, err)
	}
	second.Close()
	other, err := profiles.OpenWorkspace(t.Context(), "b2", "https://example.org/")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	view, err = other.ObserveWorkspace(t.Context())
	if err != nil || !strings.Contains(view.Text, "signed out") {
		t.Fatalf("other bot: %+v %v", view, err)
	}
	if stored, err := pageRun(t.Context(), other.Page, 5*time.Second, chromedp.Evaluate[string](`localStorage.getItem('botora-persistence-test') || ''`)); err != nil || stored != "" {
		t.Fatalf("local storage leaked across bots: %q %v", stored, err)
	}
	if result, err := other.EvaluateWorkspace(t.Context(), `indexedDB.databases().then(dbs=>dbs.some(db=>db.name==='botora-persistence'))`); err != nil || result != false {
		t.Fatal("IndexedDB leaked across bots", result, err)
	}
}
