//go:build windows

package host

import (
	"context"
	"errors"
	"image"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	user32 = windows.NewLazySystemDLL("user32.dll")
	gdi32  = windows.NewLazySystemDLL("gdi32.dll")
	shcore = windows.NewLazySystemDLL("shcore.dll")
	dwmapi = windows.NewLazySystemDLL("dwmapi.dll")

	procSetProcessDpiAwarenessContext = user32.NewProc("SetProcessDpiAwarenessContext")
	procSetProcessDPIAware            = user32.NewProc("SetProcessDPIAware")
	procEnumDisplayMonitors           = user32.NewProc("EnumDisplayMonitors")
	procGetMonitorInfoW               = user32.NewProc("GetMonitorInfoW")
	procGetDpiForMonitor              = shcore.NewProc("GetDpiForMonitor")
	procGetSystemMetrics              = user32.NewProc("GetSystemMetrics")
	procGetCursorPos                  = user32.NewProc("GetCursorPos")
	procSetCursorPos                  = user32.NewProc("SetCursorPos")
	procGetDC                         = user32.NewProc("GetDC")
	procReleaseDC                     = user32.NewProc("ReleaseDC")
	procCreateCompatibleDC            = gdi32.NewProc("CreateCompatibleDC")
	procDeleteDC                      = gdi32.NewProc("DeleteDC")
	procSelectObject                  = gdi32.NewProc("SelectObject")
	procDeleteObject                  = gdi32.NewProc("DeleteObject")
	procCreateDIBSection              = gdi32.NewProc("CreateDIBSection")
	procBitBlt                        = gdi32.NewProc("BitBlt")
	procDwmGetWindowAttribute         = dwmapi.NewProc("DwmGetWindowAttribute")
)

const (
	smXVirtualScreen   = 76
	smYVirtualScreen   = 77
	smCXVirtualScreen  = 78
	smCYVirtualScreen  = 79
	monitorInfoPrimary = 1
	mdtEffectiveDPI    = 0
	srccopy            = 0x00CC0020
	captureblt         = 0x40000000
	dibRGBColors       = 0
)

type winPoint struct {
	X int32
	Y int32
}

type winRect struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

type monitorInfoExW struct {
	cbSize    uint32
	rcMonitor winRect
	rcWork    winRect
	dwFlags   uint32
	szDevice  [32]uint16
}

type bitmapInfoHeader struct {
	biSize          uint32
	biWidth         int32
	biHeight        int32
	biPlanes        uint16
	biBitCount      uint16
	biCompression   uint32
	biSizeImage     uint32
	biXPelsPerMeter int32
	biYPelsPerMeter int32
	biClrUsed       uint32
	biClrImportant  uint32
}

type bitmapInfo struct {
	bmiHeader bitmapInfoHeader
	bmiColors [1]uint32
}

var dpiOnce sync.Once

// EnsureDPIAwareness enables Per-Monitor V2 DPI awareness on Windows so screen
// capture pixels, window bounds, and pointer coordinates stay 1:1 aligned.
func EnsureDPIAwareness() {
	dpiOnce.Do(func() {
		if procSetProcessDpiAwarenessContext.Find() == nil {
			// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = (HANDLE)-4
			r1, _, _ := procSetProcessDpiAwarenessContext.Call(^uintptr(3))
			if r1 != 0 {
				return
			}
		}
		if procSetProcessDPIAware.Find() == nil {
			_, _, _ = procSetProcessDPIAware.Call()
		}
	})
}

func getSystemMetric(index int) int {
	r1, _, _ := procGetSystemMetrics.Call(uintptr(index))
	return int(int32(r1))
}

func getCursorPosition() (int, int) {
	EnsureDPIAwareness()
	var pt winPoint
	r1, _, _ := procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	if r1 == 0 {
		return 0, 0
	}
	return int(pt.X), int(pt.Y)
}

var (
	enumDisplaysMu   sync.Mutex
	enumDisplaysList []DisplayInfo
	// EnumDisplayMonitors invokes the callback synchronously on the calling
	// thread. Allocate a single package-level callback because Windows Go
	// callback slots are fixed at 2000 and never freed.
	enumDisplayCB = syscall.NewCallback(enumDisplayCallbackProc)
)

func enumDisplayCallbackProc(hMonitor, _ uintptr, _ *winRect, _ uintptr) uintptr {
	var mi monitorInfoExW
	mi.cbSize = uint32(unsafe.Sizeof(mi))
	r1, _, _ := procGetMonitorInfoW.Call(hMonitor, uintptr(unsafe.Pointer(&mi)))
	if r1 == 0 {
		return 1
	}
	scale := 1.0
	if procGetDpiForMonitor.Find() == nil {
		var dpiX, dpiY uint32
		hr, _, _ := procGetDpiForMonitor.Call(hMonitor, mdtEffectiveDPI, uintptr(unsafe.Pointer(&dpiX)), uintptr(unsafe.Pointer(&dpiY)))
		if hr == 0 && dpiX >= 96 {
			scale = round2(float64(dpiX) / 96.0)
		}
	}
	enumDisplaysList = append(enumDisplaysList, DisplayInfo{
		Index:      len(enumDisplaysList),
		Name:       windows.UTF16ToString(mi.szDevice[:]),
		Primary:    (mi.dwFlags & monitorInfoPrimary) != 0,
		X:          int(mi.rcMonitor.Left),
		Y:          int(mi.rcMonitor.Top),
		Width:      int(mi.rcMonitor.Right - mi.rcMonitor.Left),
		Height:     int(mi.rcMonitor.Bottom - mi.rcMonitor.Top),
		WorkX:      int(mi.rcWork.Left),
		WorkY:      int(mi.rcWork.Top),
		WorkWidth:  int(mi.rcWork.Right - mi.rcWork.Left),
		WorkHeight: int(mi.rcWork.Bottom - mi.rcWork.Top),
		Scale:      scale,
	})
	return 1
}

func enumDisplays() ([]DisplayInfo, error) {
	EnsureDPIAwareness()
	enumDisplaysMu.Lock()
	enumDisplaysList = nil
	defer func() {
		enumDisplaysList = nil
		enumDisplaysMu.Unlock()
	}()
	r1, _, err := procEnumDisplayMonitors.Call(0, 0, enumDisplayCB, 0)
	displays := enumDisplaysList
	if r1 == 0 && len(displays) == 0 {
		if err != nil && !errors.Is(err, windows.ERROR_SUCCESS) {
			return nil, err
		}
		return nil, errors.New("无法枚举系统显示器")
	}
	return displays, nil
}

func virtualDesktopRect(displays []DisplayInfo) (vx, vy, vw, vh int) {
	vx = getSystemMetric(smXVirtualScreen)
	vy = getSystemMetric(smYVirtualScreen)
	vw = getSystemMetric(smCXVirtualScreen)
	vh = getSystemMetric(smCYVirtualScreen)
	if vw > 0 && vh > 0 {
		return vx, vy, vw, vh
	}
	if len(displays) == 0 {
		return 0, 0, 0, 0
	}
	minX, minY := displays[0].X, displays[0].Y
	maxX, maxY := displays[0].X+displays[0].Width, displays[0].Y+displays[0].Height
	for _, d := range displays[1:] {
		if d.X < minX {
			minX = d.X
		}
		if d.Y < minY {
			minY = d.Y
		}
		if d.X+d.Width > maxX {
			maxX = d.X + d.Width
		}
		if d.Y+d.Height > maxY {
			maxY = d.Y + d.Height
		}
	}
	return minX, minY, maxX - minX, maxY - minY
}

func getScreenInfoPlatform(ctx context.Context) (ScreenInfo, error) {
	EnsureDPIAwareness()
	displays, err := enumDisplays()
	if err != nil {
		return ScreenInfo{}, err
	}
	vx, vy, vw, vh := virtualDesktopRect(displays)
	cx, cy := getCursorPosition()
	info := ScreenInfo{
		VirtualX:      vx,
		VirtualY:      vy,
		VirtualWidth:  vw,
		VirtualHeight: vh,
		CursorX:       cx,
		CursorY:       cy,
		Displays:      displays,
	}
	if fg, fgErr := getActiveWindowPlatform(ctx); fgErr == nil && fg != nil {
		info.ActiveWindow = fg
	}
	return info, nil
}

func captureScreenPlatform(ctx context.Context, req CaptureScreenRequest) (CaptureScreenResult, error) {
	EnsureDPIAwareness()
	displays, err := enumDisplays()
	if err != nil {
		return CaptureScreenResult{}, err
	}
	vx, vy, vw, vh := virtualDesktopRect(displays)
	if vw <= 0 || vh <= 0 {
		return CaptureScreenResult{}, errors.New("当前会话没有可用的图形桌面画面")
	}

	var capX, capY, capW, capH int
	switch {
	case req.WindowHWND != "":
		win, err := findWindowByHWND(req.WindowHWND)
		if err != nil {
			return CaptureScreenResult{}, err
		}
		if win.Minimized {
			return CaptureScreenResult{}, errors.New("目标窗口已最小化，请先恢复或聚焦窗口再截图")
		}
		capX, capY, capW, capH = win.X, win.Y, win.Width, win.Height
	case req.Width > 0 && req.Height > 0:
		capX, capY, capW, capH = req.X, req.Y, req.Width, req.Height
	case req.AllMonitors || (req.Monitor != nil && *req.Monitor < 0):
		capX, capY, capW, capH = vx, vy, vw, vh
	case req.Monitor != nil:
		idx := *req.Monitor
		if idx < 0 || idx >= len(displays) {
			return CaptureScreenResult{}, errors.New("显示器编号超出范围")
		}
		d := displays[idx]
		capX, capY, capW, capH = d.X, d.Y, d.Width, d.Height
	default:
		primary := displays[0]
		for _, d := range displays {
			if d.Primary {
				primary = d
				break
			}
		}
		capX, capY, capW, capH = primary.X, primary.Y, primary.Width, primary.Height
	}

	// Clamp capture region to the virtual desktop bounds.
	x1 := max(vx, capX)
	y1 := max(vy, capY)
	x2 := min(vx+vw, capX+capW)
	y2 := min(vy+vh, capY+capH)
	if x2 <= x1 || y2 <= y1 {
		return CaptureScreenResult{}, errors.New("目标截图区域不在当前桌面可见范围内")
	}
	capX, capY, capW, capH = x1, y1, x2-x1, y2-y1
	if int64(capW)*int64(capH) > 64_000_000 {
		return CaptureScreenResult{}, errors.New("截图区域像素过大")
	}

	if err := ctx.Err(); err != nil {
		return CaptureScreenResult{}, err
	}
	rgba, err := captureDesktopRegionRGBA(capX, capY, capW, capH)
	if err != nil {
		return CaptureScreenResult{}, err
	}
	cx, cy := getCursorPosition()
	return encodeCapturedImage(rgba, capX, capY, cx, cy, req.IncludeCursor, req.MaxWidth, req.Quality, displays)
}

func captureDesktopRegionRGBA(x, y, w, h int) (*image.RGBA, error) {
	hdcScreen, _, err := procGetDC.Call(0)
	if hdcScreen == 0 {
		if err != nil && !errors.Is(err, windows.ERROR_SUCCESS) {
			return nil, err
		}
		return nil, errors.New("无法获取桌面显示设备上下文（当前会话可能未连接到图形桌面或处于锁屏状态）")
	}
	defer procReleaseDC.Call(0, hdcScreen)

	hdcMem, _, _ := procCreateCompatibleDC.Call(hdcScreen)
	if hdcMem == 0 {
		return nil, errors.New("无法创建内存绘图上下文")
	}
	defer procDeleteDC.Call(hdcMem)

	var bi bitmapInfo
	bi.bmiHeader.biSize = uint32(unsafe.Sizeof(bi.bmiHeader))
	bi.bmiHeader.biWidth = int32(w)
	bi.bmiHeader.biHeight = -int32(h) // top-down
	bi.bmiHeader.biPlanes = 1
	bi.bmiHeader.biBitCount = 32
	bi.bmiHeader.biCompression = 0

	var bits unsafe.Pointer
	hBitmap, _, _ := procCreateDIBSection.Call(hdcMem, uintptr(unsafe.Pointer(&bi)), dibRGBColors, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if hBitmap == 0 || bits == nil {
		return nil, errors.New("无法分配屏幕位图缓冲区")
	}
	defer procDeleteObject.Call(hBitmap)

	oldObj, _, _ := procSelectObject.Call(hdcMem, hBitmap)
	defer procSelectObject.Call(hdcMem, oldObj)

	ok, _, bitErr := procBitBlt.Call(
		hdcMem,
		0, 0, uintptr(w), uintptr(h),
		hdcScreen,
		uintptr(int32(x)), uintptr(int32(y)),
		srccopy|captureblt,
	)
	if ok == 0 {
		ok, _, bitErr = procBitBlt.Call(
			hdcMem,
			0, 0, uintptr(w), uintptr(h),
			hdcScreen,
			uintptr(int32(x)), uintptr(int32(y)),
			srccopy,
		)
	}
	if ok == 0 {
		if bitErr != nil && !errors.Is(bitErr, windows.ERROR_SUCCESS) {
			return nil, bitErr
		}
		return nil, errors.New("屏幕捕获失败（系统可能处于锁屏或 UAC 安全桌面）")
	}

	byteLen := w * h * 4
	src := unsafe.Slice((*byte)(bits), byteLen)
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	dst := img.Pix
	for i := 0; i < byteLen; i += 4 {
		dst[i] = src[i+2]
		dst[i+1] = src[i+1]
		dst[i+2] = src[i]
		dst[i+3] = 255
	}
	runtime.KeepAlive(bits)
	return img, nil
}
