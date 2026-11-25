//go:build !windows && !linux

package host

import "context"

func collectPlatformStatus(_ context.Context, _ *Status) {}
