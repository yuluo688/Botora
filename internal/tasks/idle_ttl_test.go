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

func TestIdleWorkspaceLRUReclamationAndPreOpenEviction(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	svc := New(t.Context(), db, nil, Options{WorkspaceIdleTTL: time.Minute})
	defer svc.Close()
	if got := svc.workspaceIdleMax(); got != 1 {
		t.Fatalf("default workspaceIdleMax = %d, want 1", got)
	}

	custom := New(t.Context(), db, nil, Options{WorkspaceIdleMax: 2})
	defer custom.Close()
	if err := custom.ApplySettings(Options{}, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if got := custom.workspaceIdleMax(); got != 2 {
		t.Fatalf("ApplySettings reset WorkspaceIdleMax to %d, want 2", got)
	}

	var b1Closed, b2Closed, b3Closed atomic.Bool
	svc.incBrowser()
	svc.mu.Lock()
	svc.retainIdleWorkspaceLocked("b1", &browser.ProfileSession{
		Finish: func() error { b1Closed.Store(true); return nil },
	})
	svc.mu.Unlock()
	svc.reclaimIdleWorkspaces("", svc.workspaceIdleMax())
	if b1Closed.Load() || svc.Usage().BrowserSessions != 1 {
		t.Fatalf("first idle browser evicted prematurely: closed=%v usage=%+v", b1Closed.Load(), svc.Usage())
	}

	// Retaining a second bot's idle browser evicts the oldest idle one (b1).
	svc.incBrowser()
	svc.mu.Lock()
	svc.retainIdleWorkspaceLocked("b2", &browser.ProfileSession{
		Finish: func() error { b2Closed.Store(true); return nil },
	})
	svc.mu.Unlock()
	svc.reclaimIdleWorkspaces("", svc.workspaceIdleMax())
	if !b1Closed.Load() || b2Closed.Load() || svc.Usage().BrowserSessions != 1 {
		t.Fatalf("LRU eviction failed: b1=%v b2=%v usage=%+v", b1Closed.Load(), b2Closed.Load(), svc.Usage())
	}

	// Before opening a browser for b3, idle b2 is reclaimed so peak memory stays bounded.
	svc.reclaimIdleWorkspaces("b3", max(0, svc.workspaceIdleMax()-1))
	if !b2Closed.Load() || svc.Usage().BrowserSessions != 0 {
		t.Fatalf("pre-open eviction did not reclaim b2: b2=%v usage=%+v", b2Closed.Load(), svc.Usage())
	}

	// When WorkspaceIdleMax is negative (0 retained), closing immediately evicts b3 too.
	noIdle := New(t.Context(), db, nil, Options{WorkspaceIdleMax: -1})
	defer noIdle.Close()
	noIdle.incBrowser()
	noIdle.mu.Lock()
	noIdle.retainIdleWorkspaceLocked("b3", &browser.ProfileSession{
		Finish: func() error { b3Closed.Store(true); return nil },
	})
	noIdle.mu.Unlock()
	noIdle.reclaimIdleWorkspaces("", noIdle.workspaceIdleMax())
	if !b3Closed.Load() || noIdle.Usage().BrowserSessions != 0 {
		t.Fatalf("zero-idle policy kept session: b3=%v usage=%+v", b3Closed.Load(), noIdle.Usage())
	}
}
