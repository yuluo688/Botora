//go:build !windows

package browser

func nativeWorkspaceAvailable() bool        { return false }
func prepareNativeWindows(_ int) error      { return nil }
func nativeForegroundRestorer() func(int)   { return func(int) {} }
func registerNativeForeground(_ int) func() { return func() {} }
