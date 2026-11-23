//go:build !linux && !windows

package platform

// SystemMemoryBytes returns 0 when host RAM probing is not implemented for the OS.
func SystemMemoryBytes() uint64 { return 0 }
