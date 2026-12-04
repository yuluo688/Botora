package browser

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestBrowserProcessGateAndIdleTrim(t *testing.T) {
	rejected := errors.New("simulated resource pressure")
	m := NewWithConfig(t.Context(), "unused-browser.exe", "", time.Minute, ManagerConfig{
		AcquireProcess: func(context.Context) (func(), error) { return nil, rejected },
	})
	if _, err := m.Version(); !errors.Is(err, rejected) {
		t.Fatalf("Chromium launch did not propagate admission error: %v", err)
	}
	var closed int
	m.stop = func() error { closed++; return nil }
	m.uses = 1
	if m.TrimIdle() || closed != 0 {
		t.Fatal("resource pressure stopped an active Chromium process")
	}
	m.uses = 0
	if !m.TrimIdle() || m.TrimIdle() || closed != 1 {
		t.Fatal("resource pressure did not stop exactly one idle Chromium process")
	}
}
