//go:build darwin && !cgo

package host

import (
	"context"
	"errors"
)

func openNativeDesktopVideo(context.Context, desktopVideoProfile) (desktopNativeVideo, error) {
	return desktopNativeVideo{}, errors.New("当前 Botora 构建未启用 macOS 原生桌面视频")
}
