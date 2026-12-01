package host

import (
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	waylandVirtualWidth  = 1920
	waylandVirtualHeight = 1080
)

func openWaylandVideoInput(ctx, lifetime context.Context, profile desktopVideoProfile) (desktopVideoInput, error) {
	gst, err := exec.LookPath("gst-launch-1.0")
	if err != nil {
		return desktopVideoInput{}, errors.New("Wayland 接管需要安装 GStreamer 和 PipeWire 插件")
	}
	portal, err := activeWaylandPortal(ctx, lifetime)
	if err != nil {
		return desktopVideoInput{}, err
	}
	input, err := portal.openVideoInput(ctx, gst, profile)
	if lifetime.Done() == nil {
		if err != nil {
			portal.close()
		} else {
			closeVideo := input.Close
			input.Close = func() {
				closeVideo()
				portal.close()
			}
		}
	}
	return input, err
}

func waylandRawSize(width, height int, profile desktopVideoProfile) (int, int) {
	outW, outH := min(width, profile.Width), min(height, profile.Height)
	if outW*height > outH*width {
		outW = outH * width / height
	} else {
		outH = outW * height / width
	}
	// GStreamer pads each I420 plane to a four-byte stride. An eight-pixel
	// aligned width and even height make every plane contiguous for rawvideo.
	return max(8, outW/8*8), max(2, outH/2*2)
}

func (p *waylandPortal) openVideoInput(ctx context.Context, gst string, profile desktopVideoProfile) (desktopVideoInput, error) {
	if err := p.contextError(ctx); err != nil {
		return desktopVideoInput{}, err
	}
	request, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	stopRequest := context.AfterFunc(p.ctx, cancel)
	defer stopRequest()
	var remote dbus.UnixFD
	if err := p.desktop.CallWithContext(request, desktopPortalCast+".OpenPipeWireRemote", 0, p.handle, portalNoOptions).Store(&remote); err != nil {
		if contextErr := p.contextError(ctx); contextErr != nil {
			return desktopVideoInput{}, contextErr
		}
		var portalErr dbus.Error
		// The portal can reject an expired handle before its Closed signal arrives.
		if errors.As(err, &portalErr) && portalErr.Name == "org.freedesktop.DBus.Error.AccessDenied" && portalErr.Error() == "Invalid session" {
			p.cancel(errWaylandSessionEnded)
			return desktopVideoInput{}, errWaylandSessionEnded
		}
		return desktopVideoInput{}, fmt.Errorf("无法打开 Wayland 桌面的 PipeWire 连接：%w", err)
	}
	pipewireFD := os.NewFile(uintptr(remote), "pipewire-remote")
	if pipewireFD == nil {
		return desktopVideoInput{}, errors.New("Wayland 门户未返回有效的 PipeWire 描述符")
	}
	defer pipewireFD.Close()
	reader, writer, err := os.Pipe()
	if err != nil {
		return desktopVideoInput{}, err
	}
	defer writer.Close()
	width, height := waylandRawSize(p.bounds.Dx(), p.bounds.Dy(), profile)
	dims := fmt.Sprintf("%dx%d", width, height)
	fps := strconv.Itoa(profile.FPS)
	variableRate := profile.FPS == 60
	keepalive := "keepalive-time=50"
	rate := []string{"videorate", "skip-to-first=true", "max-rate=" + fps}
	if variableRate {
		// Forward fresh frames up to the target rate and keep an idle stream alive.
		// Resampling to constant 60 inserts stale frames and delays the next update.
		keepalive = "keepalive-time=250"
		rate = append(rate, "drop-only=true")
	}
	caps := fmt.Sprintf("video/x-raw,format=I420,width=%d,height=%d,framerate=%s/1,pixel-aspect-ratio=1/1", width, height, fps)
	target := "path=" + strconv.FormatUint(uint64(p.node), 10)
	if p.serial != 0 {
		target = "target-object=" + strconv.FormatUint(p.serial, 10)
	}
	process, stop := context.WithCancel(p.ctx)
	args := []string{"-q", "pipewiresrc", "fd=3", target, "do-timestamp=true", keepalive, "!"}
	if p.fixVirtualMode {
		// Mutter creates a virtual monitor at the source's negotiated mode.
		// Keep this mode constant while the encoder changes its output size.
		args = append(args, fmt.Sprintf("video/x-raw,width=%d,height=%d", p.bounds.Dx(), p.bounds.Dy()), "!")
	}
	args = append(args, "queue", "max-size-buffers=1", "max-size-bytes=0", "max-size-time=0", "leaky=downstream", "!")
	args = append(args, rate...)
	args = append(args, "!", "videoconvertscale", "n-threads=2", "add-borders=false", "!",
		caps, "!", "fdsink", "fd=1", "sync=false")
	cmd := exec.CommandContext(process, gst, args...)
	cmd.ExtraFiles = []*os.File{pipewireFD}
	cmd.Stdout = writer
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		stop()
		reader.Close()
		return desktopVideoInput{}, fmt.Errorf("无法启动 Wayland PipeWire 采集：%w", err)
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	var once sync.Once
	closeInput := func() {
		once.Do(func() {
			stop()
			reader.Close()
			<-done
			if p.ctx.Err() != nil {
				p.close()
			}
		})
	}
	return desktopVideoInput{
		Args:   []string{"-f", "rawvideo", "-pixel_format", "yuv420p", "-video_size", dims, "-framerate", fps, "-i", "pipe:0"},
		Reader: reader, Bounds: p.bounds, Size: image.Pt(width, height), VariableFrameRate: variableRate,
		Mouse: p.mouse, Keyboard: p.keyboard, Close: closeInput,
		SessionError: func() error { return p.contextError(ctx) },
	}, nil
}

func (p *waylandPortal) notify(ctx context.Context, method string, flags dbus.Flags, args ...any) error {
	call := append([]any{p.handle, portalNoOptions}, args...)
	return p.desktop.CallWithContext(ctx, desktopPortalRemote+"."+method, flags, call...).Err
}

func (p *waylandPortal) click(ctx context.Context, button int32) error {
	if err := p.button(ctx, button, 1); err != nil {
		return err
	}
	return p.button(ctx, button, 0)
}

func (p *waylandPortal) button(ctx context.Context, button int32, state uint32) error {
	if err := p.notify(ctx, "NotifyPointerButton", 0, button, state); err != nil {
		return err
	}
	if state == 1 {
		p.buttons[button] = true
	} else {
		delete(p.buttons, button)
	}
	return nil
}

func (p *waylandPortal) mouse(ctx context.Context, req MouseRequest) (MouseResult, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.ctx.Err(); err != nil {
		return MouseResult{}, err
	}
	if req.Action == "position" {
		return MouseResult{Action: req.Action, CursorX: p.mouseX, CursorY: p.mouseY}, nil
	}
	if req.X < 0 || req.Y < 0 || req.X >= p.bounds.Dx() || req.Y >= p.bounds.Dy() {
		return MouseResult{}, errors.New("Wayland 桌面坐标超出范围")
	}
	input, cancel := context.WithTimeout(ctx, 750*time.Millisecond)
	defer cancel()
	flags := dbus.Flags(0)
	if req.Action == "move" {
		flags = dbus.FlagNoReplyExpected
	}
	if err := p.notify(input, "NotifyPointerMotionAbsolute", flags, p.node, float64(req.X), float64(req.Y)); err != nil {
		return MouseResult{}, err
	}
	p.mouseX, p.mouseY = req.X, req.Y
	button := int32(0x110) // Linux evdev BTN_LEFT.
	switch req.Button {
	case "right":
		button = 0x111
	case "middle":
		button = 0x112
	}
	var err error
	switch req.Action {
	case "move":
	case "down":
		err = p.button(input, button, 1)
	case "up":
		err = p.button(input, button, 0)
	case "click":
		err = p.click(input, button)
	case "double_click":
		if err := p.click(input, button); err != nil {
			return MouseResult{}, err
		}
		tick := time.NewTimer(25 * time.Millisecond)
		defer tick.Stop()
		select {
		case <-input.Done():
			return MouseResult{}, input.Err()
		case <-tick.C:
			err = p.click(input, button)
		}
	case "right_click":
		err = p.click(input, 0x111)
	case "middle_click":
		err = p.click(input, 0x112)
	case "scroll":
		if vertical := linuxScrollSteps(req.DeltaY); vertical != 0 {
			err = p.notify(input, "NotifyPointerAxisDiscrete", 0, uint32(0), int32(-vertical))
		}
		if horizontal := linuxScrollSteps(req.DeltaX); err == nil && horizontal != 0 {
			err = p.notify(input, "NotifyPointerAxisDiscrete", 0, uint32(1), int32(horizontal))
		}
	default:
		err = errors.New("不支持的 Wayland 鼠标输入")
	}
	return MouseResult{Action: req.Action, CursorX: req.X, CursorY: req.Y}, err
}

func (p *waylandPortal) key(ctx context.Context, sym int32, state uint32) error {
	if err := p.notify(ctx, "NotifyKeyboardKeysym", 0, sym, state); err != nil {
		return err
	}
	if state == 1 {
		p.keys[sym] = true
	} else {
		delete(p.keys, sym)
	}
	return nil
}

func (p *waylandPortal) keyboard(ctx context.Context, req KeyboardRequest) (KeyboardResult, error) {
	symbols, err := linuxKeyboardSymbols(req)
	if err != nil {
		return KeyboardResult{}, err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := p.ctx.Err(); err != nil {
		return KeyboardResult{}, err
	}
	input, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if req.Action == "type" {
		for _, sym := range symbols {
			if err := p.key(input, int32(sym), 1); err != nil {
				return KeyboardResult{}, err
			}
			if err := p.key(input, int32(sym), 0); err != nil {
				return KeyboardResult{}, err
			}
		}
		return KeyboardResult{Action: req.Action, Detail: strconv.Itoa(len(symbols)) + " 字符"}, nil
	}
	pressed := make([]int32, 0, len(symbols))
	if req.Action != "up" {
		for _, sym := range symbols {
			if p.keys[int32(sym)] {
				continue
			}
			if err := p.key(input, int32(sym), 1); err != nil {
				p.releaseKeys(pressed)
				return KeyboardResult{}, err
			}
			pressed = append(pressed, int32(sym))
		}
	}
	switch req.Action {
	case "press":
		return KeyboardResult{Action: req.Action, Detail: req.Key}, p.releaseKeys(pressed)
	case "up":
		for i := len(symbols) - 1; i >= 0; i-- {
			if err := p.key(input, int32(symbols[i]), 0); err != nil {
				return KeyboardResult{}, err
			}
		}
	}
	return KeyboardResult{Action: req.Action, Detail: req.Key}, nil
}

func (p *waylandPortal) releaseKeys(pressed []int32) error {
	ctx, cancel := context.WithTimeout(context.Background(), 350*time.Millisecond)
	defer cancel()
	var first error
	for i := len(pressed) - 1; i >= 0; i-- {
		if err := p.key(ctx, pressed[i], 0); first == nil && err != nil {
			first = err
		}
	}
	return first
}
