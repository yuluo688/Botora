package host

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"math"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"botora/internal/browser"
)

const (
	HostScreenTarget        = "host-desktop"
	maxConsecutiveCastFails = 10
)

// ScreenCast streams periodic desktop frames and translates remote viewer input into
// host mouse and keyboard actions.
type ScreenCast struct {
	Frames chan *browser.Frame
	done   chan struct{}
	cancel context.CancelFunc
	ctx    context.Context
	jpeg   chan struct{}
	start  sync.Once
	latest atomic.Uint64
	vp     uint64

	inputMu       sync.Mutex
	mu            sync.Mutex
	originX       int
	originY       int
	capW          int
	capH          int
	pointer       bool
	pointerButton string
	pointerX      int
	pointerY      int
	err           error
	video         *DesktopVideo
	jpegInput     *desktopVideoInput
}

func (c *ScreenCast) Done() <-chan struct{} { return c.done }

func (c *ScreenCast) Err() error {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

func (c *ScreenCast) setErr(err error) {
	if c == nil || err == nil {
		return
	}
	c.mu.Lock()
	if c.err == nil {
		c.err = err
	}
	c.mu.Unlock()
}

func (c *ScreenCast) Stop() {
	if c == nil {
		return
	}
	c.cancel()
	c.inputMu.Lock()
	c.releasePointer()
	c.inputMu.Unlock()
	<-c.done
}

func captureHostCastFrame(ctx context.Context) (CaptureScreenResult, error) {
	return CaptureScreen(ctx, CaptureScreenRequest{
		MaxWidth:      1280,
		Quality:       68,
		IncludeCursor: false,
	})
}

func newScreenCast(ctx context.Context, viewport uint64) *ScreenCast {
	c, cancel := context.WithCancel(ctx)
	return &ScreenCast{Frames: make(chan *browser.Frame, 1), done: make(chan struct{}),
		ctx: c, cancel: cancel, jpeg: make(chan struct{}), vp: viewport}
}

// StartScreenCastDeferred waits for the viewer to negotiate video or request JPEG.
func StartScreenCastDeferred(ctx context.Context, viewport uint64) *ScreenCast {
	cast := newScreenCast(ctx, viewport)
	go func() {
		select {
		case <-cast.ctx.Done():
			close(cast.done)
		case <-cast.jpeg:
			if preferDesktopJPEGInput() {
				cast.runDesktopJPEG()
			} else {
				cast.run(cast.ctx, nil)
			}
		}
	}()
	return cast
}

func (c *ScreenCast) Context() context.Context { return c.ctx }

func (c *ScreenCast) EnableJPEG() {
	c.start.Do(func() { close(c.jpeg) })
}

func (c *ScreenCast) AttachVideo(video *DesktopVideo) (*browser.Frame, error) {
	c.inputMu.Lock()
	defer c.inputMu.Unlock()
	if c.ctx.Err() != nil || closedSignal(c.jpeg) || c.video != nil {
		return nil, errors.New("电脑桌面视频会话已变化")
	}
	c.video = video
	return c.geometryFrame(video.Bounds, video.Bounds.Dx(), video.Bounds.Dy()), nil
}

func (c *ScreenCast) DetachVideo(video *DesktopVideo) {
	c.inputMu.Lock()
	defer c.inputMu.Unlock()
	if c.video == video {
		c.releasePointer()
		c.video = nil
		c.mu.Lock()
		c.originX, c.originY, c.capW, c.capH = 0, 0, 0, 0
		c.vp++
		c.mu.Unlock()
	}
}

func closedSignal(ch <-chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// geometryFrame updates the input viewport only when desktop coordinates change.
func (c *ScreenCast) geometryFrame(bounds image.Rectangle, width, height int) *browser.Frame {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.capW != 0 && (c.originX != bounds.Min.X || c.originY != bounds.Min.Y ||
		c.capW != bounds.Dx() || c.capH != bounds.Dy()) {
		c.vp++
	}
	c.originX, c.originY, c.capW, c.capH = bounds.Min.X, bounds.Min.Y, bounds.Dx(), bounds.Dy()
	return &browser.Frame{ID: c.latest.Add(1), Navigation: 1, Viewport: c.vp, Target: HostScreenTarget,
		Width: width, Height: height, CSSWidth: bounds.Dx(), CSSHeight: bounds.Dy()}
}

func (c *ScreenCast) jpegFrame(res CaptureScreenResult) *browser.Frame {
	f := c.geometryFrame(image.Rect(res.OriginX, res.OriginY, res.OriginX+res.CaptureWidth, res.OriginY+res.CaptureHeight),
		res.ImageWidth, res.ImageHeight)
	f.JPEG = base64.StdEncoding.EncodeToString(res.JPEG)
	return f
}

// StartScreenCastChecked verifies that host desktop capture works, emits the
// initial frame immediately, and streams subsequent changes.
func StartScreenCastChecked(ctx context.Context, viewport uint64) (*ScreenCast, error) {
	first, err := captureHostCastFrame(ctx)
	if err != nil {
		return nil, err
	}
	cast := newScreenCast(ctx, viewport)
	cast.EnableJPEG()
	cast.Frames <- cast.jpegFrame(first)
	go cast.run(cast.ctx, first.JPEG)
	return cast, nil
}

// StartScreenCast begins streaming the primary host display at low bandwidth.
func StartScreenCast(ctx context.Context, viewport uint64) *ScreenCast {
	cast, err := StartScreenCastChecked(ctx, viewport)
	if err == nil {
		return cast
	}
	c, cancel := context.WithCancel(ctx)
	cancel()
	closed := &ScreenCast{
		Frames: make(chan *browser.Frame, 1),
		done:   make(chan struct{}),
		cancel: cancel,
		vp:     viewport,
		err:    err,
	}
	_ = c
	close(closed.done)
	return closed
}

func (cast *ScreenCast) run(c context.Context, lastJPEG []byte) {
	defer close(cast.done)
	// Connect XTEST for the compatibility viewer without spawning an encoder.
	if input, err := openDesktopJPEGControl(c); err == nil && input.Close != nil {
		defer cast.useJPEGInput(&input)()
	}
	consecutiveFails := 0
	tick := time.NewTicker(140 * time.Millisecond)
	defer tick.Stop()
	for c.Err() == nil {
		if lastJPEG != nil || consecutiveFails > 0 {
			select {
			case <-c.Done():
				return
			case <-tick.C:
			}
		}
		res, err := captureHostCastFrame(c)
		if err != nil {
			if c.Err() != nil {
				return
			}
			consecutiveFails++
			if consecutiveFails >= maxConsecutiveCastFails {
				cast.setErr(err)
				return
			}
			continue
		}
		consecutiveFails = 0
		cast.mu.Lock()
		moved := cast.originX != res.OriginX || cast.originY != res.OriginY ||
			cast.capW != res.CaptureWidth || cast.capH != res.CaptureHeight
		cast.mu.Unlock()

		if moved || !bytes.Equal(res.JPEG, lastJPEG) {
			lastJPEG = res.JPEG
			f := cast.jpegFrame(res)
			select {
			case <-cast.Frames:
			default:
			}
			cast.Frames <- f
		}
	}
}

func (c *ScreenCast) useJPEGInput(input *desktopVideoInput) func() {
	c.inputMu.Lock()
	c.jpegInput = input
	c.inputMu.Unlock()
	return func() {
		c.inputMu.Lock()
		c.releasePointer()
		c.jpegInput = nil
		c.inputMu.Unlock()
		input.close()
	}
}

func (c *ScreenCast) mouse(ctx context.Context, req MouseRequest) (MouseResult, error) {
	if c.video != nil && c.video.input.Mouse != nil {
		return c.video.input.Mouse(ctx, req)
	}
	if c.jpegInput != nil && c.jpegInput.Mouse != nil {
		return c.jpegInput.Mouse(ctx, req)
	}
	return MouseControl(ctx, req)
}

func (c *ScreenCast) keyboard(ctx context.Context, req KeyboardRequest) (KeyboardResult, error) {
	if c.video != nil && c.video.input.Keyboard != nil {
		return c.video.input.Keyboard(ctx, req)
	}
	if c.jpegInput != nil && c.jpegInput.Keyboard != nil {
		return c.jpegInput.Keyboard(ctx, req)
	}
	return KeyboardControl(ctx, req)
}

func (c *ScreenCast) releasePointer() {
	if c.pointer {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_, _ = c.mouse(ctx, MouseRequest{Action: "up", Button: c.pointerButton, X: c.pointerX, Y: c.pointerY})
		c.pointer = false
		c.pointerButton = ""
	}
}

func normalizeCastButton(button string) string {
	switch button {
	case "right", "middle":
		return button
	default:
		return "left"
	}
}

// ApplyScreenInput translates a remote viewer input packet onto the host desktop.
func (c *ScreenCast) Apply(ctx context.Context, in browser.Input) error {
	if c == nil {
		return errors.New("桌面控制画面未就绪")
	}
	c.inputMu.Lock()
	defer c.inputMu.Unlock()
	if in.Kind == "cancel" {
		c.releasePointer()
		return nil
	}
	c.mu.Lock()
	ox, oy, cw, ch, vp, latest := c.originX, c.originY, c.capW, c.capH, c.vp, c.latest.Load()
	c.mu.Unlock()
	if ctx.Err() != nil || in.Target != HostScreenTarget || in.FrameID == 0 || in.FrameID > latest || in.Navigation != 1 || in.Viewport != vp {
		return errors.New("桌面画面已更新，请重试")
	}
	if math.IsNaN(in.X) || math.IsNaN(in.Y) || math.IsNaN(in.Delta) || math.Abs(in.Delta) > 1200 ||
		len(in.Text) > 512 || !utf8.ValidString(in.Text) || hasNulRune(in.Text) || len(in.Key) > 96 {
		return errors.New("桌面输入参数无效")
	}
	if cw <= 0 || ch <= 0 || in.X < 0 || in.Y < 0 || in.X >= float64(cw) || in.Y >= float64(ch) {
		return errors.New("桌面坐标超出范围")
	}
	sx := ox + min(cw-1, int(math.Round(in.X)))
	sy := oy + min(ch-1, int(math.Round(in.Y)))
	btn := normalizeCastButton(in.Button)

	switch in.Kind {
	case "hover":
		if c.pointer {
			return nil
		}
		_, err := c.mouse(ctx, MouseRequest{Action: "move", X: sx, Y: sy})
		return err
	case "down":
		c.releasePointer()
		_, err := c.mouse(ctx, MouseRequest{Action: "down", Button: btn, X: sx, Y: sy})
		if err == nil {
			c.pointer, c.pointerButton, c.pointerX, c.pointerY = true, btn, sx, sy
		}
		return err
	case "move":
		if !c.pointer {
			return nil
		}
		_, err := c.mouse(ctx, MouseRequest{Action: "move", Button: c.pointerButton, X: sx, Y: sy})
		if err == nil {
			c.pointerX, c.pointerY = sx, sy
		}
		return err
	case "up":
		if !c.pointer {
			return nil
		}
		_, err := c.mouse(ctx, MouseRequest{Action: "up", Button: c.pointerButton, X: sx, Y: sy})
		if err == nil {
			c.pointer = false
			c.pointerButton = ""
		}
		return err
	case "tap":
		c.releasePointer()
		_, err := c.mouse(ctx, MouseRequest{Action: "click", Button: btn, X: sx, Y: sy})
		return err
	case "double_click":
		c.releasePointer()
		_, err := c.mouse(ctx, MouseRequest{Action: "double_click", X: sx, Y: sy})
		return err
	case "right_click":
		c.releasePointer()
		_, err := c.mouse(ctx, MouseRequest{Action: "right_click", X: sx, Y: sy})
		return err
	case "middle_click":
		c.releasePointer()
		_, err := c.mouse(ctx, MouseRequest{Action: "middle_click", X: sx, Y: sy})
		return err
	case "scroll":
		notches := -int(math.Round(in.Delta / 100.0))
		if notches == 0 && in.Delta != 0 {
			if in.Delta > 0 {
				notches = -1
			} else {
				notches = 1
			}
		}
		_, err := c.mouse(ctx, MouseRequest{Action: "scroll", X: sx, Y: sy, DeltaY: notches})
		return err
	case "text":
		if in.Text == "" {
			return nil
		}
		_, err := c.keyboard(ctx, KeyboardRequest{Action: "type", Text: in.Text})
		return err
	case "enter":
		_, err := c.keyboard(ctx, KeyboardRequest{Action: "press", Key: "Enter"})
		return err
	case "backspace":
		_, err := c.keyboard(ctx, KeyboardRequest{Action: "press", Key: "Backspace"})
		return err
	case "key":
		_, err := c.keyboard(ctx, KeyboardRequest{Action: "press", Key: in.Key})
		return err
	default:
		return errors.New("不支持的桌面输入类型")
	}
}
