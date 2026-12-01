//go:build windows

package updater

import (
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

const windowsUninstallSubkey = `Software\Microsoft\Windows\CurrentVersion\Uninstall\Botora_is1`

func isWindowsInstalledDir(execDir string) bool {
	if execDir == "" {
		return false
	}
	k, err := registry.OpenKey(registry.CURRENT_USER, windowsUninstallSubkey, registry.QUERY_VALUE|registry.WOW64_64KEY)
	if err != nil {
		return false
	}
	defer k.Close()
	loc, _, err := k.GetStringValue("InstallLocation")
	if err != nil || strings.TrimSpace(loc) == "" {
		return false
	}
	a := strings.TrimRight(filepath.Clean(loc), `\/`)
	b := strings.TrimRight(filepath.Clean(execDir), `\/`)
	return strings.EqualFold(a, b)
}

// FreeDiskBytes returns available bytes for the current user at path.
func FreeDiskBytes(path string) (uint64, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return 0, err
	}
	p, err := windows.UTF16PtrFromString(abs)
	if err != nil {
		return 0, err
	}
	var freeBytes, totalBytes, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(p, &freeBytes, &totalBytes, &totalFree); err != nil {
		return 0, err
	}
	return freeBytes, nil
}
