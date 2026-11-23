//go:build windows

package browser

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/chromedp/chromedp"
)

func TestNativeWorkspaceKeepsRenderingWithoutDesktopInput(t *testing.T) {
	if os.Getenv("BOTHUB_E2E") != "1" {
		t.Skip("requires Chromium")
	}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `<title>Native fixture</title><main style="background:#a4d9ff;padding:40px"><p>ready</p><button onclick="document.querySelector('p').textContent='clicked';window.popupOpened=!!window.open('/popup','native-popup','width=640,height=480')">Popup</button></main>`)
	}))
	defer site.Close()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "bots", "b1"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "bots", "b2"), 0700); err != nil {
		t.Fatal(err)
	}
	m := New(t.Context(), os.Getenv("BOTHUB_BROWSER_EXECUTABLE"), "unused", time.Second)
	defer m.Close()
	profiles, err := NewDirectWorkspaceProfiles(t.Context(), dir, os.Getenv("BOTHUB_BROWSER_EXECUTABLE"), "unused", m)
	if err != nil {
		t.Fatal(err)
	}
	defer profiles.Close()
	s, err := profiles.OpenWorkspace(t.Context(), "b1", site.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Finish()
	pid := chromedp.FromContext(s.ctx).Browser.Process().Pid
	checkPage := func() {
		t.Helper()
		value, err := s.EvaluateWorkspace(t.Context(), `({visible:document.visibilityState,focused:document.hasFocus(),ownWebdriver:Object.hasOwn(navigator,'webdriver')})`)
		if err != nil {
			t.Fatal(err)
		}
		facts := value.(map[string]any)
		if facts["visible"] != "visible" || facts["focused"] != true || facts["ownWebdriver"] != false {
			t.Fatal("native rendering/focus unavailable or navigator overridden", facts)
		}
	}
	checkPage()
	cast, err := s.Start(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Stop(cast)
	select {
	case frame := <-cast.Frames:
		data, err := base64.StdEncoding.DecodeString(frame.JPEG)
		if err != nil || len(data) < 1000 || frame.CSSWidth != PublicWidth || frame.CSSHeight != PublicHeight {
			t.Fatal("native screencast unavailable", err)
		}
		img, err := jpeg.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		c := img.At(80, 40)
		r, g, b, _ := c.RGBA()
		t.Logf("native frame pixel(80,40) rgba8=(%d,%d,%d) len=%d", r>>8, g>>8, b>>8, len(data))
		if (r>>8) < 20 && (g>>8) < 20 && (b>>8) < 20 {
			t.Fatalf("native screencast rendered solid black frame: (%d,%d,%d)", r>>8, g>>8, b>>8)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("native screencast did not produce a frame")
	}
	view, err := s.ObserveWorkspace(t.Context())
	if err != nil || len(view.Elements) != 1 {
		t.Fatal(view, err)
	}
	if err := s.ClickWorkspace(t.Context(), view.Elements[0].X, view.Elements[0].Y); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		tabs, err := s.WorkspaceTabs(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if len(tabs) == 2 {
			break
		}
		if time.Now().After(deadline) {
			facts, _ := s.EvaluateWorkspace(t.Context(), `({text:document.querySelector('p').textContent,opened:window.popupOpened,activation:navigator.userActivation.hasBeenActive,focus:document.hasFocus()})`)
			infos, _ := workspaceTargets(t.Context(), s.workspaceGroup.root)
			var targets []string
			for _, info := range infos {
				targets = append(targets, info.Type+":"+info.URL)
			}
			t.Fatalf("native popup unavailable: facts=%v targets=%v", facts, targets)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err := s.ActivateWorkspace(t.Context()); err != nil {
		t.Fatal(err)
	}
	// More than the callback table's capacity: window maintenance must reuse
	// its callback, including when new native popup windows are created.
	for i := 0; i < 2200; i++ {
		if err := prepareNativeWindows(pid); err != nil {
			t.Fatal(err)
		}
	}
	checked := 0
	getAlpha := nativeUser32.NewProc("GetLayeredWindowAttributes")
	callback := syscall.NewCallback(func(hwnd, unused uintptr) uintptr {
		var owner uint32
		nativeOwner.Call(hwnd, uintptr(unsafe.Pointer(&owner)))
		var cls [128]uint16
		nativeClass.Call(hwnd, uintptr(unsafe.Pointer(&cls[0])), uintptr(len(cls)))
		if owner != uint32(pid) || syscall.UTF16ToString(cls[:]) != "Chrome_WidgetWin_1" {
			return 1
		}
		var rect struct{ Left, Top, Right, Bottom int32 }
		nativeRect.Call(hwnd, uintptr(unsafe.Pointer(&rect)))
		if rect.Right-rect.Left < 200 || rect.Bottom-rect.Top < 100 {
			return 1
		}
		checked++
		index := int32(-20)
		style, _, _ := nativeGetStyle.Call(hwnd, uintptr(index))
		enabled, _, _ := nativeIsEnabled.Call(hwnd)
		var alpha byte = 255
		var key, flags uint32
		ok, _, _ := getAlpha.Call(hwnd, uintptr(unsafe.Pointer(&key)), uintptr(unsafe.Pointer(&alpha)), uintptr(unsafe.Pointer(&flags)))
		if style&0x080800a0 != 0x080800a0 || style&0x40000 != 0 || enabled != 0 || ok == 0 || alpha != 0 {
			t.Errorf("owned native window accepts desktop input or is not transparent: style=%x enabled=%d alpha=%d", style, enabled, alpha)
		}
		return 1
	})
	nativeEnum.Call(callback, 0)
	if checked < 2 {
		t.Fatal("native main and popup windows were not checked", checked)
	}
	// Verify actual OS hit testing as well as disabled HWNDs and transparency.
	fromPoint := nativeUser32.NewProc("WindowFromPoint")
	var hit uintptr
	if unsafe.Sizeof(uintptr(0)) == 8 {
		point := uint64(50) | uint64(50)<<32
		hit, _, _ = fromPoint.Call(uintptr(point))
	} else {
		hit, _, _ = fromPoint.Call(50, 50)
	}
	var hitOwner uint32
	nativeOwner.Call(hit, uintptr(unsafe.Pointer(&hitOwner)))
	if hitOwner == uint32(pid) {
		t.Fatal("transparent native window intercepted desktop mouse input")
	}
	checkPage()
	second, err := profiles.OpenWorkspace(t.Context(), "b2", site.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Finish()
	secondPID := chromedp.FromContext(second.ctx).Browser.Process().Pid
	for i := 0; i < 3; i++ {
		if err := s.ActivateWorkspace(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := second.ActivateWorkspace(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	// Noninteractive Windows sessions can start with no foreground window at
	// all. There is then no user target to restore; do not focus an arbitrary
	// application just to make this assertion possible.
	nativeForegroundState.Lock()
	available := false
	for _, hwnd := range nativeForegroundState.windows {
		if nativeUserForegroundWindow(hwnd) {
			available = true
			break
		}
	}
	nativeForegroundState.Unlock()
	if !available {
		t.Log("no unrelated foreground window available; verified rendering, desktop input isolation, popup and two Bot sessions")
		return
	}
	deadline = time.Now().Add(time.Second)
	for {
		foreground, _, _ := nativeForeground.Call()
		var owner uint32
		nativeOwner.Call(foreground, uintptr(unsafe.Pointer(&owner)))
		if owner != uint32(pid) && owner != uint32(secondPID) {
			break
		}
		if time.Now().After(deadline) {
			nativeForegroundState.Lock()
			var previousOwners []uint32
			for _, hwnd := range nativeForegroundState.windows {
				var process uint32
				nativeOwner.Call(hwnd, uintptr(unsafe.Pointer(&process)))
				previousOwners = append(previousOwners, process)
			}
			nativeForegroundState.Unlock()
			t.Fatalf("native browser retained desktop foreground: owner=%d previous=%v", owner, previousOwners)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
