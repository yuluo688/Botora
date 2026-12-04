//go:build !windows

package platform

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
)

// OpenBrowser opens a URL in the system's default browser.
func OpenBrowser(ctx context.Context, url string) error {
	switch runtime.GOOS {
	case "darwin":
		return exec.CommandContext(ctx, "/usr/bin/open", url).Run()
	case "linux":
		return exec.CommandContext(ctx, "xdg-open", url).Run()
	default:
		return fmt.Errorf("当前系统 %s 不支持自动打开浏览器", runtime.GOOS)
	}
}

// DesktopBrowserSupported reports whether this host appears to have a desktop
// GUI session capable of opening a browser locally.
func DesktopBrowserSupported() bool {
	switch runtime.GOOS {
	case "darwin":
		return true
	case "linux":
		return strings.TrimSpace(os.Getenv("DISPLAY")) != "" || strings.TrimSpace(os.Getenv("WAYLAND_DISPLAY")) != ""
	default:
		return false
	}
}
