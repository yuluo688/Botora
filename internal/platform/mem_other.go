//go:build !linux && !windows && !darwin

package platform

// SystemMemoryBytes returns 0 when host RAM probing is not implemented for the OS.
func SystemMemoryBytes() uint64 { return 0 }
