//go:build !windows

package platform

import (
	"path/filepath"

	"golang.org/x/sys/unix"
)

// FreeDiskBytes returns available bytes for unprivileged users at path.
func FreeDiskBytes(path string) (uint64, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return 0, err
	}
	var st unix.Statfs_t
	if err := unix.Statfs(abs, &st); err != nil {
		return 0, err
	}
	return st.Bavail * uint64(st.Bsize), nil
}
