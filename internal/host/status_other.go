//go:build !windows && !linux && !darwin

package host

import "context"

func collectPlatformStatus(_ context.Context, _ *Status) {}
