//go:build !windows

package launcher

func AutoStart(string) func(bool) error { return nil }
