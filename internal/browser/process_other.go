//go:build !windows

package browser

func ownBrowserProcess(_ int) (func(), error) { return func() {}, nil }
