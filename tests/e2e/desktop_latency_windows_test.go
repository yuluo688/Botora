//go:build windows

package e2e_test

import (
	"bytes"
	"context"
	"fmt"
	"image/jpeg"
	"runtime"
	"sort"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"botora/internal/host"

	"github.com/chromedp/chromedp"
	"golang.org/x/sys/windows"
)

func init() { desktopBrowserFeedbackProbe = measureDesktopBrowserFeedback }

const markerWidth, markerHeight = 120, 100

func measureDesktopBrowserFeedback(t *testing.T, panel context.Context) {
	t.Helper()
	info, err := host.GetScreenInfo(panel)
	if err != nil {
		t.Fatal(err)
	}
	var display host.DisplayInfo
	for _, candidate := range info.Displays {
		if candidate.Primary {
			display = candidate
			break
		}
	}
	const offsetX, offsetY = 35, 55
	if display.Width < offsetX+markerWidth || display.Height < offsetY+markerHeight {
		t.Fatalf("primary display is too small for the feedback marker: %+v", display)
	}
	defer func() {
		_, _ = host.MouseControl(context.Background(), host.MouseRequest{Action: "move", X: info.CursorX, Y: info.CursorY})
	}()
	marker, err := openWindowsDesktopMarker(display.X+offsetX, display.Y+offsetY)
	if err != nil {
		t.Fatal(err)
	}
	defer marker.close()
	initScript := fmt.Sprintf(`(() => {
		const v = document.querySelector('.screen video');
		const width = %d, height = %d, left = %d, top = %d, markerWidth = %d, markerHeight = %d;
		const canvas = document.createElement('canvas');
		canvas.width = canvas.height = 1;
		const c = canvas.getContext('2d', {willReadFrequently: true});
		function observeHover(original, channel) {
			return function(data) {
				if (typeof data === 'string' && data.includes('"kind":"hover"')) {
					const {x, y, seq} = JSON.parse(data);
					window.botoraFeedbackHover = {x, y, seq, channel};
					if (channel === 'RTC' && window.botoraDropNextHover) {
						window.botoraDropNextHover = false;
						return;
					}
				}
				return original.call(this, data);
			};
		}
		const sendRTC = RTCDataChannel.prototype.send, sendWS = WebSocket.prototype.send;
		RTCDataChannel.prototype.send = observeHover(sendRTC, 'RTC');
		WebSocket.prototype.send = observeHover(sendWS, 'WS');
		window.botoraCleanupFeedback = () => {
			RTCDataChannel.prototype.send = sendRTC;
			WebSocket.prototype.send = sendWS;
		};
		function begin(cool) {
			const r = v.getBoundingClientRect();
			const x = r.left + (left + (cool ? 3 : 1) * markerWidth / 4) / width * r.width;
			const y = r.top + (top + 3 * markerHeight / 4) / height * r.height;
			let start, frame;
			window.botoraFeedbackMeasurement = new Promise(resolve => {
				const timer = setTimeout(() => {
					v.removeEventListener('pointermove', onPointer, true);
					if (frame !== undefined) v.cancelVideoFrameCallback(frame);
					resolve(start === undefined ? -1 : -2);
				}, 4000);
				function onFrame(now) {
					const sx = Math.round((left + markerWidth / 2) / width * v.videoWidth);
					const sy = Math.round((top + markerHeight / 4) / height * v.videoHeight);
					c.drawImage(v, sx, sy, 1, 1, 0, 0, 1, 1);
					const [red, green, blue] = c.getImageData(0, 0, 1, 1).data;
					window.botoraFeedbackRGB = [red, green, blue];
					if ((cool ? blue - red : red - blue) > 100) {
						clearTimeout(timer);
						resolve(now - start);
					} else {
						frame = v.requestVideoFrameCallback(onFrame);
					}
				}
				function onPointer() {
					start = performance.now();
					frame = v.requestVideoFrameCallback(onFrame);
				}
				v.addEventListener('pointermove', onPointer, {once:true, capture:true});
			});
			return {x, y};
		}
		window.botoraBeginFeedbackMeasurement = begin;
	})()`, display.Width, display.Height, offsetX, offsetY, markerWidth, markerHeight)
	if _, err := chromedp.Run(panel, chromedp.Evaluate[chromedp.Void](initScript)); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = chromedp.Run(panel, chromedp.Evaluate[chromedp.Void]("botoraCleanupFeedback()"))
	}()
	const sampleCount = 24
	samples := make([]float64, 0, sampleCount)
	for i := range sampleCount + 2 {
		// Leave room for the viewer's 16 ms hover throttling between measurements.
		time.Sleep(20 * time.Millisecond)
		drop := i == sampleCount+1
		if drop {
			if _, err := chromedp.Run(panel, chromedp.Evaluate[chromedp.Void]("window.botoraDropNextHover = true")); err != nil {
				t.Fatal(err)
			}
		}
		target, err := chromedp.Run(panel, chromedp.Evaluate[struct{ X, Y float64 }](fmt.Sprintf("botoraBeginFeedbackMeasurement(%t)", i%2 == 1)))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := chromedp.Run(panel, chromedp.MouseEvent(chromedp.MouseMoved, target.X, target.Y)); err != nil {
			t.Fatal(err)
		}
		ms, err := chromedp.Run(panel, chromedp.Evaluate[float64]("botoraFeedbackMeasurement", chromedp.EvalAwaitPromise))
		if err != nil || ms < 0 {
			state, _ := chromedp.Run(panel, chromedp.Evaluate[string]("JSON.stringify({hover: window.botoraFeedbackHover, rgb: window.botoraFeedbackRGB})"))
			pointer, _ := host.MouseControl(panel, host.MouseRequest{Action: "position"})
			capture, _ := host.CaptureScreen(panel, host.CaptureScreenRequest{X: display.X + offsetX + markerWidth/2, Y: display.Y + offsetY + markerHeight/4, Width: 1, Height: 1})
			var nativeColor any
			if im, err := jpeg.Decode(bytes.NewReader(capture.JPEG)); err == nil {
				nativeColor = im.At(0, 0)
			}
			t.Fatalf("browser desktop feedback sample %d failed (%.1f ms, -1 means no pointer event, -2 means no repaint): %v. Viewer %s, host pointer (%d,%d), marker X %d, paints %d, desktop color %v",
				i, ms, err, state, pointer.CursorX, pointer.CursorY, marker.lastPointerX.Load(), marker.paintCount.Load(), nativeColor)
		}
		if drop {
			state, err := chromedp.Run(panel, chromedp.Evaluate[struct {
				Dropped bool
				Channel string
			}]("({dropped: !window.botoraDropNextHover, channel: window.botoraFeedbackHover?.channel})"))
			if err != nil || !state.Dropped || state.Channel != "WS" {
				t.Fatalf("final pointer position did not recover through the control socket: %+v, %v", state, err)
			}
			t.Logf("Windows Chromium final pointer feedback after a dropped RTC move: %.1f ms", ms)
		} else if i > 0 {
			samples = append(samples, ms)
		}
	}
	sort.Float64s(samples)
	t.Logf("Windows Chromium WebRTC pointer feedback on the same host: n=%d p50=%.1f ms p95=%.1f ms max=%.1f ms",
		len(samples), (samples[(sampleCount-1)/2]+samples[sampleCount/2])/2,
		samples[(sampleCount*95+99)/100-1], samples[sampleCount-1])
}

type desktopMarkerRect struct {
	left, top, right, bottom int32
}

type desktopMarker struct {
	close        func()
	lastPointerX atomic.Uint32
	paintCount   atomic.Uint32
}

func openWindowsDesktopMarker(x, y int) (*desktopMarker, error) {
	marker := &desktopMarker{}
	user := windows.NewLazySystemDLL("user32.dll")
	gdi := windows.NewLazySystemDLL("gdi32.dll")
	ready := make(chan uintptr, 1)
	done := make(chan struct{})
	go func() {
		defer close(done)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		instance, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetModuleHandleW").Call(0)
		name, _ := windows.UTF16PtrFromString("BotoraE2EFeedbackMarker")
		solid := gdi.NewProc("CreateSolidBrush")
		warm, _, _ := solid.Call(0x2660ef)
		cool, _, _ := solid.Call(0xf08025)
		defer gdi.NewProc("DeleteObject").Call(warm)
		defer gdi.NewProc("DeleteObject").Call(cool)
		brush := warm
		defaultProc := user.NewProc("DefWindowProcW")
		invalidate := user.NewProc("InvalidateRect")
		beginPaint := user.NewProc("BeginPaint")
		endPaint := user.NewProc("EndPaint")
		fill := user.NewProc("FillRect")
		quit := user.NewProc("PostQuitMessage")
		getCursor := user.NewProc("GetCursorPos")
		killTimer := user.NewProc("KillTimer")
		setMarkerColor := func(hwnd uintptr, localX int) {
			marker.lastPointerX.Store(uint32(localX))
			next := warm
			if localX >= markerWidth/2 {
				next = cool
			}
			if brush != next {
				brush = next
				invalidate.Call(hwnd, 0, 0)
			}
		}
		callback := syscall.NewCallback(func(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
			switch msg {
			case 0x0200: // WM_MOUSEMOVE
				setMarkerColor(hwnd, int(int16(lp)))
				return 0
			case 0x0113: // WM_TIMER
				// The foreground application can own mouse-message routing.
				// Reading the actual host cursor still gives this fixture a repaint.
				var point struct{ x, y int32 }
				ok, _, _ := getCursor.Call(uintptr(unsafe.Pointer(&point)))
				localX, localY := int(point.x)-x, int(point.y)-y
				if ok != 0 && localX >= 0 && localX < markerWidth && localY >= 0 && localY < markerHeight {
					setMarkerColor(hwnd, localX)
				}
				return 0
			case 0x000f: // WM_PAINT
				marker.paintCount.Add(1)
				var paint struct {
					dc              uintptr
					erase           int32
					rect            desktopMarkerRect
					restore, update int32
					reserved        [32]byte
				}
				dc, _, _ := beginPaint.Call(hwnd, uintptr(unsafe.Pointer(&paint)))
				bounds := desktopMarkerRect{right: markerWidth, bottom: markerHeight}
				fill.Call(dc, uintptr(unsafe.Pointer(&bounds)), brush)
				endPaint.Call(hwnd, uintptr(unsafe.Pointer(&paint)))
				return 0
			case 0x0002: // WM_DESTROY
				killTimer.Call(hwnd, 1)
				quit.Call(0)
				return 0
			}
			value, _, _ := defaultProc.Call(hwnd, uintptr(msg), wp, lp)
			return value
		})
		class := struct {
			style                              uint32
			proc                               uintptr
			classExtra, windowExtra            int32
			instance, icon, cursor, background uintptr
			menu, name                         *uint16
		}{instance: instance, proc: callback, name: name}
		registered, _, _ := user.NewProc("RegisterClassW").Call(uintptr(unsafe.Pointer(&class)))
		if registered == 0 {
			ready <- 0
			return
		}
		defer user.NewProc("UnregisterClassW").Call(uintptr(unsafe.Pointer(name)), instance)
		// WS_EX_NOACTIVATE | WS_EX_TOOLWINDOW | WS_EX_TOPMOST, WS_POPUP.
		hwnd, _, _ := user.NewProc("CreateWindowExW").Call(0x08000088, uintptr(unsafe.Pointer(name)), uintptr(unsafe.Pointer(name)),
			0x80000000, uintptr(x), uintptr(y), markerWidth, markerHeight, 0, 0, instance, 0)
		if hwnd == 0 {
			ready <- 0
			return
		}
		user.NewProc("ShowWindow").Call(hwnd, 4) // SW_SHOWNOACTIVATE
		user.NewProc("SetTimer").Call(hwnd, 1, 10, 0)
		user.NewProc("UpdateWindow").Call(hwnd)
		ready <- hwnd
		getMessage := user.NewProc("GetMessageW")
		dispatch := user.NewProc("DispatchMessageW")
		var message struct {
			hwnd           uintptr
			message        uint32
			wp, lp         uintptr
			time           uint32
			pointX, pointY int32
			private        uint32
		}
		for {
			ok, _, _ := getMessage.Call(uintptr(unsafe.Pointer(&message)), 0, 0, 0)
			if int32(ok) <= 0 {
				return
			}
			dispatch.Call(uintptr(unsafe.Pointer(&message)))
		}
	}()
	hwnd := <-ready
	if hwnd == 0 {
		return nil, fmt.Errorf("Windows feedback marker window could not be created")
	}
	marker.close = func() {
		user.NewProc("PostMessageW").Call(hwnd, 0x0010, 0, 0) // WM_CLOSE
		<-done
	}
	return marker, nil
}
