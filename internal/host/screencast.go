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

const HostScreenTarget = "host-desktop"

// ScreenCast streams periodic desktop frames and translates remote viewer input into
// host mouse and keyboard actions.
type ScreenCast struct {
	Frames chan *browser.Frame
	done   chan struct{}
	cancel context.CancelFunc
	latest atomic.Uint64
	vp     uint64

	mu       sync.Mutex
	originX  int
	originY  int
	capW     int
	capH     int
	pointer  bool
	pointerX int
	pointerY int
}

func (c *ScreenCast) Done() <-chan struct{} { return c.done }

func (c *ScreenCast) Stop() {
	if c == nil {
		return
	}
	c.cancel()
	<-c.done
}

// StartScreenCast begins streaming the primary host display at low bandwidth.
func StartScreenCast(ctx context.Context, viewport uint64) *ScreenCast {
	c, cancel := context.WithCancel(ctx)
	cast := &ScreenCast{
		Frames: make(chan *browser.Frame, 1),
		done:   make(chan struct{}),
		cancel: cancel,
		vp:     viewport,
	}
	go func() {
		defer close(cast.done)
		var lastJPEG []byte
		for c.Err() == nil {
			res, err := CaptureScreen(c, CaptureScreenRequest{
				MaxWidth:      1280,
				Quality:       68,
				IncludeCursor: true,
			})
			if err != nil {
				if c.Err() != nil {
					return
				}
				select {
				case <-c.Done():
					return
				case <-time.After(300 * time.Millisecond):
					continue
				}
			}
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
			select {
			case <-c.Done():
				return
			case <-time.After(140 * time.Millisecond):
			}
		}
	}()
	return cast
}

// ApplyScreenInput translates a remote viewer input packet onto the host desktop.
func (c *ScreenCast) Apply(ctx context.Context, in browser.Input) error {
	if c == nil {
		return errors.New("桌面控制画面未就绪")
	}
	if in.Kind == "cancel" {
		c.mu.Lock()
		down := c.pointer
		px, py := c.pointerX, c.pointerY
		c.pointer = false
		c.mu.Unlock()
		if down {
			_, _ = MouseControl(ctx, MouseRequest{Action: "up", Button: "left", X: px, Y: py})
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
		c.pointer, c.pointerX, c.pointerY = true, sx, sy
		c.mu.Unlock()
		_, err := MouseControl(ctx, MouseRequest{Action: "down", Button: "left", X: sx, Y: sy})
		return err
	case "move":
		c.mu.Lock()
		down := c.pointer
		if down {
			c.pointerX, c.pointerY = sx, sy
		}
		c.mu.Unlock()
		if !down {
			return nil
		}
		_, err := MouseControl(ctx, MouseRequest{Action: "move", X: sx, Y: sy})
		return err
	case "up":
		c.mu.Lock()
		down := c.pointer
		c.pointer = false
		c.mu.Unlock()
		if !down {
			return nil
		}
		_, err := MouseControl(ctx, MouseRequest{Action: "up", Button: "left", X: sx, Y: sy})
		return err
	case "tap":
		c.mu.Lock()
		c.pointer = false
		c.mu.Unlock()
		_, err := MouseControl(ctx, MouseRequest{Action: "click", X: sx, Y: sy})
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
