package browser

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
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

func TestBrowserSandboxLaunchFlag(t *testing.T) {
	for _, native := range []bool{false, true} {
		for _, tc := range []struct {
			name     string
			override *bool
			want     bool
		}{
			{name: "default", want: runtime.GOOS == "linux" && os.Geteuid() == 0},
			{name: "enabled", override: new(false)},
			{name: "disabled", override: new(true), want: true},
		} {
			t.Run(fmt.Sprintf("native=%t/%s", native, tc.name), func(t *testing.T) {
				var args []string
				exe := filepath.Join(t.TempDir(), "missing-browser")
				m := NewWithConfig(t.Context(), exe, "", time.Minute, ManagerConfig{
					NativeWorkspace: native,
					NoSandbox:       tc.override,
					Allocator: []chromedp.ExecAllocatorOption{chromedp.ModifyCmdFunc(func(cmd *exec.Cmd) {
						args = cmd.Args
					})},
				})
				defer m.Close()
				_, err := m.Version()
				if err == nil || len(args) == 0 || slices.Contains(args, "--no-sandbox") != tc.want {
					t.Fatalf("unexpected Chromium arguments %v or startup error %v", args, err)
				}
			})
		}
	}
}
