//go:build !darwin

package host

import "context"

func openNativeDesktopVideo(context.Context, desktopVideoProfile) (desktopNativeVideo, error) {
	return desktopNativeVideo{}, errDesktopVideoUnavailable
}
