//go:build !linux

package host

import "context"

func openDesktopVideoInputForCast(ctx, _ context.Context, profile desktopVideoProfile) (desktopVideoInput, error) {
	return openDesktopVideoInput(ctx, profile)
}

func preferDesktopJPEGInput() bool { return false }

func openDesktopJPEGControl(context.Context) (desktopVideoInput, error) {
	return desktopVideoInput{}, nil
}
