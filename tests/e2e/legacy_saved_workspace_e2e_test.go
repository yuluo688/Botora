package e2e_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"botora/internal/browser"
	"botora/internal/store"
	"botora/internal/tasks"
	"github.com/chromedp/chromedp"
)

func TestLegacySavedWorkspaceUsesBotBrowser(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("requires Chromium")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	const host = "example.org"
	const firstURL = "https://" + host + "/reports/latest"
	const secondURL = "https://" + host + "/reports/today"
	var redirect atomic.Bool
	site, _ := scopedHTTPSFixture(t, host, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if redirect.Load() && r.URL.Path == "/reports/latest" && r.URL.RawQuery == "" {
			http.Redirect(w, r, "/reports/latest?changed=1", http.StatusFound)
			return
		}
		fmt.Fprint(w, "<title>Saved report</title><p>Saved report fixture</p>")
	}))
	proxy := isolatedHTTPSGateway(t, host, site)
	exe := os.Getenv("BOTORA_BROWSER_EXECUTABLE")
	manager := browser.NewWithConfig(ctx, exe, "", time.Second, browser.ManagerConfig{
		Allocator: []chromedp.ExecAllocatorOption{testChromiumCertificate(site), chromedp.Flag("proxy-server", proxy)},
		WebGateway: func(string) (string, func(), error) {
			t.Error("legacy review attempted anonymous public browsing")
			return "", nil, errors.New("unexpected anonymous browser")
		},
	})
	defer manager.Close()
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	profiles, err := browser.NewDirectWorkspaceProfiles(ctx, dir, exe, proxy, manager)
	if err != nil {
		t.Fatal(err)
	}
	defer profiles.Close()
	const owner = "saved-page-reviewer"
	if err := db.AddSession(owner, "csrf", time.Now().Add(time.Minute).Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SubmitMessage("b1", "saved-fixture", firstURL, false, firstURL); err != nil {
		t.Fatal(err)
	}
	job, err := db.Claim(ctx, "b1")
	if err != nil {
		t.Fatal(err)
	}
	first := store.BrowserPage{ID: store.ID(), Title: "Latest", URL: firstURL}
	second := store.BrowserPage{ID: store.ID(), Title: "Today", URL: secondURL}
	checkpoint := store.BrowserWorkspace{Pages: []store.BrowserPage{first, second}, Selected: first.ID}
	if _, err = db.CompleteBrowse(job.ID, job.Version, "已打开", firstURL, &checkpoint); err != nil {
		t.Fatal(err)
	}
	saved, err := db.BrowserWorkspace("b1")
	if err != nil {
		t.Fatal(err)
	}
	svc := tasks.New(ctx, db, manager, tasks.Options{WorkspaceProfiles: profiles, Grace: time.Minute})
	defer svc.Close()
	token, err := svc.TakeoverSavedWorkspace(ctx, "b1", saved.Revision, owner)
	if err != nil {
		t.Fatal(err)
	}
	work, err := svc.Workspace("b1", owner)
	if err != nil || !work.Release || len(work.Pages) != 2 || work.Pages[0].URL != firstURL ||
		work.Pages[1].URL != secondURL || !work.Pages[0].SharedBrowser || work.Selected != work.Pages[0].ID {
		t.Fatalf("expected existing saved pages in the shared workspace: %+v %v", work, err)
	}
	control, err := svc.ConnectSavedWorkspace(ctx, "b1", saved.Revision, owner, token)
	if err != nil {
		t.Fatal(err)
	}
	if err = svc.SelectControlPage(control, 1, work.Pages[1].ID); err != nil {
		t.Fatal(err)
	}
	if err = svc.ReleaseSavedWorkspace(ctx, "b1", saved.Revision, owner); err != nil {
		t.Fatal(err)
	}
	updated, err := db.BrowserWorkspace("b1")
	if err != nil || updated.Revision != saved.Revision || updated.Selected != second.ID {
		t.Fatalf("saved selection or revision changed unexpectedly: %+v %v", updated, err)
	}
	redirect.Store(true)
	token, err = svc.TakeoverSavedWorkspace(ctx, "b1", saved.Revision, owner)
	if token != "" || !errors.Is(err, tasks.ErrWorkspaceUnavailable) || svc.Usage().BrowserSessions != 0 {
		t.Fatalf("inexact page must fail without a token or reservation: %q, %v, %+v", token, err, svc.Usage())
	}
}
