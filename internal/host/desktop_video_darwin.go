//go:build cgo

package host

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework Foundation -framework ApplicationServices -framework CoreMedia -framework CoreVideo -framework VideoToolbox
#include "desktop_video_darwin.h"
*/
import "C"

import (
	"context"
	"errors"
	"image"
	"io"
	"sync"
	"time"
	"unsafe"
)

type darwinDesktopVideoReader struct {
	mu     sync.RWMutex
	once   sync.Once
	handle unsafe.Pointer

	readMu sync.Mutex
	unit   []byte
}

var errDarwinDesktopStreamStart = errors.New("无法启动 macOS ScreenCaptureKit 桌面采集")

func desktopVideoDarwinError(status C.int) error {
	switch status {
	case C.BOTORA_MACOS_UNAVAILABLE:
		return errors.New("当前 macOS 版本无法使用 ScreenCaptureKit")
	case C.BOTORA_MACOS_NO_DISPLAY:
		return errors.New("当前 macOS 会话没有可用的主显示器")
	case C.BOTORA_MACOS_SCREEN_PERMISSION:
		return errors.New("请在 macOS 系统设置中为 Botora 授予屏幕录制权限")
	case C.BOTORA_MACOS_ENCODER_ERROR:
		return errors.New("macOS VideoToolbox 无法编码桌面画面")
	case C.BOTORA_MACOS_STREAM_START_ERROR:
		return errDarwinDesktopStreamStart
	default:
		return errors.New("无法读取 macOS ScreenCaptureKit 桌面画面")
	}
}

func openNativeDesktopVideo(ctx context.Context, profile desktopVideoProfile) (desktopNativeVideo, error) {
	video, err := openDarwinDesktopVideo(ctx, profile, 0)
	if !errors.Is(err, errDarwinDesktopStreamStart) {
		return video, err
	}
	return openDarwinDesktopVideo(ctx, profile, 1)
}

func openDarwinDesktopVideo(ctx context.Context, profile desktopVideoProfile, bgra C.int) (desktopNativeVideo, error) {
	if err := ctx.Err(); err != nil {
		return desktopNativeVideo{}, err
	}
	if profile.Width < 2 || profile.Height < 2 || profile.FPS < 1 || profile.Bitrate < 1 {
		return desktopNativeVideo{}, errors.New("桌面编码参数无效")
	}

	var bounds C.botora_macos_rect
	var status C.int
	handle := C.botora_macos_open_video(C.int(profile.Width), C.int(profile.Height), C.int(profile.FPS), C.int(profile.Bitrate), bgra, &bounds, &status)
	if handle == nil {
		return desktopNativeVideo{}, desktopVideoDarwinError(status)
	}

	reader := &darwinDesktopVideoReader{handle: handle}
	unwatch := context.AfterFunc(ctx, func() { _ = reader.Close() })
	closeVideo := func() {
		unwatch()
		_ = reader.Close()
	}
	startCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	for startCtx.Err() == nil {
		status = reader.waitForFrame()
		if status == C.BOTORA_MACOS_READY {
			x, y := int(bounds.x), int(bounds.y)
			encoder := reader.encoder()
			if bgra != 0 {
				encoder += "（BGRA 采集）"
			}
			return desktopNativeVideo{
				Reader:          reader,
				Close:           closeVideo,
				RequestKeyframe: reader.requestKeyframe,
				SetBitrate:      reader.setBitrate,
				Bounds:          image.Rect(x, y, x+int(bounds.width), y+int(bounds.height)),
				Encoder:         encoder,
			}, nil
		}
		if status != C.BOTORA_MACOS_PENDING {
			break
		}
	}
	closeVideo()
	if err := startCtx.Err(); err != nil {
		return desktopNativeVideo{}, err
	}
	return desktopNativeVideo{}, desktopVideoDarwinError(status)
}

func (r *darwinDesktopVideoReader) waitForFrame() C.int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.handle == nil {
		return C.BOTORA_MACOS_CLOSED
	}
	return C.botora_macos_wait_video(r.handle, 100)
}

func (r *darwinDesktopVideoReader) Read(buffer []byte) (int, error) {
	if len(buffer) == 0 {
		return 0, nil
	}
	r.readMu.Lock()
	defer r.readMu.Unlock()
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.read(buffer)
}

func (r *darwinDesktopVideoReader) ReadAccessUnit() ([]byte, error) {
	r.readMu.Lock()
	defer r.readMu.Unlock()
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.handle == nil {
		return nil, io.EOF
	}
	length := C.botora_macos_reserve_video_unit(r.handle)
	if length < 0 {
		return nil, desktopVideoDarwinError(length)
	}
	if length == 0 {
		return nil, io.EOF
	}
	if cap(r.unit) < int(length) {
		r.unit = make([]byte, int(length), max(int(length), min(cap(r.unit)*2, 8<<20)))
	}
	r.unit = r.unit[:int(length)]
	if _, err := r.read(r.unit); err != nil {
		return nil, err
	}
	return r.unit, nil
}

func (r *darwinDesktopVideoReader) read(buffer []byte) (int, error) {
	if r.handle == nil {
		return 0, io.EOF
	}
	read := C.botora_macos_read_video(r.handle, (*C.uint8_t)(unsafe.Pointer(&buffer[0])), C.size_t(len(buffer)))
	if read < 0 {
		return 0, desktopVideoDarwinError(read)
	}
	if read == 0 {
		return 0, io.EOF
	}
	return int(read), nil
}

func (r *darwinDesktopVideoReader) Close() error {
	r.once.Do(func() {
		r.mu.RLock()
		// Wake any blocking readers before obtaining the exclusive lock.
		C.botora_macos_stop_video(r.handle)
		r.mu.RUnlock()
		r.mu.Lock()
		C.botora_macos_release_video(r.handle)
		r.handle = nil
		r.mu.Unlock()
	})
	return nil
}

func (r *darwinDesktopVideoReader) requestKeyframe() {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.handle != nil {
		C.botora_macos_keyframe(r.handle)
	}
}

func (r *darwinDesktopVideoReader) setBitrate(bitrate int) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return bitrate > 0 && r.handle != nil && C.botora_macos_set_bitrate(r.handle, C.int(bitrate)) != 0
}

func (r *darwinDesktopVideoReader) encoder() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.handle == nil {
		return "VideoToolbox"
	}
	if C.botora_macos_hardware_encoder(r.handle) != 0 {
		return "VideoToolbox 硬件"
	}
	return "VideoToolbox 软件"
}
