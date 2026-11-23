package browser

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"image/jpeg"
	"math"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"bothub/internal/botid"
	"bothub/internal/fixture"
	"bothub/internal/platform"
	"bothub/internal/sites"
	cdpbrowser "github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/input"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
)

const Width, Height = 520, 760
const PublicWidth, PublicHeight = 1440, 810

var errFrameTooLarge = errors.New("画面超出大小限制")

type Manager struct {
	mu         sync.Mutex
	ctx        context.Context
	exe, proxy string
	profile    string
	root       context.Context
	stop       func() error
	uses       int
	idle       *time.Timer
	idlePeriod time.Duration
	stream     chan struct{}
	config     ManagerConfig
	identity   *workspaceIdentity
}

func New(ctx context.Context, exe, proxy string, idle time.Duration) *Manager {
	return NewWithConfig(ctx, exe, proxy, idle, ManagerConfig{})
}

// ManagerConfig supplies internal launch choices and integration-test dependencies.
// NativeWorkspace is selected for supported direct Bot workspaces; these fields
// are not deployment or model settings.
type ManagerConfig struct {
	WebGateway      func(host string) (string, func(), error)
	ManualGateway   func() (string, func(), error)
	Allocator       []chromedp.ExecAllocatorOption
	AssetRoots      *x509.CertPool
	DirectWorkspace bool
	NativeWorkspace bool
}

func NewWithConfig(ctx context.Context, exe, proxy string, idle time.Duration, cfg ManagerConfig) *Manager {
	if cfg.WebGateway == nil {
		cfg.WebGateway = fixture.StartPublicWeb
	}
	if cfg.ManualGateway == nil {
		cfg.ManualGateway = fixture.StartManualWeb
	}
	return &Manager{ctx: ctx, exe: exe, proxy: proxy, idlePeriod: idle, stream: make(chan struct{}, 1), config: cfg}
}

func (m *Manager) rootContext() (context.Context, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx.Err() != nil {
		return nil, m.ctx.Err()
	}
	if m.idle != nil {
		m.idle.Stop()
		m.idle = nil
	}
	if m.root == nil || m.root.Err() != nil {
		exe := m.exe
		if exe == "" {
			var err error
			exe, err = platform.BrowserPath("")
			if err != nil {
				return nil, err
			}
		}
		if m.stop != nil {
			m.stop()
			m.stop = nil
		}
		var nativePID int
		restoreNativeForeground := func(int) {}
		if m.config.NativeWorkspace {
			restoreNativeForeground = nativeForegroundRestorer()
			defer func() { restoreNativeForeground(nativePID) }()
		}
		opts := []chromedp.ExecAllocatorOption{chromedp.Headless, chromedp.NoFirstRun, chromedp.NoDefaultBrowserCheck,
			chromedp.ExecPath(exe), chromedp.Flag("no-sandbox", false),
			chromedp.Flag("force-webrtc-ip-handling-policy", "disable_non_proxied_udp"),
			chromedp.Flag("disable-extensions", true), chromedp.Flag("disable-background-networking", true),
			chromedp.Flag("disable-background-timer-throttling", true), chromedp.Flag("disable-renderer-backgrounding", true),
			chromedp.WSURLReadTimeout(12 * time.Second)}
		if !m.config.DirectWorkspace {
			opts = append(opts, chromedp.Flag("proxy-server", m.proxy), chromedp.Flag("proxy-bypass-list", "<-loopback>"), chromedp.Flag("host-resolver-rules", "EXCLUDE 127.0.0.1, MAP * ~NOTFOUND"), chromedp.Flag("disable-quic", true))
		}
		if m.profile != "" {
			opts = append(opts, chromedp.UserDataDir(m.profile), chromedp.Flag("disable-sync", true), chromedp.Flag("disable-component-update", true), chromedp.Flag("disable-features", "DnsOverHttps"))
		}
		if m.identity != nil {
			opts = append(opts, chromedp.UserAgent(m.identity.UserAgent),
				chromedp.Flag("window-size", fmt.Sprintf("%d,%d", PublicWidth, PublicHeight)),
				chromedp.Flag("screen-info", fmt.Sprintf("{%dx%d}", PublicWidth, PublicHeight)))
		}
		if m.config.NativeWorkspace {
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				return nil, err
			}
			port := listener.Addr().(*net.TCPAddr).Port
			listener.Close()
			opts = []chromedp.ExecAllocatorOption{chromedp.ExecPath(exe), chromedp.NoFirstRun, chromedp.NoDefaultBrowserCheck,
				chromedp.Flag("no-sandbox", false), chromedp.Flag("headless", false),
				chromedp.Flag("remote-debugging-address", "127.0.0.1"), chromedp.Flag("remote-debugging-port", strconv.Itoa(port)),
				chromedp.Flag("window-position", "-32000,-32000"), chromedp.Flag("window-size", fmt.Sprintf("%d,%d", PublicWidth, PublicHeight+90)),
				chromedp.Flag("force-device-scale-factor", "1"), chromedp.Flag("disable-features", "CalculateNativeWinOcclusion"),
				chromedp.Flag("disable-backgrounding-occluded-windows", true), chromedp.Flag("disable-background-timer-throttling", true), chromedp.Flag("disable-renderer-backgrounding", true)}
			if m.profile != "" {
				opts = append(opts, chromedp.UserDataDir(m.profile))
			}
		}
		opts = append(opts, m.config.Allocator...)
		alloc, cancelAlloc := chromedp.NewExecAllocator(m.ctx, opts...)
		root, cancelRoot := chromedp.NewContext(alloc, chromedp.WithErrorf(func(string, ...any) {}))
		startup := time.AfterFunc(16*time.Second, cancelRoot)
		err := chromedp.Run(root)
		if !startup.Stop() && err == nil {
			err = context.DeadlineExceeded
		}
		if err != nil {
			cancelRoot()
			cancelAlloc()
			return nil, fmt.Errorf("浏览器进程启动失败（资料目录可能被其他浏览器占用，请检查旧 BotHub 进程；不要删除资料）: %w", err)
		}
		nativePID = chromedp.FromContext(root).Browser.Process().Pid
		releaseProcess, err := ownBrowserProcess(chromedp.FromContext(root).Browser.Process().Pid)
		if err != nil {
			cancelRoot()
			cancelAlloc()
			return nil, err
		}
		stopIdentity := func() {}
		stopNative := func() {}
		if m.config.NativeWorkspace {
			pid := chromedp.FromContext(root).Browser.Process().Pid
			releaseForeground := registerNativeForeground(pid)
			if err := prepareNativeWindows(pid); err != nil {
				releaseForeground()
				cancelRoot()
				cancelAlloc()
				releaseProcess()
				return nil, err
			}
			watch, stop := context.WithCancel(root)
			done := make(chan struct{})
			go func() {
				defer close(done)
				ticker := time.NewTicker(150 * time.Millisecond)
				defer ticker.Stop()
				for {
					select {
					case <-watch.Done():
						return
					case <-ticker.C:
						_ = prepareNativeWindows(pid)
						restoreNativeForeground(pid)
					}
				}
			}()
			stopNative = func() { stop(); <-done; releaseForeground() }
		}
		if m.identity != nil {
			identity, err := startWorkspaceIdentity(root, m.profile, m.identity)
			if err != nil {
				stopNative()
				cancelRoot()
				cancelAlloc()
				releaseProcess()
				return nil, err
			}
			stopIdentity = identity.close
		}
		m.root = root
		m.stop = func() error {
			defer releaseProcess()
			stopNative()
			stopIdentity()
			closeCtx, done := context.WithTimeout(root, 2*time.Second)
			err := chromedp.Cancel(closeCtx)
			if err == nil && errors.Is(closeCtx.Err(), context.DeadlineExceeded) {
				err = closeCtx.Err()
			}
			done()
			cancelRoot()
			cancelAlloc()
			return err
		}
	}
	m.uses++
	return m.root, nil
}

func (m *Manager) drop() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.uses--
	if m.uses != 0 || m.stop == nil {
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(m.idlePeriod, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.uses != 0 || m.idle != timer {
			return
		}
		m.closeLocked()
	})
	m.idle = timer
}

func (m *Manager) closeLocked() error {
	if m.idle != nil {
		m.idle.Stop()
		m.idle = nil
	}
	if m.stop != nil {
		err := m.stop()
		m.root, m.stop = nil, nil
		return err
	}
	return nil
}

func (m *Manager) Close() { _ = m.shutdown() }

func (m *Manager) shutdown() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.closeLocked()
}

func (m *Manager) Version() (string, error) {
	root, err := m.rootContext()
	if err != nil {
		return "", err
	}
	defer m.drop()
	ctx, cancel := context.WithTimeout(root, 2*time.Second)
	defer cancel()
	_, product, _, _, _, err := cdpbrowser.GetVersion().Do(cdp.WithExecutor(ctx, chromedp.FromContext(root).Browser))
	return product, err
}

type Group struct {
	root      context.Context
	isolation cdp.BrowserContextID
	stream    chan struct{}
	assets    *assetClient
	Close     func()
	native    bool
}

func (g *Group) PID() int { return chromedp.FromContext(g.root).Browser.Process().Pid }

type State struct {
	Account       string `json:"account"`
	Cookie        string `json:"cookie"`
	Count         int    `json:"count"`
	Confirmations int    `json:"confirmations"`
}

type Page struct {
	ctx             context.Context
	close           func()
	cast            atomic.Pointer[Cast]
	nav             atomic.Uint64
	view            atomic.Uint64
	stream          chan struct{}
	width, height   int
	manual          atomic.Pointer[ManualState]
	httpStatus      atomic.Int64
	responseMu      sync.Mutex
	responseSeq     uint64
	responseErrors  []workspaceResponseError
	responseMethods map[network.RequestID]string
	native          bool
}

func (m *Manager) Open(ctx context.Context, botID string) (*Page, error) {
	if !botid.Valid(botID) {
		return nil, errors.New("未知测试 Bot")
	}
	g, err := m.NewGroup(ctx)
	if err != nil {
		return nil, err
	}
	p, err := g.NewTab(ctx)
	if err != nil {
		g.Close()
		return nil, err
	}
	closeTab := p.close
	p.close = sync.OnceFunc(func() { closeTab(); g.Close() })
	err = p.run(ctx, 8*time.Second, chromedp.Navigate(fixture.URL+"?bot="+botID), chromedp.WaitReady("#advance", chromedp.ByQuery))
	if err != nil {
		p.Close()
		return nil, err
	}
	return p, nil
}

func (m *Manager) NewGroup(ctx context.Context) (*Group, error) {
	return m.newGroup(ctx, m.proxy)
}

func (m *Manager) NewWebGroup(ctx context.Context, site sites.Site) (*Group, error) {
	return m.newWebGroup(ctx, site, false)
}

func (m *Manager) newWebGroup(ctx context.Context, site sites.Site, offlineRenderer bool) (*Group, error) {
	if site.URL == "" || site.Name == "" {
		return nil, errors.New("缺少本任务的公开网站范围")
	}
	proxy, stop, err := m.config.WebGateway(site.Name)
	if err != nil {
		return nil, err
	}
	renderProxy, stopRenderer := proxy, func() {}
	if offlineRenderer {
		renderProxy, stopRenderer, err = fixture.StartOfflineWeb()
		if err != nil {
			stop()
			return nil, err
		}
	}
	g, err := m.newGroup(ctx, renderProxy)
	if err != nil {
		stopRenderer()
		stop()
		return nil, err
	}
	closeGroup := g.Close
	g.assets = newAssetClient(proxy, m.config.AssetRoots)
	g.Close = sync.OnceFunc(func() { g.assets.close(); stop(); stopRenderer(); closeGroup() })
	return g, nil
}

func (m *Manager) newGroup(ctx context.Context, proxy string) (*Group, error) {
	root, err := m.rootContext()
	if err != nil {
		return nil, err
	}
	exec := chromedp.FromContext(root).Browser
	setup, stopSetup := context.WithTimeout(ctx, 8*time.Second)
	defer stopSetup()
	cdpSetup := cdp.WithExecutor(setup, exec)
	isolation, err := target.CreateBrowserContext().WithDisposeOnDetach(true).WithProxyServer(proxy).WithProxyBypassList("<-loopback>").Do(cdpSetup)
	if err != nil {
		m.drop()
		return nil, err
	}
	dispose := sync.OnceFunc(func() {
		cleanup, done := context.WithTimeout(root, 2*time.Second)
		defer done()
		_ = target.DisposeBrowserContext(isolation).Do(cdp.WithExecutor(cleanup, exec))
		m.drop()
	})
	return &Group{root: root, isolation: isolation, stream: m.stream, Close: dispose}, nil
}

func (g *Group) NewTab(ctx context.Context) (*Page, error) {
	return g.newTab(ctx, Width, Height)
}

func (g *Group) newTab(ctx context.Context, width, height int) (*Page, error) {
	setup, stopSetup := context.WithTimeout(ctx, 8*time.Second)
	defer stopSetup()
	exec := chromedp.FromContext(g.root).Browser
	cdpSetup := cdp.WithExecutor(setup, exec)
	// Omit newWindow entirely: full Chromium opens the first window for the
	// isolated profile, while Headless Shell does not support that option.
	var created struct {
		ID target.ID `json:"targetId"`
	}
	err := cdp.Execute(cdpSetup, "Target.createTarget", struct {
		URL     string               `json:"url"`
		Context cdp.BrowserContextID `json:"browserContextId,omitempty"`
	}{"about:blank", g.isolation}, &created)
	if err != nil {
		return nil, err
	}
	return g.attachTab(ctx, created.ID, width, height)
}

func (g *Group) attachTab(ctx context.Context, id target.ID, width, height int) (*Page, error) {
	tab, cancel := chromedp.NewContext(g.root, chromedp.WithTargetID(id))
	p := &Page{ctx: tab, close: sync.OnceFunc(cancel), stream: g.stream, width: width, height: height, native: g.native}
	var main cdp.FrameID
	chromedp.ListenTarget(tab, func(e any) {
		switch v := e.(type) {
		case *page.EventFrameNavigated:
			if v.Frame.ParentID == "" {
				main = v.Frame.ID
				p.nav.Add(1)
			}
		case *page.EventNavigatedWithinDocument:
			if v.FrameID == main {
				p.nav.Add(1)
			}
		case *page.EventScreencastFrame:
			if cast := p.cast.Load(); cast != nil {
				item := rawFrame{v, p.nav.Load()}
				select {
				case cast.raw <- item:
				case <-cast.ctx.Done():
				default:
					cast.cancel()
				}
			}
		}
	})
	// chromedp starts its persistent target event loop with the context from
	// the first Run. Bind that run to the tab lifetime, not an action deadline.
	initCtx, stopInit := context.WithTimeout(ctx, 8*time.Second)
	watch := context.AfterFunc(initCtx, cancel)
	err := chromedp.Run(tab)
	if !watch() && err == nil {
		err = initCtx.Err()
	}
	stopInit()
	if err == nil {
		err = p.run(ctx, 5*time.Second, emulation.SetDeviceMetricsOverride(int64(width), int64(height), 1, false))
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
	var data []byte
	err := p.run(ctx, timeout, chromedp.ActionFunc(func(c context.Context) error {
		var err error
		data, err = page.CaptureScreenshot().WithFormat(page.CaptureScreenshotFormatJpeg).WithQuality(quality).WithCaptureBeyondViewport(false).Do(c)
		return err
	}))
	if err != nil || len(data) == 0 {
		return nil, errors.New("画面暂不可用")
	}
	if len(data) > 384<<10 {
		return nil, errFrameTooLarge
	}
	return data, nil
}

func (p *Page) run(ctx context.Context, timeout time.Duration, actions ...chromedp.Action) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c, cancel := context.WithTimeout(p.ctx, timeout)
	defer cancel()
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	return chromedp.Run(c, actions...)
}

func (p *Page) Inspect(ctx context.Context) (State, error) {
	var state State
	err := p.run(ctx, 2*time.Second, chromedp.Evaluate(`window.demoState()`, &state))
	return state, err
}

func (p *Page) Advance(ctx context.Context) (State, error) {
	var state State
	err := p.run(ctx, 2*time.Second, chromedp.Click("#advance", chromedp.ByQuery), chromedp.Evaluate(`window.demoState()`, &state))
	return state, err
}

type rawFrame struct {
	event *page.EventScreencastFrame
	nav   uint64
}

type Frame struct {
	ID         uint64 `json:"frame_id"`
	Navigation uint64 `json:"navigation"`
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
	Frames chan *Frame
	latest atomic.Pointer[Frame]
	done   chan struct{}
}

func (c *Cast) Done() <-chan struct{} { return c.done }

// Start and Stop are serialized with input and automatic actions by the task.
func (p *Page) Start(ctx context.Context) (*Cast, error) {
	if p.cast.Load() != nil {
		return nil, errors.New("已有画面采集")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	select {
	case p.stream <- struct{}{}:
	default:
		return nil, errors.New("上一路画面仍在回收")
	}
	var activationErr error
	if p.native {
		activationErr = p.ActivateWorkspace(ctx)
	} else {
		activationErr = p.run(ctx, 2*time.Second, page.BringToFront())
	}
	if activationErr != nil {
		<-p.stream
		return nil, errors.New("无法激活浏览器标签：" + activationErr.Error())
	}
	c, cancel := context.WithCancel(p.ctx)
	cast := &Cast{ctx: c, cancel: cancel, raw: make(chan rawFrame, 8), Frames: make(chan *Frame, 1), done: make(chan struct{})}
	p.cast.Store(cast)
	target := chromedp.FromContext(p.ctx).Target
	viewport := p.view.Add(1)
	go func() {
		defer close(cast.done)
		var id uint64
		for {
			select {
			case <-c.Done():
				return
			case raw := <-cast.raw:
				ack, stop := context.WithTimeout(c, 500*time.Millisecond)
				err := page.ScreencastFrameAck(raw.event.SessionID).Do(cdp.WithExecutor(ack, target))
				stop()
				if err != nil {
					// Frames can be invalidated when a live page navigates.
					// A late ack for the old surface must not end control.
					if c.Err() != nil {
						return
					}
					continue
				}
				if raw.nav != p.nav.Load() {
					continue
				}
				cfg, err := jpeg.DecodeConfig(base64.NewDecoder(base64.StdEncoding, strings.NewReader(raw.event.Data)))
				if err != nil {
					continue
				}
				id++
				f := &Frame{ID: id, Navigation: raw.nav, Viewport: viewport, Target: string(target.TargetID), Width: cfg.Width, Height: cfg.Height, CSSWidth: p.width, CSSHeight: p.height, JPEG: raw.event.Data}
				cast.latest.Store(f)
				select {
				case <-cast.Frames:
				default:
				}
				cast.Frames <- f
			}
		}
	}()
	w, h := p.width, p.height
	if w == PublicWidth {
		w, h = 960, 540 // Stream less than the live viewport and saved JPEG.
	}
	err := p.run(ctx, 2*time.Second, page.StartScreencast().WithFormat(page.ScreencastFormatJpeg).WithQuality(68).WithMaxWidth(int64(w)).WithMaxHeight(int64(h)).WithEveryNthFrame(1))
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
	_ = p.run(p.ctx, 500*time.Millisecond, page.StopScreencast())
	p.cast.Store(nil)
	c.cancel()
	<-c.done
	<-p.stream
}

type Input struct {
	Seq        uint64  `json:"seq"`
	FrameID    uint64  `json:"frame_id"`
	Navigation uint64  `json:"navigation"`
	Viewport   uint64  `json:"viewport"`
	Target     string  `json:"target_id"`
	Kind       string  `json:"kind"`
	X          float64 `json:"x"`
	Y          float64 `json:"y"`
	Delta      float64 `json:"delta"`
	Text       string  `json:"text"`
	Key        string  `json:"key"`
}

type Pointer struct {
	Down bool
	X, Y float64
}

func (p *Page) Apply(ctx context.Context, cast *Cast, m Input, pt *Pointer) error {
	if m.Kind == "cancel" {
		p.Reset(pt)
		return nil
	}
	f := cast.latest.Load()
	if f == nil || p.cast.Load() != cast || m.FrameID == 0 || m.FrameID > f.ID || m.Target != f.Target || m.Navigation != p.nav.Load() || m.Navigation != f.Navigation || m.Viewport != f.Viewport {
		p.Reset(pt)
		return errors.New("页面已变化，请等待新画面")
	}
	if math.IsNaN(m.X) || math.IsNaN(m.Y) || math.IsNaN(m.Delta) || m.X < 0 || m.Y < 0 || m.X >= float64(f.CSSWidth) || m.Y >= float64(f.CSSHeight) || math.Abs(m.Delta) > 1200 || len(m.Text) > 512 {
		return errors.New("输入超出范围")
	}
	var actions []chromedp.Action
	switch m.Kind {
	case "down":
		if pt.Down {
			p.Reset(pt)
		}
		*pt = Pointer{true, m.X, m.Y}
		actions = append(actions, mouse(input.MousePressed, m.X, m.Y, true))
	case "move":
		if !pt.Down {
			return nil
		}
		pt.X, pt.Y = m.X, m.Y
		actions = append(actions, mouse(input.MouseMoved, m.X, m.Y, true))
	case "up":
		if !pt.Down {
			return nil
		}
		pt.X, pt.Y = m.X, m.Y
		actions = append(actions, mouse(input.MouseReleased, m.X, m.Y, false))
	case "tap":
		if pt.Down {
			p.Reset(pt)
		}
		*pt = Pointer{true, m.X, m.Y}
		actions = append(actions, mouse(input.MousePressed, m.X, m.Y, true), mouse(input.MouseReleased, m.X, m.Y, false))
	case "scroll":
		actions = append(actions, input.DispatchMouseEvent(input.MouseWheel, m.X, m.Y).WithDeltaY(m.Delta))
	case "text":
		actions = append(actions, input.InsertText(m.Text))
	case "enter":
		actions = append(actions, input.DispatchKeyEvent(input.KeyDown).WithKey("Enter").WithCode("Enter").WithText("\r").WithWindowsVirtualKeyCode(13), input.DispatchKeyEvent(input.KeyUp).WithKey("Enter").WithCode("Enter").WithWindowsVirtualKeyCode(13))
	case "backspace":
		actions = append(actions, input.DispatchKeyEvent(input.KeyRawDown).WithKey("Backspace").WithCode("Backspace").WithWindowsVirtualKeyCode(8), input.DispatchKeyEvent(input.KeyUp).WithKey("Backspace").WithCode("Backspace").WithWindowsVirtualKeyCode(8))
	case "key":
		code, ok := browserKeys[m.Key]
		if !ok {
			return errors.New("不支持该按键")
		}
		actions = append(actions, input.DispatchKeyEvent(input.KeyRawDown).WithKey(m.Key).WithCode(m.Key).WithWindowsVirtualKeyCode(code), input.DispatchKeyEvent(input.KeyUp).WithKey(m.Key).WithCode(m.Key).WithWindowsVirtualKeyCode(code))
	case "hover":
		if pt.Down {
			return nil
		}
		actions = append(actions, mouse(input.MouseMoved, m.X, m.Y, false))
	default:
		return errors.New("不支持该输入类型")
	}
	if err := p.run(ctx, 750*time.Millisecond, actions...); err != nil {
		p.Reset(pt)
		return err
	}
	if m.Kind == "up" || m.Kind == "tap" {
		pt.Down = false
	}
	return nil
}

var browserKeys = map[string]int64{"Tab": 9, "Escape": 27, "PageUp": 33, "PageDown": 34, "End": 35, "Home": 36, "ArrowLeft": 37, "ArrowUp": 38, "ArrowRight": 39, "ArrowDown": 40, "Delete": 46}

func mouse(typ input.MouseType, x, y float64, down bool) *input.DispatchMouseEventParams {
	m := input.DispatchMouseEvent(typ, x, y)
	if typ != input.MouseMoved {
		m = m.WithButton(input.Left).WithClickCount(1)
	}
	if down {
		m = m.WithButtons(1)
	}
	return m
}

func (p *Page) Reset(pt *Pointer) {
	if !pt.Down {
		return
	}
	pt.Down = false
	_ = p.run(p.ctx, 400*time.Millisecond, input.DispatchMouseEvent(input.MouseMoved, 0, 0).WithButtons(1), mouse(input.MouseReleased, 0, 0, false))
}
