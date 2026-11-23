package tasks

import (
	"sync/atomic"
	"testing"
	"time"

	"bothub/internal/browser"
	"bothub/internal/store"
)

func TestWorkspaceIdleTTLDefaultAndPreservedOnApplySettings(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	svc := New(t.Context(), db, nil, Options{})
	defer svc.Close()
	if got := svc.workspaceIdleTTL(); got != 30*time.Minute {
		t.Fatalf("default workspaceIdleTTL = %v, want 30m", got)
	}

	custom := New(t.Context(), db, nil, Options{WorkspaceIdleTTL: 5 * time.Minute})
	defer custom.Close()
	if err := custom.ApplySettings(Options{}, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if got := custom.workspaceIdleTTL(); got != 5*time.Minute {
		t.Fatalf("ApplySettings reset WorkspaceIdleTTL to %v, want 5m", got)
	}
}

func TestIdleWorkspaceEvictedAfterTTLAndCancelledOnResume(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	svc := New(t.Context(), db, nil, Options{WorkspaceIdleTTL: 60 * time.Millisecond})
	defer svc.Close()

	var finished atomic.Bool
	svc.incBrowser()
	svc.mu.Lock()
	svc.retainIdleWorkspaceLocked("b1", &browser.ProfileSession{
		Finish: func() error {
			finished.Store(true)
			return nil
		},
	})
	svc.mu.Unlock()

	if u := svc.Usage(); u.BrowserLimit != 0 || u.BrowserSessions != 1 {
		t.Fatalf("unexpected usage before eviction: %+v", u)
	}

	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if finished.Load() && svc.Usage().BrowserSessions == 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !finished.Load() || svc.Usage().BrowserSessions != 0 {
		t.Fatalf("idle workspace was not evicted after TTL: finished=%v usage=%+v", finished.Load(), svc.Usage())
	}

	// Resuming (takeIdleWorkspaceLocked) must stop the old eviction timer.
	var secondFinished atomic.Bool
	svc.incBrowser()
	svc.mu.Lock()
	svc.retainIdleWorkspaceLocked("b1", &browser.ProfileSession{
		Finish: func() error {
			secondFinished.Store(true)
			return nil
		},
	})
	resumed := svc.takeIdleWorkspaceLocked("b1")
	svc.mu.Unlock()
	if resumed == nil {
		t.Fatal("expected retained session")
	}
	time.Sleep(120 * time.Millisecond)
	if secondFinished.Load() {
		t.Fatal("timer evicted a resumed workspace session")
	}
	resumed.Close()
	svc.decBrowser()
}
