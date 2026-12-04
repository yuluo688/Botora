//go:build windows

package browser

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"unsafe"
)

func nativeWorkspaceAvailable() bool { return true }

var (
	nativeUser32     = syscall.NewLazyDLL("user32.dll")
	nativeEnum       = nativeUser32.NewProc("EnumWindows")
	nativeOwner      = nativeUser32.NewProc("GetWindowThreadProcessId")
	nativeClass      = nativeUser32.NewProc("GetClassNameW")
	nativeRect       = nativeUser32.NewProc("GetWindowRect")
	nativeGetStyle   = nativeWindowLongProc("GetWindowLong")
	nativeSetStyle   = nativeWindowLongProc("SetWindowLong")
	nativeLayer      = nativeUser32.NewProc("SetLayeredWindowAttributes")
	nativePosition   = nativeUser32.NewProc("SetWindowPos")
	nativeEnable     = nativeUser32.NewProc("EnableWindow")
	nativeIsEnabled  = nativeUser32.NewProc("IsWindowEnabled")
	nativeVisible    = nativeUser32.NewProc("IsWindowVisible")
	nativeShow       = nativeUser32.NewProc("ShowWindow")
	nativeForeground = nativeUser32.NewProc("GetForegroundWindow")
	nativeRestore    = nativeUser32.NewProc("SetForegroundWindow")
	nativeAttach     = nativeUser32.NewProc("AttachThreadInput")
	nativePeek       = nativeUser32.NewProc("PeekMessageW")
	nativeThreadID   = syscall.NewLazyDLL("kernel32.dll").NewProc("GetCurrentThreadId")
	// EnumWindows calls back synchronously. Serialize enumeration so one fixed
	// callback can report its result without allocating Go callback slots on
	// every watcher tick (NewCallback slots cannot be released).
	nativeEnumeration struct {
		sync.Mutex
		found int
		err   error
	}
	nativeWindowCallback  = syscall.NewCallback(prepareNativeWindow)
	nativeForegroundState struct {
		sync.Mutex
		windows []uintptr
		owned   map[uint32]bool
	}
)

func nativeWindowLongProc(name string) *syscall.LazyProc {
	if unsafe.Sizeof(uintptr(0)) == 4 {
		return nativeUser32.NewProc(name + "W")
	}
	return nativeUser32.NewProc(name + "PtrW")
}

func nativeForegroundRestorer() func(int) {
	maintain := func(pid int) {
		if pid <= 0 {
			pid = -1 // Capture the user's window before launching Chromium.
		}
		nativeForegroundState.Lock()
		defer nativeForegroundState.Unlock()
		now, _, _ := nativeForeground.Call()
		var process uint32
		nativeOwner.Call(now, uintptr(unsafe.Pointer(&process)))
		owned := process == uint32(pid) || nativeForegroundState.owned[process]
		if now != 0 && !owned {
			if nativeUserForegroundWindow(now) {
				history := nativeForegroundState.windows
				if len(history) == 0 || history[len(history)-1] != now {
					history = append(history, now)
					if len(history) > 16 {
						history = append([]uintptr(nil), history[len(history)-16:]...)
					}
					nativeForegroundState.windows = history
				}
			}
			return
		}
		if owned {
			for len(nativeForegroundState.windows) != 0 {
				history := nativeForegroundState.windows
				before := history[len(history)-1]
				// A newly launched second browser may briefly activate before
				// its PID is registered. Retain earlier user windows so it can
				// be excluded retrospectively instead of restoring another Bot.
				if before == now || !nativeUserForegroundWindow(before) {
					nativeForegroundState.windows = history[:len(history)-1]
					continue
				}
				restoreNativeForegroundWindow(before, now)
				break
			}
		}
	}
	maintain(0)
	return maintain
}

// Caller holds nativeForegroundState.Mutex. Closed handles, managed processes
// and transparent native workspace windows cannot be restoration targets.
func nativeUserForegroundWindow(hwnd uintptr) bool {
	var process uint32
	thread, _, _ := nativeOwner.Call(hwnd, uintptr(unsafe.Pointer(&process)))
	if thread == 0 || nativeForegroundState.owned[process] {
		return false
	}
	index := int32(-20)
	style, _, _ := nativeGetStyle.Call(hwnd, uintptr(index))
	var rect struct{ Left, Top, Right, Bottom int32 }
	nativeRect.Call(hwnd, uintptr(unsafe.Pointer(&rect)))
	return style&0x080800a0 != 0x080800a0 && !(rect.Left <= -30000 && rect.Top <= -30000)
}

func registerNativeForeground(pid int) func() {
	nativeForegroundState.Lock()
	if nativeForegroundState.owned == nil {
		nativeForegroundState.owned = make(map[uint32]bool)
	}
	nativeForegroundState.owned[uint32(pid)] = true
	nativeForegroundState.Unlock()
	return func() {
		nativeForegroundState.Lock()
		delete(nativeForegroundState.owned, uint32(pid))
		nativeForegroundState.Unlock()
	}
}

func restoreNativeForegroundWindow(before, now uintptr) {
	if ok, _, _ := nativeRestore.Call(before); ok != 0 {
		return
	}
	// A popup can activate asynchronously after the original CDP call returns.
	// Windows then restricts SetForegroundWindow from our background thread.
	// Temporarily join its input queue only to restore the user's saved window.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var message [64]byte // MSG is at most 48 bytes on supported Windows targets.
	nativePeek.Call(uintptr(unsafe.Pointer(&message[0])), 0, 0, 0, 0)
	current, _, _ := nativeThreadID.Call()
	foregroundThread, _, _ := nativeOwner.Call(now, 0)
	previousThread, _, _ := nativeOwner.Call(before, 0)
	var attached []uintptr
	for _, thread := range []uintptr{foregroundThread, previousThread} {
		if thread == 0 || thread == current || len(attached) != 0 && attached[0] == thread {
			continue
		}
		if ok, _, _ := nativeAttach.Call(current, thread, 1); ok != 0 {
			attached = append(attached, thread)
		}
	}
	defer func() {
		for i := len(attached) - 1; i >= 0; i-- {
			nativeAttach.Call(current, attached[i], 0)
		}
	}()
	if foreground, _, _ := nativeForeground.Call(); foreground == now {
		nativeRestore.Call(before)
	}
}

// prepareNativeWindows only manages top-level windows owned by the Chromium
// process Botora just launched. It leaves rendering active while keeping the
// desktop surface transparent, outside Alt-Tab, and unavailable to OS input.
func prepareNativeWindows(pid int) error {
	nativeEnumeration.Lock()
	defer nativeEnumeration.Unlock()
	nativeEnumeration.found, nativeEnumeration.err = 0, nil
	ret, _, err := nativeEnum.Call(nativeWindowCallback, uintptr(pid))
	if nativeEnumeration.err != nil {
		return nativeEnumeration.err
	}
	if ret == 0 {
		return fmt.Errorf("native_window_enumeration_failed: %w", err)
	}
	if nativeEnumeration.found == 0 {
		return errors.New("native_browser_window_unavailable")
	}
	return nil
}

func prepareNativeWindow(hwnd, pid uintptr) uintptr {
	var process uint32
	nativeOwner.Call(hwnd, uintptr(unsafe.Pointer(&process)))
	if process != uint32(pid) {
		return 1
	}
	var cls [128]uint16
	nativeClass.Call(hwnd, uintptr(unsafe.Pointer(&cls[0])), uintptr(len(cls)))
	if syscall.UTF16ToString(cls[:]) != "Chrome_WidgetWin_1" {
		return 1
	}
	var r struct{ Left, Top, Right, Bottom int32 }
	nativeRect.Call(hwnd, uintptr(unsafe.Pointer(&r)))
	if r.Right-r.Left < 200 || r.Bottom-r.Top < 100 {
		return 1
	}
	nativeEnumeration.found++
	index := int32(-20)
	style, _, _ := nativeGetStyle.Call(hwnd, uintptr(index))
	wanted := (style | 0x80 | 0x08000000 | 0x80000 | 0x20) &^ 0x40000
	enabled, _, _ := nativeIsEnabled.Call(hwnd)
	visible, _, _ := nativeVisible.Call(hwnd)
	if style == wanted && enabled == 0 && visible != 0 && r.Left == 0 && r.Top == 0 {
		return 1
	}
	if style != wanted {
		if previous, _, err := nativeSetStyle.Call(hwnd, uintptr(index), wanted); previous == 0 && err != syscall.Errno(0) {
			nativeEnumeration.err = fmt.Errorf("native_window_style_failed: %w", err)
			return 0
		}
	}
	if ok, _, err := nativeLayer.Call(hwnd, 0, 0, 2); ok == 0 {
		nativeEnumeration.err = fmt.Errorf("native_window_transparency_failed: %w", err)
		return 0
	}
	nativeEnable.Call(hwnd, 0)
	if ok, _, err := nativePosition.Call(hwnd, 1, 0, 0, 0, 0, 0x1|0x10|0x40|0x20); ok == 0 {
		nativeEnumeration.err = fmt.Errorf("native_window_position_failed: %w", err)
		return 0
	}
	nativeShow.Call(hwnd, 4) // SW_SHOWNOACTIVATE
	return 1
}
