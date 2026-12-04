package platform

import "golang.org/x/sys/unix"

// SystemMemoryBytes returns total physical RAM on macOS, or 0 if unavailable.
func SystemMemoryBytes() uint64 {
	total, _ := unix.SysctlUint64("hw.memsize")
	return total
}
