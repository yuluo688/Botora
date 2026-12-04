package platform

import (
	"context"

	"golang.org/x/sys/windows"
)

// OpenBrowser opens a URL in the system's default browser.
func OpenBrowser(ctx context.Context, url string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	address, err := windows.UTF16PtrFromString(url)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, windows.StringToUTF16Ptr("open"), address, nil, nil, windows.SW_SHOWNORMAL)
}

// DesktopBrowserSupported reports whether this host can launch a desktop browser directly.
func DesktopBrowserSupported() bool {
	return true
}
