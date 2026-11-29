//go:build windows

package host

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	procEnumWindows              = user32.NewProc("EnumWindows")
	procIsWindow                 = user32.NewProc("IsWindow")
	procIsWindowVisible          = user32.NewProc("IsWindowVisible")
	procIsIconic                 = user32.NewProc("IsIconic")
	procIsZoomed                 = user32.NewProc("IsZoomed")
	procGetForegroundWindow      = user32.NewProc("GetForegroundWindow")
	procGetWindowTextLengthW     = user32.NewProc("GetWindowTextLengthW")
	procGetWindowTextW           = user32.NewProc("GetWindowTextW")
	procGetClassNameW            = user32.NewProc("GetClassNameW")
	procGetWindowRect            = user32.NewProc("GetWindowRect")
	procGetWindowLongW           = user32.NewProc("GetWindowLongW")
	procGetWindowThreadProcessId = user32.NewProc("GetWindowThreadProcessId")
	procShowWindow               = user32.NewProc("ShowWindow")
	procSetForegroundWindow      = user32.NewProc("SetForegroundWindow")
	procBringWindowToTop         = user32.NewProc("BringWindowToTop")
	procSetActiveWindow          = user32.NewProc("SetActiveWindow")
	procAllowSetForegroundWindow = user32.NewProc("AllowSetForegroundWindow")
	procSwitchToThisWindow       = user32.NewProc("SwitchToThisWindow")
	procSetWindowPos             = user32.NewProc("SetWindowPos")
	procPostMessageW             = user32.NewProc("PostMessageW")
	procAttachThreadInput        = user32.NewProc("AttachThreadInput")
	procGetCurrentThreadId       = kernel32.NewProc("GetCurrentThreadId")
	procQueryFullProcessImageW   = kernel32.NewProc("QueryFullProcessImageNameW")
)

const (
	gwlExStyle              = -20 // ^uintptr(19) when passed to GetWindowLongW
	wsExToolWindow          = 0x00000080
	swMinimize              = 6
	swMaximize              = 3
	swRestore               = 9
	swShow                  = 5
	swpNoZOrder             = 0x0004
	swpNoActivate           = 0x0010
	wmClose                 = 0x0010
	dwmwaExtendedFrameBound = 9
	dwmwaCloaked            = 14
)

func formatHWND(hwnd uintptr) string {
	return fmt.Sprintf("0x%x", hwnd)
}

func parseHWND(raw string) (uintptr, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, errors.New("hwnd 不能为空")
	}
	v, err := strconv.ParseUint(s, 0, 64)
	if err != nil || v == 0 {
		return 0, errors.New("hwnd 格式无效")
	}
	return uintptr(v), nil
}

func readWindowText(hwnd uintptr) string {
	length, _, _ := procGetWindowTextLengthW.Call(hwnd)
	if length <= 0 {
		return ""
	}
	if length > 512 {
		length = 512
	}
	buf := make([]uint16, length+1)
	r1, _, _ := procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if r1 == 0 {
		return ""
	}
	return windows.UTF16ToString(buf[:r1])
}

func readWindowClass(hwnd uintptr) string {
	var buf [128]uint16
	r1, _, _ := procGetClassNameW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if r1 == 0 {
		return ""
	}
	return windows.UTF16ToString(buf[:r1])
}

func readProcessName(pid uint32) string {
	if pid == 0 {
		return ""
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	var buf [512]uint16
	size := uint32(len(buf))
	r1, _, _ := procQueryFullProcessImageW.Call(uintptr(h), 0, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if r1 == 0 || size == 0 {
		return ""
	}
	full := windows.UTF16ToString(buf[:size])
	return filepath.Base(full)
}

func readWindowBounds(hwnd uintptr) (x, y, w, h int, ok bool) {
	var rc winRect
	if procDwmGetWindowAttribute.Find() == nil {
		hr, _, _ := procDwmGetWindowAttribute.Call(hwnd, dwmwaExtendedFrameBound, uintptr(unsafe.Pointer(&rc)), uintptr(unsafe.Sizeof(rc)))
		if hr == 0 && rc.Right > rc.Left && rc.Bottom > rc.Top {
			return int(rc.Left), int(rc.Top), int(rc.Right - rc.Left), int(rc.Bottom - rc.Top), true
		}
	}
	r1, _, _ := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	if r1 == 0 {
		return 0, 0, 0, 0, false
	}
	return int(rc.Left), int(rc.Top), int(rc.Right - rc.Left), int(rc.Bottom - rc.Top), true
}

func inspectWindow(hwnd, fg uintptr) (WindowInfo, bool) {
	EnsureDPIAwareness()
	if r, _, _ := procIsWindow.Call(hwnd); r == 0 {
		return WindowInfo{}, false
	}
	if r, _, _ := procIsWindowVisible.Call(hwnd); r == 0 {
		return WindowInfo{}, false
	}
	title := strings.TrimSpace(readWindowText(hwnd))
	cls := readWindowClass(hwnd)
	minimized := false
	if r, _, _ := procIsIconic.Call(hwnd); r != 0 {
		minimized = true
	}
	maximized := false
	if r, _, _ := procIsZoomed.Call(hwnd); r != 0 {
		maximized = true
	}
	x, y, w, h, ok := readWindowBounds(hwnd)
	if !ok {
		return WindowInfo{}, false
	}
	var pid uint32
	_, _, _ = procGetWindowThreadProcessId.Call(hwnd, uintptr(unsafe.Pointer(&pid)))
	return WindowInfo{
		HWND:        formatHWND(hwnd),
		Title:       title,
		ClassName:   cls,
		PID:         int(pid),
		ProcessName: readProcessName(pid),
		X:           x,
		Y:           y,
		Width:       w,
		Height:      h,
		Active:      hwnd == fg,
		Minimized:   minimized,
		Maximized:   maximized,
	}, true
}

func getActiveWindowPlatform(_ context.Context) (*WindowInfo, error) {
	fg, _, _ := procGetForegroundWindow.Call()
	if fg == 0 {
		return nil, nil
	}
	win, ok := inspectWindow(fg, fg)
	if !ok {
		return nil, nil
	}
	return &win, nil
}

func findWindowByHWND(raw string) (WindowInfo, error) {
	hwnd, err := parseHWND(raw)
	if err != nil {
		return WindowInfo{}, err
	}
	fg, _, _ := procGetForegroundWindow.Call()
	win, ok := inspectWindow(hwnd, fg)
	if !ok {
		return WindowInfo{}, errors.New("找不到指定窗口或窗口不可见")
	}
	return win, nil
}

var (
	enumWindowsMu     sync.Mutex
	enumWindowsCtx    context.Context
	enumWindowsFG     uintptr
	enumWindowsNeedle string
	enumWindowsIncMin bool
	enumWindowsOut    []WindowInfo
	// EnumWindows invokes the callback synchronously on the calling thread;
	// keep one package-level callback so repeated calls never exhaust the
	// global 2000-slot Windows Go callback table.
	enumWindowsCB = syscall.NewCallback(enumWindowsCallbackProc)
)

func isWindowCloaked(hwnd uintptr) bool {
	if procDwmGetWindowAttribute.Find() != nil {
		return false
	}
	var cloaked uint32
	hr, _, _ := procDwmGetWindowAttribute.Call(hwnd, dwmwaCloaked, uintptr(unsafe.Pointer(&cloaked)), uintptr(unsafe.Sizeof(cloaked)))
	return hr == 0 && cloaked != 0
}

func enumWindowsCallbackProc(hwnd, _ uintptr) uintptr {
	if enumWindowsCtx != nil && enumWindowsCtx.Err() != nil {
		return 0
	}
	if r, _, _ := procIsWindowVisible.Call(hwnd); r == 0 {
		return 1
	}
	if isWindowCloaked(hwnd) {
		return 1
	}
	idx := int32(gwlExStyle)
	exStyle, _, _ := procGetWindowLongW.Call(hwnd, uintptr(idx))
	title := strings.TrimSpace(readWindowText(hwnd))
	if title == "" {
		return 1
	}
	if (exStyle&wsExToolWindow) != 0 && enumWindowsNeedle == "" {
		return 1
	}
	win, ok := inspectWindow(hwnd, enumWindowsFG)
	if !ok {
		return 1
	}
	if win.ClassName == "Progman" || win.ClassName == "Windows.UI.Core.CoreWindow" {
		if enumWindowsNeedle == "" {
			return 1
		}
	}
	if !win.Minimized && (win.Width <= 1 || win.Height <= 1) {
		return 1
	}
	if win.Minimized && !enumWindowsIncMin {
		return 1
	}
	if enumWindowsNeedle != "" {
		if !strings.Contains(strings.ToLower(win.Title), enumWindowsNeedle) &&
			!strings.Contains(strings.ToLower(win.ProcessName), enumWindowsNeedle) &&
			!strings.Contains(strings.ToLower(win.HWND), enumWindowsNeedle) {
			return 1
		}
	}
	enumWindowsOut = append(enumWindowsOut, win)
	return 1
}

func listWindowsPlatform(ctx context.Context, filter string, includeMinimized bool) ([]WindowInfo, error) {
	EnsureDPIAwareness()
	fg, _, _ := procGetForegroundWindow.Call()
	needle := strings.ToLower(strings.TrimSpace(filter))

	enumWindowsMu.Lock()
	enumWindowsCtx = ctx
	enumWindowsFG = fg
	enumWindowsNeedle = needle
	enumWindowsIncMin = includeMinimized
	enumWindowsOut = nil
	defer func() {
		enumWindowsCtx = nil
		enumWindowsOut = nil
		enumWindowsNeedle = ""
		enumWindowsMu.Unlock()
	}()
	_, _, _ = procEnumWindows.Call(enumWindowsCB, 0)
	out := enumWindowsOut

	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func resolveTargetWindow(ctx context.Context, req WindowActionRequest) (WindowInfo, error) {
	if strings.TrimSpace(req.HWND) != "" {
		return findWindowByHWND(req.HWND)
	}
	titleNeedle := strings.ToLower(strings.TrimSpace(req.Title))
	procNeedle := strings.ToLower(strings.TrimSpace(req.ProcessName))
	if titleNeedle == "" && procNeedle == "" {
		return WindowInfo{}, errors.New("请提供 hwnd、title 或 process 来定位目标窗口")
	}
	all, err := listWindowsPlatform(ctx, "", true)
	if err != nil {
		return WindowInfo{}, err
	}
	var matches []WindowInfo
	for _, w := range all {
		if titleNeedle != "" && !strings.Contains(strings.ToLower(w.Title), titleNeedle) {
			continue
		}
		if procNeedle != "" && !strings.Contains(strings.ToLower(w.ProcessName), procNeedle) {
			continue
		}
		matches = append(matches, w)
	}
	if len(matches) == 0 {
		return WindowInfo{}, errors.New("未找到匹配的桌面窗口")
	}
	for _, w := range matches {
		if w.Active {
			return w, nil
		}
	}
	if strings.ToLower(strings.TrimSpace(req.Action)) != "restore" {
		for _, w := range matches {
			if !w.Minimized && w.Width > 1 && w.Height > 1 {
				return w, nil
			}
		}
	}
	return matches[0], nil
}

func focusWindowHWND(hwnd uintptr) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	if procAllowSetForegroundWindow.Find() == nil {
		_, _, _ = procAllowSetForegroundWindow.Call(^uintptr(0))
	}
	if r, _, _ := procIsIconic.Call(hwnd); r != 0 {
		_, _, _ = procShowWindow.Call(hwnd, swRestore)
	} else {
		_, _, _ = procShowWindow.Call(hwnd, swShow)
	}
	fg, _, _ := procGetForegroundWindow.Call()
	curThread, _, _ := procGetCurrentThreadId.Call()
	var fgThread, targetThread uintptr
	if fg != 0 {
		fgThread, _, _ = procGetWindowThreadProcessId.Call(fg, 0)
	}
	targetThread, _, _ = procGetWindowThreadProcessId.Call(hwnd, 0)

	attachedFG := false
	if fgThread != 0 && fgThread != curThread {
		if r, _, _ := procAttachThreadInput.Call(curThread, fgThread, 1); r != 0 {
			attachedFG = true
		}
	}
	attachedTarget := false
	if targetThread != 0 && targetThread != curThread && targetThread != fgThread {
		if r, _, _ := procAttachThreadInput.Call(curThread, targetThread, 1); r != 0 {
			attachedTarget = true
		}
	}
	defer func() {
		if attachedTarget {
			_, _, _ = procAttachThreadInput.Call(curThread, targetThread, 0)
		}
		if attachedFG {
			_, _, _ = procAttachThreadInput.Call(curThread, fgThread, 0)
		}
	}()

	_, _, _ = procBringWindowToTop.Call(hwnd)
	r1, _, _ := procSetForegroundWindow.Call(hwnd)
	if procSetActiveWindow.Find() == nil {
		_, _, _ = procSetActiveWindow.Call(hwnd)
	}
	if r1 == 0 {
		if curFg, _, _ := procGetForegroundWindow.Call(); curFg != hwnd {
			if procSwitchToThisWindow.Find() == nil {
				_, _, _ = procSwitchToThisWindow.Call(hwnd, 1)
				r1, _, _ = procSetForegroundWindow.Call(hwnd)
			}
		}
	}
	if r1 == 0 {
		if curFg, _, _ := procGetForegroundWindow.Call(); curFg != hwnd {
			return desktopContextError(errors.New("无法将该窗口置顶聚焦（可能被系统权限隔离，如管理员窗口）"))
		}
	}
	return nil
}

func controlWindowPlatform(ctx context.Context, req WindowActionRequest) (WindowInfo, error) {
	EnsureDPIAwareness()
	target, err := resolveTargetWindow(ctx, req)
	if err != nil {
		return WindowInfo{}, err
	}
	hwnd, err := parseHWND(target.HWND)
	if err != nil {
		return WindowInfo{}, err
	}
	switch req.Action {
	case "focus", "activate":
		if err := focusWindowHWND(hwnd); err != nil {
			return WindowInfo{}, err
		}
	case "minimize":
		_, _, _ = procShowWindow.Call(hwnd, swMinimize)
	case "maximize":
		_, _, _ = procShowWindow.Call(hwnd, swMaximize)
	case "restore":
		_, _, _ = procShowWindow.Call(hwnd, swRestore)
	case "move_resize":
		if req.Width <= 0 || req.Height <= 0 {
			return WindowInfo{}, errors.New("move_resize 需要正数 width 和 height")
		}
		if r, _, _ := procIsIconic.Call(hwnd); r != 0 {
			_, _, _ = procShowWindow.Call(hwnd, swRestore)
		}
		r1, _, callErr := procSetWindowPos.Call(
			hwnd, 0,
			uintptr(int32(req.X)), uintptr(int32(req.Y)),
			uintptr(int32(req.Width)), uintptr(int32(req.Height)),
			swpNoZOrder|swpNoActivate,
		)
		if r1 == 0 {
			if callErr != nil && !errors.Is(callErr, windows.ERROR_SUCCESS) {
				return WindowInfo{}, callErr
			}
			return WindowInfo{}, errors.New("调整窗口位置与大小失败")
		}
	case "close":
		r1, _, _ := procPostMessageW.Call(hwnd, wmClose, 0, 0)
		if r1 == 0 {
			return WindowInfo{}, errors.New("发送关闭窗口消息失败")
		}
		return target, nil
	default:
		return WindowInfo{}, errors.New("未知的窗口操作，仅支持 list/focus/minimize/maximize/restore/move_resize/close")
	}
	fg, _, _ := procGetForegroundWindow.Call()
	if updated, ok := inspectWindow(hwnd, fg); ok {
		return updated, nil
	}
	return target, nil
}
