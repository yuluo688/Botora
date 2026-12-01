package host

import (
	"context"
	"errors"
	"image"
	"os"
	"os/exec"
	"slices"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"github.com/jezek/xgb"
	"github.com/jezek/xgb/xproto"
)

func TestWaylandClosedPortalRequiresNewTakeover(t *testing.T) {
	lifetime, cancelLifetime := context.WithCancel(t.Context())
	defer cancelLifetime()
	active, end := context.WithCancelCause(lifetime)
	defer end(nil)
	portal := &waylandPortal{ctx: active, cancel: end}
	current := &waylandPortalSetup{done: make(chan struct{}), portal: portal}
	close(current.done)
	waylandViewers.Store(lifetime.Done(), current)
	defer waylandViewers.Delete(lifetime.Done())

	if got, err := activeWaylandPortal(t.Context(), lifetime); err != nil || got != portal {
		t.Fatalf("reuse live portal = %p, %v; want %p", got, err, portal)
	}
	end(errWaylandSessionEnded)
	if got, err := activeWaylandPortal(t.Context(), lifetime); got != nil || !errors.Is(err, ErrDesktopConsent) {
		t.Fatalf("reuse ended portal = %p, %v; want desktop consent error", got, err)
	}

	request, cancelRequest := context.WithCancel(t.Context())
	cancelRequest()
	if _, err := activeWaylandPortal(request, lifetime); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled encoder request = %v", err)
	}
	cancelLifetime()
	if _, err := activeWaylandPortal(t.Context(), lifetime); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled viewer = %v", err)
	}
}

func TestWaylandPortalStreamMetadata(t *testing.T) {
	if _, _, err := waylandStreamInfo(nil); err == nil {
		t.Fatal("accepted a portal response without streams")
	}
	// godbus decodes the structs in a(ua{sv}) and (ii) as slices of interfaces.
	properties := map[string]dbus.Variant{
		"size": dbus.MakeVariant([]any{int32(1920), int32(1080)}),
	}
	streams := dbus.MakeVariant([][]any{{uint32(55), properties}})
	stream, bounds, err := waylandStreamInfo(map[string]dbus.Variant{"streams": streams})
	if err != nil || stream.Node != 55 || bounds != image.Rect(0, 0, 1920, 1080) {
		t.Fatalf("stream: %+v, bounds: %v, err: %v", stream, bounds, err)
	}
	delete(properties, "size")
	if _, _, err := waylandStreamInfo(map[string]dbus.Variant{"streams": streams}); err == nil {
		t.Fatal("accepted a stream without compositor coordinates")
	}
	properties["source_type"] = dbus.MakeVariant(portalVirtual)
	stream, bounds, err = waylandStreamInfo(map[string]dbus.Variant{"streams": streams})
	if err != nil || stream.Node != 55 || !bounds.Empty() {
		t.Fatalf("virtual stream awaiting mode negotiation: %+v, bounds: %v, err: %v", stream, bounds, err)
	}
	properties["logical_size"] = dbus.MakeVariant([]any{int32(960), int32(540)})
	_, bounds, err = waylandStreamInfo(map[string]dbus.Variant{"streams": streams})
	if err != nil || bounds != image.Rect(0, 0, 960, 540) {
		t.Fatalf("virtual stream with a compositor size: bounds: %v, err: %v", bounds, err)
	}
	properties["logical_size"] = dbus.MakeVariant([]any{int32(0), int32(540)})
	if _, _, err := waylandStreamInfo(map[string]dbus.Variant{"streams": streams}); err == nil {
		t.Fatal("accepted invalid compositor coordinates for a virtual stream")
	}
}

func TestWaylandRawVideoSize(t *testing.T) {
	profile := desktopVideoProfile{Width: 1280, Height: 720, FPS: 30}
	if w, h := waylandRawSize(1920, 1080, profile); w != 1280 || h != 720 {
		t.Fatalf("16:9 output = %dx%d", w, h)
	}
	if w, h := waylandRawSize(1920, 1200, profile); w != 1152 || h != 720 {
		t.Fatalf("16:10 output = %dx%d", w, h)
	}
	if w, h := waylandRawSize(1023, 999, profile); w != 736 || h != 720 {
		t.Fatalf("odd-size output = %dx%d", w, h)
	}
}

func TestLinuxDesktopWithoutDisplay(t *testing.T) {
	for _, name := range []string{"DISPLAY", "WAYLAND_DISPLAY", "WAYLAND_SOCKET", "XDG_SESSION_TYPE"} {
		t.Setenv(name, "")
	}
	if err := checkDesktopTakeoverPlatform(t.Context()); err == nil {
		t.Fatal("enabled takeover on a server without a display")
	}
}

func TestX11DesktopTakeoverDisplay(t *testing.T) {
	display := os.Getenv("BOTORA_TEST_X11_DESKTOP")
	if display == "" {
		t.Skip("set BOTORA_TEST_X11_DESKTOP to an isolated Xvfb display")
	}
	t.Setenv("DISPLAY", display)
	t.Setenv("WAYLAND_DISPLAY", "")
	t.Setenv("XDG_SESSION_TYPE", "x11")
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	if err := checkDesktopTakeoverPlatform(ctx); err != nil {
		t.Fatal(err)
	}
	source, err := openDesktopVideoInput(ctx, desktopVideoProfile{Width: 1920, Height: 1080, FPS: 30})
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	if source.Bounds.Dx() < 101 || source.Bounds.Dy() < 101 {
		t.Fatalf("unexpected capture size %v", source.Bounds)
	}
	args := append([]string{"-hide_banner", "-loglevel", "error"}, source.Args...)
	args = append(args, "-frames:v", "1", "-f", "null", "-")
	if out, err := exec.CommandContext(ctx, ffmpeg, args...).CombinedOutput(); err != nil {
		t.Fatalf("XCB desktop capture: %v, %s", err, out)
	}
	video, err := OpenDesktopVideo(ctx, 1)
	if err != nil {
		t.Fatalf("Botora desktop video: %v", err)
	}
	for range 3 {
		if unit, err := video.Next(); err != nil || len(unit) == 0 {
			video.Close()
			t.Fatalf("H.264 frame = %d bytes, %v", len(unit), err)
		}
	}
	t.Logf("H.264 source opened at %v, %d FPS, %s", video.Bounds, video.FPS, video.Encoder)
	video.Close()

	observer, err := xgb.NewConnDisplay(display)
	if err != nil {
		t.Fatal(err)
	}
	defer observer.Close()
	root := xproto.Setup(observer).DefaultScreen(observer).Root
	query := func() *xproto.QueryPointerReply {
		t.Helper()
		reply, err := xproto.QueryPointer(observer, root).Reply()
		if err != nil {
			t.Fatal(err)
		}
		return reply
	}
	if _, err := source.Mouse(ctx, MouseRequest{Action: "down", X: 100, Y: 100}); err != nil {
		t.Fatal(err)
	}
	pos, err := source.Mouse(ctx, MouseRequest{Action: "position"})
	if err != nil || pos.CursorX != 100 || pos.CursorY != 100 {
		t.Fatalf("XTEST pointer = %+v, %v", pos, err)
	}
	if query().Mask&xproto.KeyButMaskButton1 == 0 {
		t.Fatal("XTEST did not press the mouse button")
	}
	var motion [64]time.Duration
	for i := range motion {
		start := time.Now()
		if _, err := source.Mouse(ctx, MouseRequest{Action: "move", X: 60 + i%32, Y: 80}); err != nil {
			t.Fatal(err)
		}
		pointer, err := source.Mouse(ctx, MouseRequest{Action: "position"})
		if err != nil || pointer.CursorX != 60+i%32 || pointer.CursorY != 80 {
			t.Fatalf("XTEST pointer acknowledgement: %+v, %v", pointer, err)
		}
		motion[i] = time.Since(start)
	}
	slices.Sort(motion[:])
	t.Logf("XTEST motion and X server confirmation over 64 samples: median %s, p95 %s", motion[31], motion[60])
	if _, err := source.Keyboard(ctx, KeyboardRequest{Action: "down", Key: "Ctrl"}); err != nil {
		t.Fatal(err)
	}
	if _, err := source.Mouse(ctx, MouseRequest{Action: "position"}); err != nil {
		t.Fatal(err)
	}
	if query().Mask&xproto.KeyButMaskControl == 0 {
		t.Fatal("XTEST did not press Ctrl")
	}
	source.Close()
	if query().Mask&(xproto.KeyButMaskButton1|xproto.KeyButMaskControl) != 0 {
		t.Fatal("closing the capture left the key or mouse button held")
	}
	jpegControl, err := openDesktopJPEGControl(ctx)
	if err != nil {
		t.Fatalf("XTEST compatibility control: %v", err)
	}
	defer jpegControl.Close()
	if _, err := jpegControl.Mouse(ctx, MouseRequest{Action: "move", X: 72, Y: 88}); err != nil {
		t.Fatal(err)
	}
	pointer, err := jpegControl.Mouse(ctx, MouseRequest{Action: "position"})
	if err != nil || pointer.CursorX != 72 || pointer.CursorY != 88 {
		t.Fatalf("JPEG compatibility pointer: %+v, %v", pointer, err)
	}
}
