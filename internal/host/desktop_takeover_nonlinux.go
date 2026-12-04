//go:build !linux

package host

import "context"

func checkDesktopTakeoverPlatform(ctx context.Context) error {
	info, err := GetScreenInfo(ctx)
	if err != nil {
		return err
	}
	if len(info.Displays) == 0 {
		return errDesktopVideoUnavailable
	}
	return nil
}
