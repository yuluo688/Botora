//go:build !windows && !linux

package host

import "context"

func openDesktopVideoInput(context.Context, desktopVideoProfile) (desktopVideoInput, error) {
	return desktopVideoInput{}, errDesktopVideoUnavailable
}
