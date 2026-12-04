package browser

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image/jpeg"
	"sync/atomic"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
)

type rawFrame struct {
	event  *page.EventScreencastFrame
	nav    uint64
	docNav uint64
}

type Frame struct {
	ID         uint64 `json:"frame_id"`
	Navigation uint64 `json:"navigation"`
	docNav     uint64 `json:"-"`
	Viewport   uint64 `json:"viewport"`
	Target     string `json:"target_id"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	CSSWidth   int    `json:"css_width"`
	CSSHeight  int    `json:"css_height"`
	JPEG       string `json:"jpeg"`
}

type Cast struct {
	ctx    context.Context
	cancel context.CancelFunc
	raw    chan rawFrame
	acks   chan int64
	sync   chan struct{}
	Frames chan *Frame
	latest atomic.Pointer[Frame]
	done   chan struct{}
}

func (c *Cast) Done() <-chan struct{} { return c.done }

func (c *Cast) requestSync() {
	select {
	case c.sync <- struct{}{}:
	default:
	}
}

func (c *Cast) enqueueAck(sessionID int64) {
	select {
	case c.acks <- sessionID:
	default:
	}
}

// Start and Stop are serialized with input and automatic actions by the task.
func (p *Page) Start(ctx context.Context) (*Cast, error) {
	if p.cast.Load() != nil {
		return nil, errors.New("已有画面采集")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p.AbortRecording("录屏已被人工接管中断，如需继续请重新开始录屏")
	select {
	case p.stream <- struct{}{}:
	default:
		return nil, errors.New("上一路画面仍在回收")
	}
	var activationErr error
	if p.native {
		activationErr = p.ActivateWorkspace(ctx)
	} else {
		activationErr = p.run(ctx, 2*time.Second, cdpDo(page.BringToFront, cdp.Empty{}))
	}
	if activationErr != nil {
		<-p.stream
		return nil, errors.New("无法激活浏览器标签：" + activationErr.Error())
	}
	c, cancel := context.WithCancel(p.ctx)
	cast := &Cast{
		ctx:    c,
		cancel: cancel,
		raw:    make(chan rawFrame, 16),
		acks:   make(chan int64, 64),
		sync:   make(chan struct{}, 1),
		Frames: make(chan *Frame, 1),
		done:   make(chan struct{}),
	}
	p.cast.Store(cast)
	target := chromedp.FromContext(p.ctx).Target
	viewport := p.view.Add(1)
	w, h := p.width, p.height
	if w == PublicWidth {
		w, h = 960, 540 // Stream less than the live viewport and saved JPEG.
	}
	go func() {
		defer close(cast.done)
		var id uint64
		ackSession := func(sessionID int64) bool {
			ack, stop := context.WithTimeout(c, 500*time.Millisecond)
			_, err := cdp.Call(ack, target, page.ScreencastFrameAck, page.ScreencastFrameAckParams{SessionID: sessionID})
			stop()
			return err == nil
		}
		emitFrame := func(data []byte, nav, docNav uint64) {
			cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
			if err != nil {
				return
			}
			id++
			f := &Frame{
				ID:         id,
				Navigation: nav,
				docNav:     docNav,
				Viewport:   viewport,
				Target:     string(target.TargetID),
				Width:      cfg.Width,
				Height:     cfg.Height,
				CSSWidth:   p.width,
				CSSHeight:  p.height,
				JPEG:       base64.StdEncoding.EncodeToString(data),
			}
			cast.latest.Store(f)
			select {
			case <-cast.Frames:
			default:
			}
			cast.Frames <- f
		}
		const minAckInterval = 75 * time.Millisecond
		var lastAck time.Time
		// Ensure SPA pushState/replaceState or static pages receive a frame matching
		// the latest p.nav even when Chrome's compositor suppresses idle repaints.
		syncTimer := time.NewTimer(250 * time.Millisecond)
		defer syncTimer.Stop()
		armSync := func(delay time.Duration) {
			if !syncTimer.Stop() {
				select {
				case <-syncTimer.C:
				default:
				}
			}
			syncTimer.Reset(delay)
		}
		paceAck := func() bool {
			if lastAck.IsZero() {
				return true
			}
			wait := minAckInterval - time.Since(lastAck)
			if wait <= 0 {
				return true
			}
			timer := time.NewTimer(wait)
			defer timer.Stop()
			for {
				select {
				case <-c.Done():
					return false
				case sessionID := <-cast.acks:
					_ = ackSession(sessionID)
				case <-cast.sync:
					armSync(80 * time.Millisecond)
				case <-timer.C:
					return true
				}
			}
		}
		for {
			select {
			case <-c.Done():
				return
			case sessionID := <-cast.acks:
				_ = ackSession(sessionID)
			case <-cast.sync:
				armSync(80 * time.Millisecond)
			case <-syncTimer.C:
				latest := cast.latest.Load()
				navNow := p.nav.Load()
				docNavNow := p.docNav.Load()
				if latest != nil && latest.Navigation == navNow {
					continue
				}
				data, err := p.captureScaled(c, 900*time.Millisecond, 60, w)
				if errors.Is(err, errFrameTooLarge) {
					data, err = p.captureScaled(c, 900*time.Millisecond, 44, w)
				}
				if err != nil {
					if c.Err() != nil {
						return
					}
					armSync(250 * time.Millisecond)
					continue
				}
				if p.nav.Load() != navNow {
					armSync(80 * time.Millisecond)
					continue
				}
				emitFrame(data, navNow, docNavNow)
			case raw := <-cast.raw:
				if raw.nav != p.nav.Load() {
					if !ackSession(raw.event.SessionID) {
						if c.Err() != nil {
							return
						}
						continue
					}
					lastAck = time.Now()
					armSync(80 * time.Millisecond)
					continue
				}
				emitFrame(raw.event.Data, raw.nav, raw.docNav)
				if !paceAck() {
					return
				}
				if !ackSession(raw.event.SessionID) {
					// Frames can be invalidated when a live page navigates.
					// A late ack for the old surface must not end control.
					if c.Err() != nil {
						return
					}
					continue
				}
				lastAck = time.Now()
			}
		}
	}()
	err := p.run(ctx, 2*time.Second, cdpDo(page.StartScreencast, page.StartScreencastParams{
		Format:        page.StartScreencastFormatJpeg,
		Quality:       new(int64(48)),
		MaxWidth:      int64(w),
		MaxHeight:     int64(h),
		EveryNthFrame: 1,
	}))
	if err != nil {
		p.Stop(cast)
		return nil, errors.New("无法启动浏览器串流：" + err.Error())
	}
	return cast, nil
}

func (p *Page) Stop(c *Cast) {
	if p.cast.Load() != c {
		return
	}
	_ = p.run(p.ctx, 500*time.Millisecond, cdpDo(page.StopScreencast, cdp.Empty{}))
	p.cast.Store(nil)
	c.cancel()
	<-c.done
	<-p.stream
}
