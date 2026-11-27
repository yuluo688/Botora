package browser

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
)

type State struct {
	Account       string `json:"account"`
	Cookie        string `json:"cookie"`
	Count         int    `json:"count"`
	Confirmations int    `json:"confirmations"`
}

type Page struct {
	ctx                 context.Context
	close               func()
	cast                atomic.Pointer[Cast]
	nav                 atomic.Uint64
	docNav              atomic.Uint64
	view                atomic.Uint64
	stream              chan struct{}
	width, height       int
	manual              atomic.Pointer[ManualState]
	httpStatus          atomic.Int64
	responseMu          sync.Mutex
	responseSeq         uint64
	responseErrors      []workspaceResponseError
	responseMethods     map[network.RequestID]string
	native              bool
	workspaceScriptUsed atomic.Bool
}

func (g *Group) NewTab(ctx context.Context) (*Page, error) {
	return g.newTab(ctx, Width, Height)
}

func (g *Group) newTab(ctx context.Context, width, height int) (*Page, error) {
	setup, stopSetup := context.WithTimeout(ctx, 8*time.Second)
	defer stopSetup()
	exec := chromedp.FromContext(g.root).Browser
	// Omit newWindow entirely: full Chromium opens the first window for the
	// isolated profile, while Headless Shell does not support that option.
	created, err := cdp.Call(setup, exec, target.CreateTarget, target.CreateTargetParams{
		URL:              "about:blank",
		BrowserContextID: g.isolation,
	})
	if err != nil {
		return nil, err
	}
	return g.attachTab(ctx, created.TargetID, width, height)
}

func (g *Group) attachTab(ctx context.Context, id target.ID, width, height int) (*Page, error) {
	tab, cancel := chromedp.NewContext(g.root, chromedp.WithTargetID(id))
	p := &Page{ctx: tab, close: sync.OnceFunc(cancel), stream: g.stream, width: width, height: height, native: g.native}
	var main cdp.FrameID
	// chromedp starts its persistent target event loop with the context from
	// the first Listen/Do. Bind that setup to the tab lifetime, not an action deadline.
	initCtx, stopInit := context.WithTimeout(ctx, 8*time.Second)
	watch := context.AfterFunc(initCtx, cancel)
	err := chromedp.Listen(tab, func(e any) {
		switch v := e.(type) {
		case *page.EventFrameNavigated:
			if v.Frame.ParentID == "" {
				main = v.Frame.ID
				p.docNav.Add(1)
				p.nav.Add(1)
				if cast := p.cast.Load(); cast != nil {
					cast.requestSync()
				}
			}
		case *page.EventNavigatedWithinDocument:
			if v.FrameID == main {
				p.nav.Add(1)
				if cast := p.cast.Load(); cast != nil {
					cast.requestSync()
				}
			}
		case *page.EventScreencastFrame:
			if cast := p.cast.Load(); cast != nil {
				item := rawFrame{v, p.nav.Load(), p.docNav.Load()}
				select {
				case cast.raw <- item:
				case <-cast.ctx.Done():
				default:
					// Coalesce burst frames without tearing down the control stream.
					select {
					case old := <-cast.raw:
						cast.enqueueAck(old.event.SessionID)
					default:
					}
					select {
					case cast.raw <- item:
					case <-cast.ctx.Done():
					default:
						cast.enqueueAck(v.SessionID)
					}
				}
			}
		}
	})
	if err == nil {
		err = chromedp.Do(tab)
	}
	if !watch() && err == nil {
		err = initCtx.Err()
	}
	stopInit()
	if err == nil {
		err = p.run(ctx, 5*time.Second, cdpDo(emulation.SetDeviceMetricsOverride, emulation.SetDeviceMetricsOverrideParams{
			Width:             int64(width),
			Height:            int64(height),
			DeviceScaleFactor: 1,
			Mobile:            false,
		}))
	}
	if err != nil {
		p.Close()
		return nil, err
	}
	return p, nil
}

func (p *Page) Close() {
	if cast := p.cast.Load(); cast != nil {
		p.Stop(cast)
	}
	p.close()
}

func (p *Page) Done() <-chan struct{} { return p.ctx.Done() }

func (p *Page) Thumbnail(ctx context.Context) ([]byte, error) {
	return p.capture(ctx, 900*time.Millisecond, 53)
}

func (p *Page) capture(ctx context.Context, timeout time.Duration, quality int64) ([]byte, error) {
	return p.captureScaled(ctx, timeout, quality, p.width)
}

func (p *Page) captureScaled(ctx context.Context, timeout time.Duration, quality int64, targetWidth int) ([]byte, error) {
	params := page.CaptureScreenshotParams{
		Format:                page.CaptureScreenshotFormatJpeg,
		Quality:               new(quality),
		CaptureBeyondViewport: new(false),
	}
	if targetWidth > 0 && targetWidth < p.width && p.width > 0 && p.height > 0 {
		params.Clip = &page.Viewport{
			X:      0,
			Y:      0,
			Width:  float64(p.width),
			Height: float64(p.height),
			Scale:  float64(targetWidth) / float64(p.width),
		}
	}
	res, err := pageRun(ctx, p, timeout, cdpCall(page.CaptureScreenshot, params))
	if err != nil || len(res.Data) == 0 {
		return nil, errors.New("画面暂不可用")
	}
	if len(res.Data) > 384<<10 {
		return nil, errFrameTooLarge
	}
	return res.Data, nil
}

func cdpCall[P, R any](cmd cdp.Command[P, R], params P) chromedp.Action[R] {
	return func(ctx context.Context, t *chromedp.Target) (R, error) {
		return cdp.Call(ctx, t, cmd, params)
	}
}

func cdpDo[P, R any](cmd cdp.Command[P, R], params P) chromedp.Action[chromedp.Void] {
	return chromedp.Func(func(ctx context.Context, t *chromedp.Target) error {
		_, err := cdp.Call(ctx, t, cmd, params)
		return err
	})
}

func pageRun[T any](ctx context.Context, p *Page, timeout time.Duration, action chromedp.Action[T]) (T, error) {
	if err := ctx.Err(); err != nil {
		var zero T
		return zero, err
	}
	c, cancel := context.WithTimeout(p.ctx, timeout)
	defer cancel()
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	return chromedp.Run(c, action)
}

func evaluateIsolated[T any](worldName string, frameID *cdp.FrameID, expression string) chromedp.Action[T] {
	return func(ctx context.Context, t *chromedp.Target) (T, error) {
		var zero T
		var frame cdp.FrameID
		if frameID != nil {
			frame = *frameID
		} else {
			tree, err := cdp.Call(ctx, t, page.GetFrameTree, cdp.Empty{})
			if err != nil {
				return zero, err
			}
			frame = tree.FrameTree.Frame.ID
		}
		world, err := cdp.Call(ctx, t, page.CreateIsolatedWorld, page.CreateIsolatedWorldParams{
			FrameID:   frame,
			WorldName: worldName,
		})
		if err != nil {
			return zero, err
		}
		return chromedp.Evaluate[T](expression, func(p *runtime.EvaluateParams) {
			p.ContextID = world.ExecutionContextID
		})(ctx, t)
	}
}

func (p *Page) run(ctx context.Context, timeout time.Duration, actions ...chromedp.Action[chromedp.Void]) error {
	_, err := pageRun(ctx, p, timeout, chromedp.Steps(actions...))
	return err
}

func (p *Page) Inspect(ctx context.Context) (State, error) {
	return pageRun(ctx, p, 2*time.Second, chromedp.Evaluate[State](`window.demoState()`))
}

func (p *Page) Advance(ctx context.Context) (State, error) {
	return pageRun(ctx, p, 2*time.Second, func(c context.Context, t *chromedp.Target) (State, error) {
		if _, err := chromedp.Click(chromedp.CSS("#advance"))(c, t); err != nil {
			return State{}, err
		}
		return chromedp.Evaluate[State](`window.demoState()`)(c, t)
	})
}
