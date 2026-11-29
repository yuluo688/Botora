package host

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"math"
	"sync"
	"sync/atomic"
	"time"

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
	latest atomic.Uint64
	vp     uint64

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
	<-c.done
}

func captureHostCastFrame(ctx context.Context) (CaptureScreenResult, error) {
	return CaptureScreen(ctx, CaptureScreenRequest{
		MaxWidth:      1280,
		Quality:       68,
		IncludeCursor: true,
	})
}

// StartScreenCastChecked verifies that host desktop capture works, emits the
// initial frame immediately, and streams subsequent changes.
func StartScreenCastChecked(ctx context.Context, viewport uint64) (*ScreenCast, error) {
	first, err := captureHostCastFrame(ctx)
	if err != nil {
		return nil, err
	}
	c, cancel := context.WithCancel(ctx)
	cast := &ScreenCast{
		Frames:  make(chan *browser.Frame, 1),
		done:    make(chan struct{}),
		cancel:  cancel,
		vp:      viewport,
		originX: first.OriginX,
		originY: first.OriginY,
		capW:    first.CaptureWidth,
		capH:    first.CaptureHeight,
	}
	lastJPEG := first.JPEG
	cast.Frames <- &browser.Frame{
		ID:         cast.latest.Add(1),
		Navigation: 1,
		Viewport:   cast.vp,
		Target:     HostScreenTarget,
		Width:      first.ImageWidth,
		Height:     first.ImageHeight,
		CSSWidth:   first.CaptureWidth,
		CSSHeight:  first.CaptureHeight,
		JPEG:       base64.StdEncoding.EncodeToString(first.JPEG),
	}
	go cast.run(c, lastJPEG)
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
	consecutiveFails := 0
	for c.Err() == nil {
		select {
		case <-c.Done():
			return
		case <-time.After(140 * time.Millisecond):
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
			select {
			case <-c.Done():
				return
			case <-time.After(160 * time.Millisecond):
				continue
			}
		}
		consecutiveFails = 0
		cast.mu.Lock()
		cast.originX, cast.originY = res.OriginX, res.OriginY
		cast.capW, cast.capH = res.CaptureWidth, res.CaptureHeight
		cast.mu.Unlock()

		if !bytes.Equal(res.JPEG, lastJPEG) || cast.latest.Load() == 0 {
			lastJPEG = res.JPEG
			f := &browser.Frame{
				ID:         cast.latest.Add(1),
				Navigation: 1,
				Viewport:   cast.vp,
				Target:     HostScreenTarget,
				Width:      res.ImageWidth,
				Height:     res.ImageHeight,
				CSSWidth:   res.CaptureWidth,
				CSSHeight:  res.CaptureHeight,
				JPEG:       base64.StdEncoding.EncodeToString(res.JPEG),
			}
			select {
			case <-cast.Frames:
			default:
			}
			cast.Frames <- f
		}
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
	if in.Kind == "cancel" {
		c.mu.Lock()
		down := c.pointer
		btn := normalizeCastButton(c.pointerButton)
		px, py := c.pointerX, c.pointerY
		c.pointer = false
		c.pointerButton = ""
		c.mu.Unlock()
		if down {
			_, _ = MouseControl(ctx, MouseRequest{Action: "up", Button: btn, X: px, Y: py})
		}
		return nil
	}
	if ctx.Err() != nil || in.Target != HostScreenTarget || in.FrameID == 0 || in.FrameID > c.latest.Load() || in.Navigation != 1 || in.Viewport != c.vp {
		return errors.New("桌面画面已更新，请重试")
	}
	if math.IsNaN(in.X) || math.IsNaN(in.Y) || math.IsNaN(in.Delta) || len(in.Text) > 512 {
		return errors.New("桌面输入参数无效")
	}
	c.mu.Lock()
	ox, oy, cw, ch := c.originX, c.originY, c.capW, c.capH
	c.mu.Unlock()
	if cw <= 0 || ch <= 0 || in.X < 0 || in.Y < 0 || in.X >= float64(cw) || in.Y >= float64(ch) {
		return errors.New("桌面坐标超出范围")
	}
	sx := ox + int(math.Round(in.X))
	sy := oy + int(math.Round(in.Y))
	btn := normalizeCastButton(in.Button)

	switch in.Kind {
	case "hover":
		c.mu.Lock()
		down := c.pointer
		c.mu.Unlock()
		if down {
			return nil
		}
		_, err := MouseControl(ctx, MouseRequest{Action: "move", X: sx, Y: sy})
		return err
	case "down":
		c.mu.Lock()
		c.pointer, c.pointerButton, c.pointerX, c.pointerY = true, btn, sx, sy
		c.mu.Unlock()
		_, err := MouseControl(ctx, MouseRequest{Action: "down", Button: btn, X: sx, Y: sy})
		return err
	case "move":
		c.mu.Lock()
		down := c.pointer
		btn = normalizeCastButton(c.pointerButton)
		if down {
			c.pointerX, c.pointerY = sx, sy
		}
		c.mu.Unlock()
		if !down {
			return nil
		}
		_, err := MouseControl(ctx, MouseRequest{Action: "move", Button: btn, X: sx, Y: sy})
		return err
	case "up":
		c.mu.Lock()
		down := c.pointer
		if down && c.pointerButton != "" {
			btn = normalizeCastButton(c.pointerButton)
		}
		c.pointer = false
		c.pointerButton = ""
		c.mu.Unlock()
		if !down {
			return nil
		}
		_, err := MouseControl(ctx, MouseRequest{Action: "up", Button: btn, X: sx, Y: sy})
		return err
	case "tap":
		c.mu.Lock()
		c.pointer = false
		c.pointerButton = ""
		c.mu.Unlock()
		_, err := MouseControl(ctx, MouseRequest{Action: "click", Button: btn, X: sx, Y: sy})
		return err
	case "double_click":
		c.mu.Lock()
		c.pointer = false
		c.pointerButton = ""
		c.mu.Unlock()
		_, err := MouseControl(ctx, MouseRequest{Action: "double_click", X: sx, Y: sy})
		return err
	case "right_click":
		c.mu.Lock()
		c.pointer = false
		c.pointerButton = ""
		c.mu.Unlock()
		_, err := MouseControl(ctx, MouseRequest{Action: "right_click", X: sx, Y: sy})
		return err
	case "middle_click":
		c.mu.Lock()
		c.pointer = false
		c.pointerButton = ""
		c.mu.Unlock()
		_, err := MouseControl(ctx, MouseRequest{Action: "middle_click", X: sx, Y: sy})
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
		_, err := MouseControl(ctx, MouseRequest{Action: "scroll", X: sx, Y: sy, DeltaY: notches})
		return err
	case "text":
		if in.Text == "" {
			return nil
		}
		_, err := KeyboardControl(ctx, KeyboardRequest{Action: "type", Text: in.Text})
		return err
	case "enter":
		_, err := KeyboardControl(ctx, KeyboardRequest{Action: "press", Key: "Enter"})
		return err
	case "backspace":
		_, err := KeyboardControl(ctx, KeyboardRequest{Action: "press", Key: "Backspace"})
		return err
	case "key":
		_, err := KeyboardControl(ctx, KeyboardRequest{Action: "press", Key: in.Key})
		return err
	default:
		return errors.New("不支持的桌面输入类型")
	}
}
