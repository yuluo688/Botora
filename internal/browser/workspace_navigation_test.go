package browser

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	cdpbrowser "github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/chromedp"
)

func TestWorkspaceBrowserCompatibilityAndNavigationErrors(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("requires Chromium")
	}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/denied" || strings.Contains(r.UserAgent(), "HeadlessChrome/") {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, "/denied?private=not-for-errors", http.StatusFound)
			return
		}
		if r.URL.Path == "/limited" {
			w.WriteHeader(http.StatusTooManyRequests)
			fmt.Fprint(w, `<title>Rate limit</title><main>try later</main>`)
			return
		}
		if r.URL.Path == "/frame-denied" {
			fmt.Fprint(w, `<title>Parent</title><iframe src="/denied"></iframe><main>parent works</main>`)
			return
		}
		fmt.Fprint(w, `<title>compatible browser</title><main>page loaded</main>`)
	}))
	defer site.Close()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "bots", "b1"), 0700); err != nil {
		t.Fatal(err)
	}
	m := New(t.Context(), os.Getenv("BOTORA_BROWSER_EXECUTABLE"), "unused", time.Second)
	defer m.Close()
	profiles, err := NewDirectWorkspaceProfiles(t.Context(), dir, os.Getenv("BOTORA_BROWSER_EXECUTABLE"), "unused", m)
	if err != nil {
		t.Fatal(err)
	}
	defer profiles.Close()
	session, err := profiles.OpenWorkspace(t.Context(), "b1", site.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Finish()
	view, err := session.ObserveWorkspace(t.Context())
	if err != nil || view.HTTPStatus != http.StatusOK || view.Title != "compatible browser" || !strings.Contains(view.Text, "page loaded") {
		t.Fatalf("browser rejected or missing page: %+v %v", view, err)
	}
	version, err := pageRun(t.Context(), session.Page, time.Second, func(c context.Context, _ *chromedp.Target) (cdpbrowser.GetVersionResult, error) {
		return cdp.Call(c, chromedp.FromContext(c).Browser, cdpbrowser.GetVersion, cdp.Empty{})
	})
	if err != nil {
		t.Fatal(err)
	}
	defaultUA := version.UserAgent
	ua, err := session.EvaluateWorkspace(t.Context(), `navigator.userAgent`)
	if err != nil || ua != strings.ReplaceAll(defaultUA, "HeadlessChrome/", "Chrome/") {
		t.Fatalf("actual browser version/platform not retained: %v %v", ua, err)
	}
	webdriver, err := session.EvaluateWorkspace(t.Context(), `navigator.webdriver`)
	// Check the browser's own value for the selected launch mode. No navigator
	// property is injected: headed Chromium with a nonzero CDP port differs
	// from the legacy headless launch.
	if err != nil || webdriver != !session.native {
		t.Fatalf("browser automation indicator changed: %v %v", webdriver, err)
	}
	for _, path := range []string{"/denied?private=not-for-errors", "/redirect"} {
		err := session.WorkspaceNavigate(t.Context(), site.URL+path)
		var failure *WorkspaceNavigationError
		if !errors.As(err, &failure) || failure.Code != "net::ERR_HTTP_RESPONSE_CODE_FAILURE" || failure.HTTPStatus != 403 {
			t.Fatalf("missing actual browser failure for %s: %v", path, err)
		}
		if strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), site.URL) {
			t.Fatalf("private URL leaked: %v", err)
		}
	}
	if err := session.WorkspaceNavigate(t.Context(), site.URL+"/limited"); err != nil {
		t.Fatal(err)
	}
	view, err = session.ObserveWorkspace(t.Context())
	if err != nil || view.HTTPStatus != http.StatusTooManyRequests || !strings.Contains(view.Text, "try later") {
		t.Fatal("rendered error response lost its actual status", view, err)
	}
	if err := session.WorkspaceNavigate(t.Context(), site.URL+"/frame-denied"); err != nil {
		t.Fatal(err)
	}
	view, err = session.ObserveWorkspace(t.Context())
	if err != nil || view.HTTPStatus != http.StatusOK || !strings.Contains(view.Text, "parent works") {
		t.Fatal("subframe response replaced main document status", view, err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	refused := "http://" + listener.Addr().String() + "/?private=not-for-errors"
	listener.Close()
	err = session.WorkspaceNavigate(t.Context(), refused)
	var failure *WorkspaceNavigationError
	if !errors.As(err, &failure) || failure.Code != "net::ERR_CONNECTION_REFUSED" || failure.HTTPStatus != 0 {
		t.Fatalf("connection failure not preserved: %v", err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := session.WorkspaceNavigate(canceled, site.URL); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation lost: %v", err)
	}
	if err := session.WorkspaceNavigate(t.Context(), site.URL); err != nil {
		t.Fatalf("navigation did not recover after error: %v", err)
	}
}

func TestWorkspaceNetworkErrorDoesNotExposeArbitraryText(t *testing.T) {
	for _, input := range []string{"net::ERR_NAME_NOT_RESOLVED", "net::ERR_CONNECTION_REFUSED", "net::ERR_HTTP_RESPONSE_CODE_FAILURE"} {
		if got := workspaceNetworkCode(input); got != input {
			t.Fatalf("lost network error code: %q", got)
		}
	}
	for _, input := range []string{"net::ERR_BAD https://example.org/?password=private", "net::ERR_", "net::ERR_BAD\nsecret", "https://example.org/private"} {
		if got := workspaceNetworkCode(input); got != "unknown_network_error" {
			t.Fatalf("untrusted error exposed: %q", got)
		}
	}
}

func TestTransientWorkspaceNavErrorClassification(t *testing.T) {
	for _, code := range []string{
		"net::ERR_CONNECTION_CLOSED",
		"net::ERR_CONNECTION_RESET",
		"net::ERR_EMPTY_RESPONSE",
		"net::ERR_HTTP2_PROTOCOL_ERROR",
		"net::ERR_TIMED_OUT",
	} {
		if !isTransientWorkspaceNavError(code) {
			t.Fatalf("expected transient error %q to be retried", code)
		}
		retry, usedDeadline := shouldRetryWorkspaceNav(t.Context(), &WorkspaceNavigationError{Code: code}, 0)
		if !retry || usedDeadline {
			t.Fatalf("expected %q to retry without deadline flag, got retry=%v usedDeadline=%v", code, retry, usedDeadline)
		}
	}
	for _, code := range []string{"net::ERR_CONNECTION_REFUSED", "net::ERR_HTTP_RESPONSE_CODE_FAILURE", "net::ERR_NAME_NOT_RESOLVED", "net::ERR_ABORTED"} {
		if isTransientWorkspaceNavError(code) {
			t.Fatalf("expected permanent error %q not to be retried", code)
		}
		if retry, _ := shouldRetryWorkspaceNav(t.Context(), &WorkspaceNavigationError{Code: code}, 0); retry {
			t.Fatalf("expected %q not to retry", code)
		}
	}
	if retry, usedDeadline := shouldRetryWorkspaceNav(t.Context(), context.DeadlineExceeded, 0); !retry || !usedDeadline {
		t.Fatalf("expected first inner deadline exceeded to retry once, got retry=%v usedDeadline=%v", retry, usedDeadline)
	}
	if retry, _ := shouldRetryWorkspaceNav(t.Context(), context.DeadlineExceeded, 1); retry {
		t.Fatal("expected second deadline exceeded not to retry again")
	}
	expired, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	if retry, _ := shouldRetryWorkspaceNav(expired, context.DeadlineExceeded, 0); retry {
		t.Fatal("expected expired caller context not to retry")
	}
}

func TestWorkspaceNavigateRetriesTransientConnectionDrop(t *testing.T) {
	if os.Getenv("BOTORA_E2E") != "1" {
		t.Skip("requires Chromium")
	}
	var hits atomic.Int32
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hits.Add(1) == 1 {
			if conn, _, err := http.NewResponseController(w).Hijack(); err == nil {
				_ = conn.Close()
				return
			}
		}
		fmt.Fprint(w, `<title>Recovered</title><main>retry succeeded</main>`)
	}))
	defer site.Close()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "bots", "b1"), 0700); err != nil {
		t.Fatal(err)
	}
	m := New(t.Context(), os.Getenv("BOTORA_BROWSER_EXECUTABLE"), "unused", time.Second)
	defer m.Close()
	profiles, err := NewDirectWorkspaceProfiles(t.Context(), dir, os.Getenv("BOTORA_BROWSER_EXECUTABLE"), "unused", m)
	if err != nil {
		t.Fatal(err)
	}
	defer profiles.Close()
	session, err := profiles.OpenWorkspace(t.Context(), "b1", site.URL)
	if err != nil {
		t.Fatalf("expected OpenWorkspace to recover from transient connection drop: %v (hits=%d)", err, hits.Load())
	}
	defer session.Finish()
	view, err := session.ObserveWorkspace(t.Context())
	if err != nil || view.Title != "Recovered" || !strings.Contains(view.Text, "retry succeeded") {
		t.Fatalf("unexpected page after retry: %+v %v (hits=%d)", view, err, hits.Load())
	}
	if hits.Load() < 2 {
		t.Fatalf("expected at least 2 hits (drop + retry), got %d", hits.Load())
	}
}
