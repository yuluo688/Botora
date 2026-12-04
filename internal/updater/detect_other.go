//go:build !windows

package updater

import "botora/internal/platform"

func isWindowsInstalledDir(string) bool { return false }

// FreeDiskBytes returns available bytes for unprivileged users at path.
func FreeDiskBytes(path string) (uint64, error) {
	return platform.FreeDiskBytes(path)
}
