package browser

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"strconv"
	"sync"
	"time"

	"botora/internal/botid"
	"botora/internal/fixture"
	"botora/internal/platform"
	"botora/internal/sites"
	cdpbrowser "github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/target"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/remote"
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
	AcquireProcess  func(context.Context) (release func(), err error)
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

func (m *Manager) rootContext(ctx context.Context) (context.Context, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx.Err() != nil {
		return nil, m.ctx.Err()
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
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
		if m.config.AcquireProcess != nil {
			release, err := m.config.AcquireProcess(ctx)
			if err != nil {
				return nil, err
			}
			defer release()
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
		opts = appendLowMemBrowserFlags(opts)
		if !m.config.DirectWorkspace {
			opts = append(opts, chromedp.Flag("proxy-server", m.proxy), chromedp.Flag("proxy-bypass-list", "<-loopback>"), chromedp.Flag("host-resolver-rules", "EXCLUDE 127.0.0.1, MAP * ~NOTFOUND"), chromedp.Flag("disable-quic", true))
		}
		if m.profile != "" {
			opts = append(opts, chromedp.UserDataDir(m.profile), chromedp.Flag("disable-sync", true), chromedp.Flag("disable-component-update", true), chromedp.Flag("disable-features", "DnsOverHttps"))
		}
		if m.identity != nil {
			opts = append(opts, chromedp.UserAgent(m.identity.UserAgent),
				chromedp.Flag("window-size", fmt.Sprintf("%d,%d", PublicWidth, PublicHeight)),
				chromedp.Flag("screen-info", fmt.Sprintf("{%dx%d}", PublicWidth, PublicHeight)),
				remote.WebSocket)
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
				remote.WebSocket,
				chromedp.Flag("window-position", "-32000,-32000"), chromedp.Flag("window-size", fmt.Sprintf("%d,%d", PublicWidth, PublicHeight+90)),
				chromedp.Flag("force-device-scale-factor", "1"), chromedp.Flag("disable-features", "CalculateNativeWinOcclusion"),
				chromedp.Flag("disable-backgrounding-occluded-windows", true), chromedp.Flag("disable-background-timer-throttling", true), chromedp.Flag("disable-renderer-backgrounding", true)}
			opts = appendLowMemBrowserFlags(opts)
			if m.profile != "" {
				opts = append(opts, chromedp.UserDataDir(m.profile))
			}
		}
		opts = append(opts, m.config.Allocator...)
		alloc, cancelAlloc := chromedp.NewExecAllocator(m.ctx, opts...)
		root, cancelRoot := chromedp.NewContext(alloc, chromedp.WithErrorf(func(string, ...any) {}))
		startup := time.AfterFunc(16*time.Second, cancelRoot)
		stopRequest := context.AfterFunc(ctx, cancelRoot)
		err := chromedp.Do(root)
		if !startup.Stop() && err == nil {
			err = context.DeadlineExceeded
		}
		if !stopRequest() && err == nil {
			err = ctx.Err()
		}
		if err != nil {
			cancelRoot()
			cancelAlloc()
			return nil, fmt.Errorf("浏览器进程启动失败（资料目录可能被其他浏览器占用，请检查旧 Botora 进程；不要删除资料）: %w", err)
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

// TrimIdle frees the shared Chromium process only when no page or caller owns it.
func (m *Manager) TrimIdle() bool {
	if !m.mu.TryLock() {
		return false
	}
	defer m.mu.Unlock()
	if m.uses != 0 || m.stop == nil {
		return false
	}
	_ = m.closeLocked()
	return true
}

func (m *Manager) shutdown() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.closeLocked()
}

func (m *Manager) Version() (string, error) {
	root, err := m.rootContext(m.ctx)
	if err != nil {
		return "", err
	}
	defer m.drop()
	ctx, cancel := context.WithTimeout(root, 2*time.Second)
	defer cancel()
	res, err := cdp.Call(ctx, chromedp.FromContext(root).Browser, cdpbrowser.GetVersion, cdp.Empty{})
	return res.Product, err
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
	err = p.run(ctx, 8*time.Second, chromedp.Navigate(fixture.URL+"?bot="+botID), chromedp.WaitReady(chromedp.CSS("#advance")))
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
	root, err := m.rootContext(ctx)
	if err != nil {
		return nil, err
	}
	exec := chromedp.FromContext(root).Browser
	setup, stopSetup := context.WithTimeout(ctx, 8*time.Second)
	defer stopSetup()
	created, err := cdp.Call(setup, exec, target.CreateBrowserContext, target.CreateBrowserContextParams{
		DisposeOnDetach: new(true),
		ProxyServer:     proxy,
		ProxyBypassList: "<-loopback>",
	})
	if err != nil {
		m.drop()
		return nil, err
	}
	isolation := created.BrowserContextID
	dispose := sync.OnceFunc(func() {
		cleanup, done := context.WithTimeout(root, 2*time.Second)
		defer done()
		_, _ = cdp.Call(cleanup, exec, target.DisposeBrowserContext, target.DisposeBrowserContextParams{BrowserContextID: isolation})
		m.drop()
	})
	return &Group{root: root, isolation: isolation, stream: m.stream, Close: dispose}, nil
}
