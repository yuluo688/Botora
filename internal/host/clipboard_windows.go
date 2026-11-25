//go:build windows

package host

import (
	"context"
	"errors"
	"runtime"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procOpenClipboard              = user32.NewProc("OpenClipboard")
	procCloseClipboard             = user32.NewProc("CloseClipboard")
	procEmptyClipboard             = user32.NewProc("EmptyClipboard")
	procGetClipboardData           = user32.NewProc("GetClipboardData")
	procSetClipboardData           = user32.NewProc("SetClipboardData")
	procIsClipboardFormatAvailable = user32.NewProc("IsClipboardFormatAvailable")
	procGlobalAlloc                = kernel32.NewProc("GlobalAlloc")
	procGlobalFree                 = kernel32.NewProc("GlobalFree")
	procGlobalLock                 = kernel32.NewProc("GlobalLock")
	procGlobalUnlock               = kernel32.NewProc("GlobalUnlock")
	procGlobalSize                 = kernel32.NewProc("GlobalSize")
	procRtlMoveMemory              = kernel32.NewProc("RtlMoveMemory")
)

const (
	cfUnicodeText = 13
	gmemMoveable  = 0x0002
)

func getClipboardPlatform(_ context.Context) (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	if avail, _, _ := procIsClipboardFormatAvailable.Call(cfUnicodeText); avail == 0 {
		return "", nil
	}
	if r1, _, err := procOpenClipboard.Call(0); r1 == 0 {
		if err != nil && !errors.Is(err, windows.ERROR_SUCCESS) {
			return "", err
		}
		return "", errors.New("无法打开系统剪贴板")
	}
	defer procCloseClipboard.Call()

	h, _, _ := procGetClipboardData.Call(cfUnicodeText)
	if h == 0 {
		return "", nil
	}
	ptr, _, _ := procGlobalLock.Call(h)
	if ptr == 0 {
		return "", errors.New("无法读取剪贴板内存")
	}
	defer procGlobalUnlock.Call(h)

	sizeBytes, _, _ := procGlobalSize.Call(h)
	maxUnits := int(sizeBytes / 2)
	if maxUnits <= 0 {
		return "", nil
	}
	if maxUnits > maxClipboardBytes {
		maxUnits = maxClipboardBytes
	}
	u16 := make([]uint16, maxUnits)
	_, _, _ = procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&u16[0])), ptr, uintptr(maxUnits*2))
	text := windows.UTF16ToString(u16)
	if len(text) > maxClipboardBytes {
		text = clipUTF8String(text, maxClipboardBytes)
	}
	return text, nil
}

func setClipboardPlatform(_ context.Context, text string) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	u16 := utf16.Encode([]rune(text))
	u16 = append(u16, 0)
	byteLen := len(u16) * 2

	hMem, _, _ := procGlobalAlloc.Call(gmemMoveable, uintptr(byteLen))
	if hMem == 0 {
		return errors.New("无法分配剪贴板内存")
	}
	ptr, _, _ := procGlobalLock.Call(hMem)
	if ptr == 0 {
		_, _, _ = procGlobalFree.Call(hMem)
		return errors.New("无法锁定剪贴板内存")
	}
	_, _, _ = procRtlMoveMemory.Call(ptr, uintptr(unsafe.Pointer(&u16[0])), uintptr(byteLen))
	_, _, _ = procGlobalUnlock.Call(hMem)

	if r1, _, err := procOpenClipboard.Call(0); r1 == 0 {
		_, _, _ = procGlobalFree.Call(hMem)
		if err != nil && !errors.Is(err, windows.ERROR_SUCCESS) {
			return err
		}
		return errors.New("无法打开系统剪贴板")
	}
	defer procCloseClipboard.Call()

	_, _, _ = procEmptyClipboard.Call()
	r1, _, err := procSetClipboardData.Call(cfUnicodeText, hMem)
	if r1 == 0 {
		_, _, _ = procGlobalFree.Call(hMem)
		if err != nil && !errors.Is(err, windows.ERROR_SUCCESS) {
			return err
		}
		return errors.New("写入系统剪贴板失败")
	}
	// Once SetClipboardData succeeds, Windows owns hMem; do not free it.
	return nil
}
