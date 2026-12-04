package tailscale

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"botora/internal/platform"
	"github.com/pion/transport/v5"
	"tailscale.com/ipn"
	"tailscale.com/net/netns"
	"tailscale.com/tsnet"
)

// RuntimeSnapshot captures the live network endpoints and transport provided by Tailscale.
type RuntimeSnapshot struct {
	AllowedOrigins []string
	ClientIPs      []net.IP
	ClientServeOn  bool
	TSNetTransport transport.Net
}

// Manager coordinates host Tailscale integration and embedded tsnet listeners.
type Manager struct {
	ctx           context.Context
	dataDir       string
	localAddr     string
	localHost     string
	localPort     int
	localOrigin   string
	configManaged bool

	handlerMu sync.RWMutex
	handler   http.Handler

	mu               sync.Mutex
	started          bool
	cfg              Config
	onChange         func(RuntimeSnapshot)
	clientListeners  map[string]*http.Server
	clientLoopCancel context.CancelFunc
	clientLoopDone   chan struct{}
	lastClientSnap   HostClientSnapshot
	lastErr          string

	tsnetSrv        *tsnet.Server
	tsnetHTTP       *http.Server
	tsnetHTTPS      *http.Server
	tsnetTransport  transport.Net
	tsnetLoopCancel context.CancelFunc
	tsnetLoopDone   chan struct{}
	tsnetGen        uint64
	tsnetState      string
	tsnetAuthURL    string
	tsnetDNSName    string
	tsnetIPs        []netip.Addr
	tsnetCertReady  bool
	tsnetHTTPSBound bool
}

// NewManager creates a Tailscale runtime manager bound to the server lifecycle.
func NewManager(ctx context.Context, dataDir, localListenAddr, localOrigin string, configManaged bool) *Manager {
	host, portStr, _ := net.SplitHostPort(localListenAddr)
	port, _ := strconv.Atoi(portStr)
	return &Manager{
		ctx:             ctx,
		dataDir:         dataDir,
		localAddr:       localListenAddr,
		localHost:       host,
		localPort:       port,
		localOrigin:     localOrigin,
		configManaged:   configManaged,
		clientListeners: make(map[string]*http.Server),
	}
}

// SetHandler sets the HTTP handler served by Tailscale listeners.
func (m *Manager) SetHandler(h http.Handler) {
	m.handlerMu.Lock()
	m.handler = h
	m.handlerMu.Unlock()
}

// ConfigManaged reports whether Tailscale settings are pinned by startup config.json.
func (m *Manager) ConfigManaged() bool {
	return m.configManaged
}

// SetOnChange registers a callback invoked whenever dynamic origins or ICE IPs change.
func (m *Manager) SetOnChange(fn func(RuntimeSnapshot)) {
	m.mu.Lock()
	m.onChange = fn
	m.mu.Unlock()
	m.emitSnapshot()
}

func (m *Manager) serveHTTP(w http.ResponseWriter, r *http.Request) {
	m.handlerMu.RLock()
	h := m.handler
	m.handlerMu.RUnlock()
	if h == nil {
		http.Error(w, "服务正在初始化", http.StatusServiceUnavailable)
		return
	}
	h.ServeHTTP(w, r)
}

// ApplyStartup initializes Tailscale at server boot without aborting local loopback serving on transient errors.
func (m *Manager) ApplyStartup(raw Config) {
	cfg, err := NormalizeAndValidate(raw)
	if err != nil {
		slog.Warn("Tailscale 启动配置无效，已跳过启用", "error", err)
		m.mu.Lock()
		m.lastErr = err.Error()
		m.mu.Unlock()
		return
	}
	if err := m.apply(cfg, true, false); err != nil {
		slog.Warn("Tailscale 启动接入未就绪，将在后台重试", "mode", cfg.Mode, "error", err)
	}
}

// Apply validates and activates cfg, cleanly tearing down any previous mode.
func (m *Manager) Apply(raw Config) error {
	return m.ApplyForRequest(raw, false)
}

// ApplyForRequest validates and activates cfg, deferring listener/tsnet teardown
// when the caller's HTTP response is currently being served over that transport.
func (m *Manager) ApplyForRequest(raw Config, onSelfTSNet bool) error {
	cfg, err := NormalizeAndValidate(raw)
	if err != nil {
		return err
	}
	return m.apply(cfg, false, onSelfTSNet)
}

func (m *Manager) apply(cfg Config, startup, onSelfTSNet bool) error {
	m.mu.Lock()
	if m.started && EqualConfig(m.cfg, cfg) && m.lastErr == "" {
		m.mu.Unlock()
		return nil
	}
	prevCfg := m.cfg
	prevWasClient := m.started && prevCfg.NormalizedMode() == ModeClient
	prevWasTSNet := m.started && prevCfg.NormalizedMode() == ModeTSNet
	var previousServePort int
	if prevWasClient && prevCfg.ClientServeEnabled() {
		previousServePort = prevCfg.EffectiveServePort()
	}
	m.started = true
	m.cfg = cfg.Clone()
	m.lastErr = ""
	m.tsnetGen++
	gen := m.tsnetGen

	var asyncSrvs []*http.Server
	var asyncTSSrv *tsnet.Server

	deferTSNetStart := onSelfTSNet && prevWasTSNet && cfg.Mode == ModeTSNet
	if prevWasTSNet && cfg.Mode == ModeTSNet && !deferTSNetStart {
		// Same tsnet dir cannot be opened concurrently; close the previous instance first.
		m.stopTSNetLocked()
	}

	var applyErr error
	switch cfg.Mode {
	case ModeOff:
		if prevWasClient {
			asyncSrvs = append(asyncSrvs, m.detachClientLocked()...)
		}
		if prevWasTSNet {
			tsSrvs, tsSrv := m.detachTSNetLocked()
			asyncSrvs = append(asyncSrvs, tsSrvs...)
			asyncTSSrv = tsSrv
		}
	case ModeClient:
		applyErr = m.startClientLocked(cfg, previousServePort, startup)
		if applyErr == nil && prevWasTSNet {
			tsSrvs, tsSrv := m.detachTSNetLocked()
			asyncSrvs = append(asyncSrvs, tsSrvs...)
			asyncTSSrv = tsSrv
		}
	case ModeTSNet:
		if deferTSNetStart {
			tsSrvs, tsSrv := m.detachTSNetLocked()
			asyncSrvs = append(asyncSrvs, tsSrvs...)
			asyncTSSrv = tsSrv
			m.tsnetState = "Starting"
		} else {
			applyErr = m.startTSNetLocked(cfg)
		}
		if applyErr == nil && prevWasClient {
			asyncSrvs = append(asyncSrvs, m.detachClientLocked()...)
		}
	}
	if applyErr != nil {
		m.lastErr = applyErr.Error()
		if !startup {
			m.cfg = prevCfg
		} else if cfg.Mode == ModeClient && prevWasTSNet {
			tsSrvs, tsSrv := m.detachTSNetLocked()
			asyncSrvs = append(asyncSrvs, tsSrvs...)
			asyncTSSrv = tsSrv
		} else if cfg.Mode == ModeTSNet && prevWasClient {
			asyncSrvs = append(asyncSrvs, m.detachClientLocked()...)
		}
		m.mu.Unlock()
		runAsyncTeardown(asyncSrvs, asyncTSSrv, nil)
		m.emitSnapshot()
		return applyErr
	}
	if previousServePort != 0 && cfg.Mode != ModeClient {
		if rmErr := applyServeConfig(m.ctx, m.localAddr, 0, previousServePort); rmErr != nil {
			slog.Warn("无法自动清理旧的 Tailscale Serve 规则", "error", rmErr)
		}
	}
	m.mu.Unlock()
	if deferTSNetStart {
		runAsyncTeardown(asyncSrvs, asyncTSSrv, func() {
			m.mu.Lock()
			if m.tsnetGen != gen || m.cfg.NormalizedMode() != ModeTSNet {
				m.mu.Unlock()
				return
			}
			if err := m.startTSNetLocked(cfg); err != nil {
				m.lastErr = err.Error()
			}
			m.mu.Unlock()
			m.emitSnapshot()
		})
	} else {
		runAsyncTeardown(asyncSrvs, asyncTSSrv, nil)
	}
	m.emitSnapshot()
	return nil
}

// Close shuts down all dynamic Tailscale listeners and embedded tsnet state.
func (m *Manager) Close() {
	m.mu.Lock()
	m.tsnetGen++
	m.stopLocked()
	m.started = false
	m.cfg = Config{Mode: ModeOff}
	m.mu.Unlock()
	m.emitSnapshot()
}

// LogoutTSNet logs out the embedded tsnet node and clears its state directory so it can re-enroll.
func (m *Manager) LogoutTSNet(ctx context.Context) error {
	return m.LogoutTSNetForRequest(ctx, false)
}

// LogoutTSNetForRequest logs out tsnet, deferring server teardown if invoked over the tsnet HTTP server itself.
func (m *Manager) LogoutTSNetForRequest(ctx context.Context, onSelfTSNet bool) error {
	m.mu.Lock()
	cfg := m.cfg.Clone()
	srv := m.tsnetSrv
	m.tsnetGen++
	gen := m.tsnetGen
	m.mu.Unlock()

	if onSelfTSNet && srv != nil {
		m.mu.Lock()
		tsSrvs, tsSrv := m.detachTSNetLocked()
		m.tsnetState = "Starting"
		m.mu.Unlock()
		runAsyncTeardown(tsSrvs, nil, func() {
			if lc, err := tsSrv.LocalClient(); err == nil {
				logoutCtx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
				_ = lc.Logout(logoutCtx)
				cancel()
			}
			if tsSrv != nil {
				_ = tsSrv.Close()
			}
			_ = os.RemoveAll(filepath.Join(m.dataDir, "tsnet"))
			m.mu.Lock()
			if m.tsnetGen == gen && cfg.NormalizedMode() == ModeTSNet {
				m.lastErr = ""
				if err := m.startTSNetLocked(cfg); err != nil {
					m.lastErr = err.Error()
				}
			}
			m.mu.Unlock()
			m.emitSnapshot()
		})
		m.emitSnapshot()
		return nil
	}

	if srv != nil {
		if lc, err := srv.LocalClient(); err == nil {
			logoutCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
			_ = lc.Logout(logoutCtx)
			cancel()
		}
	}

	m.mu.Lock()
	m.stopTSNetLocked()
	tsDir := filepath.Join(m.dataDir, "tsnet")
	_ = os.RemoveAll(tsDir)
	reapply := cfg.NormalizedMode() == ModeTSNet
	if reapply {
		m.lastErr = ""
		if err := m.startTSNetLocked(cfg); err != nil {
			m.lastErr = err.Error()
			m.mu.Unlock()
			m.emitSnapshot()
			return err
		}
	}
	m.mu.Unlock()
	m.emitSnapshot()
	return nil
}

func (m *Manager) stopLocked() {
	m.stopClientLocked()
	m.stopTSNetLocked()
}

func (m *Manager) detachClientLocked() []*http.Server {
	if m.clientLoopCancel != nil {
		m.clientLoopCancel()
		done := m.clientLoopDone
		m.clientLoopCancel = nil
		m.clientLoopDone = nil
		m.mu.Unlock()
		if done != nil {
			<-done
		}
		m.mu.Lock()
	}
	servers := make([]*http.Server, 0, len(m.clientListeners))
	for _, server := range m.clientListeners {
		servers = append(servers, server)
	}
	clear(m.clientListeners)
	m.lastClientSnap = HostClientSnapshot{}
	return servers
}

func (m *Manager) stopClientLocked() {
	srvs := m.detachClientLocked()
	if len(srvs) > 0 {
		m.mu.Unlock()
		shutdownServers(srvs)
		m.mu.Lock()
	}
}

func (m *Manager) detachTSNetLocked() ([]*http.Server, *tsnet.Server) {
	if m.tsnetLoopCancel != nil {
		m.tsnetLoopCancel()
		done := m.tsnetLoopDone
		m.tsnetLoopCancel = nil
		m.tsnetLoopDone = nil
		m.mu.Unlock()
		if done != nil {
			<-done
		}
		m.mu.Lock()
	}
	httpSrv, httpsSrv, srv := m.tsnetHTTP, m.tsnetHTTPS, m.tsnetSrv
	m.tsnetHTTP, m.tsnetHTTPS, m.tsnetSrv = nil, nil, nil
	m.tsnetTransport = nil
	m.tsnetState, m.tsnetAuthURL, m.tsnetDNSName = "", "", ""
	m.tsnetIPs = nil
	m.tsnetCertReady, m.tsnetHTTPSBound = false, false

	var srvs []*http.Server
	if httpSrv != nil {
		srvs = append(srvs, httpSrv)
	}
	if httpsSrv != nil {
		srvs = append(srvs, httpsSrv)
	}
	return srvs, srv
}

func (m *Manager) stopTSNetLocked() {
	srvs, srv := m.detachTSNetLocked()
	if len(srvs) > 0 || srv != nil {
		m.mu.Unlock()
		shutdownServers(srvs)
		if srv != nil {
			_ = srv.Close()
		}
		m.mu.Lock()
	}
}

func runAsyncTeardown(srvs []*http.Server, srv *tsnet.Server, after func()) {
	if len(srvs) == 0 && srv == nil && after == nil {
		return
	}
	go func() {
		shutdownServersTimeout(srvs, 5*time.Second)
		if srv != nil {
			_ = srv.Close()
		}
		if after != nil {
			after()
		}
	}()
}

func shutdownServers(srvs []*http.Server) {
	shutdownServersTimeout(srvs, 2*time.Second)
}

func shutdownServersTimeout(srvs []*http.Server, timeout time.Duration) {
	if len(srvs) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var wg sync.WaitGroup
	for _, srv := range srvs {
		wg.Add(1)
		go func(s *http.Server) {
			defer wg.Done()
			if err := s.Shutdown(ctx); err != nil {
				_ = s.Close()
			}
		}(srv)
	}
	wg.Wait()
}

func (m *Manager) newHTTPServer(isTSNet bool) *http.Server {
	return &http.Server{
		Handler:           http.HandlerFunc(m.serveHTTP),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       30 * time.Second,
		BaseContext: func(_ net.Listener) context.Context {
			if isTSNet {
				return WithTSNetContext(m.ctx)
			}
			return m.ctx
		},
	}
}

func (m *Manager) startClientLocked(cfg Config, previousServePort int, startup bool) error {
	snap := InspectHostClient(m.ctx, m.localAddr)
	toStop, err := m.reconcileClientLocked(m.ctx, cfg, snap, previousServePort, startup)
	if err != nil && !startup {
		return err
	}
	runAsyncTeardown(toStop, nil, nil)

	if m.clientLoopCancel == nil {
		loopCtx, cancel := context.WithCancel(m.ctx)
		done := make(chan struct{})
		m.clientLoopCancel = cancel
		m.clientLoopDone = done
		go m.watchClient(loopCtx, done)
	}
	return err
}

func (m *Manager) clientTargetPort(cfg Config) int {
	if cfg.ClientPort > 0 {
		return cfg.ClientPort
	}
	return m.localPort
}

func (m *Manager) clientDirectAddresses(cfg Config, snap HostClientSnapshot) []string {
	port := m.clientTargetPort(cfg)
	if !cfg.ClientDirectEnabled() || port <= 0 {
		return nil
	}
	addresses := make([]string, 0, len(snap.IPs))
	for _, ip := range snap.IPs {
		addresses = append(addresses, net.JoinHostPort(ip.String(), strconv.Itoa(port)))
	}
	return addresses
}

func (m *Manager) reconcileClientLocked(ctx context.Context, cfg Config, snap HostClientSnapshot, previousServePort int, allowPartial bool) ([]*http.Server, error) {
	desired := make(map[string]struct{})
	for _, address := range m.clientDirectAddresses(cfg, snap) {
		if !platform.TCPListenerCovers(m.localAddr, address) {
			desired[address] = struct{}{}
		}
	}

	// Keep the current listeners until every new socket and the Serve update are ready.
	opened := make(map[string]net.Listener)
	defer func() {
		for _, listener := range opened {
			_ = listener.Close()
		}
	}()
	var listenErr error
	for addr := range desired {
		if m.clientListeners[addr] != nil {
			continue
		}
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			listenErr = fmt.Errorf("无法在 Tailscale 地址 %s 启动监听: %w", addr, err)
			break
		}
		opened[addr] = ln
	}
	if listenErr != nil && !allowPartial {
		return nil, listenErr
	}

	var servePort int
	if cfg.ClientServeEnabled() {
		servePort = cfg.EffectiveServePort()
	}
	var serveErr error
	if (previousServePort != 0 && previousServePort != servePort) || (servePort != 0 && !snap.hasServePort(servePort)) {
		serveErr = applyServeConfig(ctx, m.localAddr, servePort, previousServePort)
		if serveErr != nil && !allowPartial {
			return nil, serveErr
		}
		if serveErr == nil {
			snap = InspectHostClient(ctx, m.localAddr)
		}
	}

	var toStop []*http.Server
	if listenErr == nil {
		for addr, srv := range m.clientListeners {
			if _, ok := desired[addr]; !ok {
				delete(m.clientListeners, addr)
				toStop = append(toStop, srv)
			}
		}
		for addr, listener := range opened {
			srv := m.newHTTPServer(false)
			m.clientListeners[addr] = srv
			delete(opened, addr)
			go func() {
				if err := srv.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
					slog.Warn("Tailscale 直连监听退出", "addr", addr, "error", err)
				}
			}()
			slog.Info("Tailscale 直连监听已就绪", "url", "http://"+addr)
		}
	}
	m.lastClientSnap = snap
	return toStop, errors.Join(listenErr, serveErr)
}

func (m *Manager) watchClient(ctx context.Context, done chan struct{}) {
	defer close(done)
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			snap := InspectHostClient(ctx, m.localAddr)
			m.mu.Lock()
			if m.cfg.NormalizedMode() != ModeClient {
				m.mu.Unlock()
				return
			}
			previous := m.lastClientSnap
			toStop, err := m.reconcileClientLocked(ctx, m.cfg, snap, 0, true)
			changed := !sameClientSnap(previous, m.lastClientSnap)
			if err != nil {
				m.lastErr = err.Error()
			} else {
				m.lastErr = ""
			}
			m.mu.Unlock()
			runAsyncTeardown(toStop, nil, nil)
			if changed {
				m.emitSnapshot()
			}
		}
	}
}

func sameClientSnap(a, b HostClientSnapshot) bool {
	return a.Installed == b.Installed && a.State == b.State && a.DNSName == b.DNSName &&
		a.HostName == b.HostName && a.HTTPSReady == b.HTTPSReady && slices.Equal(a.IPs, b.IPs) && slices.Equal(a.ServeURLs, b.ServeURLs)
}

func (m *Manager) startTSNetLocked(cfg Config) error {
	// Respect per-destination OS routing on multi-NIC hosts (e.g. VM/VPN/second adapters on Windows).
	netns.SetBindToInterfaceByRoute(func(format string, args ...any) {
		slog.Debug("tailscale-netns", "detail", fmt.Sprintf(format, args...))
	}, true)

	tsDir := filepath.Join(m.dataDir, "tsnet")
	if err := os.MkdirAll(tsDir, 0700); err != nil {
		return fmt.Errorf("无法创建 tsnet 状态目录: %w", err)
	}
	srv := &tsnet.Server{
		Dir:        tsDir,
		Hostname:   cfg.EffectiveHostname(),
		AuthKey:    cfg.AuthKey,
		ControlURL: cfg.ControlURL,
		UserLogf: func(format string, args ...any) {
			msg := fmt.Sprintf(format, args...)
			slog.Info("tsnet", "message", msg)
		},
		Logf: func(format string, args ...any) {
			slog.Debug("tsnet", "detail", fmt.Sprintf(format, args...))
		},
	}
	if err := srv.Start(); err != nil {
		_ = srv.Close()
		return fmt.Errorf("启动内置 tsnet 节点失败: %w", err)
	}
	m.tsnetSrv = srv
	m.tsnetState = "Starting"

	if cfg.TSNetHTTPEnabled() {
		ln, err := srv.Listen("tcp", ":80")
		if err != nil {
			_ = srv.Close()
			m.tsnetSrv = nil
			return fmt.Errorf("tsnet 监听 HTTP 端口 80 失败: %w", err)
		}
		httpSrv := m.newHTTPServer(true)
		m.tsnetHTTP = httpSrv
		go func() {
			if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				slog.Warn("tsnet HTTP 服务已停止", "error", err)
			}
		}()
	}

	loopCtx, cancel := context.WithCancel(m.ctx)
	done := make(chan struct{})
	m.tsnetLoopCancel = cancel
	m.tsnetLoopDone = done
	go m.watchTSNet(loopCtx, done, srv, cfg)
	return nil
}

func (m *Manager) watchTSNet(ctx context.Context, done chan struct{}, srv *tsnet.Server, cfg Config) {
	defer close(done)
	lc, err := srv.LocalClient()
	if err != nil {
		m.mu.Lock()
		m.lastErr = fmt.Sprintf("读取 tsnet 状态失败: %v", err)
		m.mu.Unlock()
		return
	}

	refresh := func() {
		stCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		st, err := lc.StatusWithoutPeers(stCtx)
		cancel()
		if err != nil || st == nil {
			return
		}
		var dnsName string
		if st.Self != nil {
			dnsName = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(st.Self.DNSName)), ".")
		}
		certReady := st.CurrentTailnet != nil && st.CurrentTailnet.MagicDNSEnabled && len(st.CertDomains) > 0
		var ips []netip.Addr
		for _, ip := range st.TailscaleIPs {
			u := ip.Unmap()
			if IsTailscaleIP(u) {
				ips = append(ips, u)
			}
		}

		m.mu.Lock()
		if m.tsnetSrv != srv {
			m.mu.Unlock()
			return
		}
		prevAuth := m.tsnetAuthURL
		m.tsnetState = st.BackendState
		m.tsnetAuthURL = st.AuthURL
		m.tsnetDNSName = dnsName
		m.tsnetIPs = ips
		m.tsnetCertReady = certReady
		if st.BackendState == "Running" {
			m.tsnetAuthURL = ""
			if m.tsnetTransport == nil && len(ips) > 0 {
				if tr, err := NewTSNetTransport(srv); err == nil {
					m.tsnetTransport = tr
				}
			}
			if cfg.TSNetHTTPSEnabled() && certReady && !m.tsnetHTTPSBound {
				m.tsnetHTTPSBound = true
				m.mu.Unlock()
				m.bindTSNetHTTPS(ctx, srv, lc)
				m.mu.Lock()
				if m.tsnetSrv == srv && m.tsnetHTTPSBound {
					m.lastErr = ""
				}
			} else if cfg.TSNetHTTPSEnabled() && !cfg.TSNetHTTPEnabled() && !certReady {
				m.lastErr = "当前 Tailnet 未启用 MagicDNS 或 HTTPS 证书，请启用 HTTP (:80) 或在 Tailscale 控制台开启 HTTPS Certificates"
			} else {
				m.lastErr = ""
			}
		}
		m.mu.Unlock()

		if st.AuthURL != "" && st.AuthURL != prevAuth {
			slog.Info("tsnet 等待登录授权", "auth_url", st.AuthURL)
		}
		m.emitSnapshot()
	}

	refresh()
	watcher, err := lc.WatchIPNBus(ctx, ipn.NotifyInitialState)
	if err != nil {
		return
	}
	defer watcher.Close()

	for {
		n, err := watcher.Next()
		if err != nil {
			return
		}
		if n.ErrMessage != nil && *n.ErrMessage != "" {
			m.mu.Lock()
			if m.tsnetSrv == srv {
				m.lastErr = *n.ErrMessage
			}
			m.mu.Unlock()
		}
		if n.State != nil || n.BrowseToURL != nil || n.SelfChange != nil || n.LoginFinished != nil || n.Prefs != nil {
			if n.BrowseToURL != nil && *n.BrowseToURL != "" {
				m.mu.Lock()
				if m.tsnetSrv == srv {
					m.tsnetAuthURL = *n.BrowseToURL
				}
				m.mu.Unlock()
			}
			refresh()
		}
	}
}

func (m *Manager) bindTSNetHTTPS(ctx context.Context, srv *tsnet.Server, lc interface {
	GetCertificate(*tls.ClientHelloInfo) (*tls.Certificate, error)
}) {
	ln, err := srv.Listen("tcp", ":443")
	if err != nil {
		m.mu.Lock()
		if m.tsnetSrv == srv {
			m.tsnetHTTPSBound = false
			m.lastErr = fmt.Sprintf("tsnet 监听 HTTPS 端口 443 失败: %v", err)
		}
		m.mu.Unlock()
		return
	}
	tlsLn := tls.NewListener(ln, &tls.Config{
		GetCertificate: lc.GetCertificate,
	})
	httpsSrv := m.newHTTPServer(true)

	m.mu.Lock()
	if m.tsnetSrv != srv || ctx.Err() != nil {
		m.mu.Unlock()
		_ = tlsLn.Close()
		return
	}
	m.tsnetHTTPS = httpsSrv
	dns := m.tsnetDNSName
	m.mu.Unlock()

	if dns != "" {
		slog.Info("tsnet HTTPS 服务已就绪", "url", "https://"+dns)
	}
	go func() {
		if err := httpsSrv.Serve(tlsLn); err != nil && !errors.Is(err, http.ErrServerClosed) {
			slog.Warn("tsnet HTTPS 服务已停止", "error", err)
		}
	}()
	m.emitSnapshot()
}

// Status reports the current Tailscale integration without changing listeners.
func (m *Manager) Status() Status {
	m.mu.Lock()
	cfg := m.cfg.Clone()
	lastErr := m.lastErr
	tsState := m.tsnetState
	tsAuthURL := m.tsnetAuthURL
	tsDNS := m.tsnetDNSName
	tsIPs := append([]netip.Addr(nil), m.tsnetIPs...)
	tsCertReady := m.tsnetCertReady
	tsHTTPSBound := m.tsnetHTTPSBound
	snap := m.lastClientSnap
	var directAddresses []string
	if cfg.Mode == ModeClient {
		for _, addr := range m.clientDirectAddresses(cfg, snap) {
			if m.clientListeners[addr] != nil || platform.TCPListenerCovers(m.localAddr, addr) {
				directAddresses = append(directAddresses, addr)
			}
		}
	}
	m.mu.Unlock()

	if cfg.Mode != ModeClient {
		snap = InspectHostClient(m.ctx, m.localAddr)
	}

	st := Status{
		Mode:             cfg.NormalizedMode(),
		Error:            lastErr,
		LocalURL:         m.localOrigin,
		ClientInstalled:  snap.Installed,
		ClientState:      snap.State,
		ClientDNSName:    snap.DNSName,
		ClientIPs:        addrsToStrings(snap.IPs),
		ClientServeURLs:  snap.ServeURLs,
		ClientServeCmd:   BuildServeCommand(m.localAddr, cfg.EffectiveServePort()),
		ClientHTTPSReady: snap.HTTPSReady,
		ConfigManaged:    m.configManaged,
	}

	switch st.Mode {
	case ModeOff:
		st.State = "disabled"
		st.Summary = "当前未启用 Tailscale 接入。"
	case ModeClient:
		urls := slices.Clone(snap.ServeURLs)
		if len(directAddresses) > 0 && snap.DNSName != "" {
			directAddresses = append([]string{net.JoinHostPort(snap.DNSName, strconv.Itoa(m.clientTargetPort(cfg)))}, directAddresses...)
		}
		for _, addr := range directAddresses {
			if origin, err := NormalizeOrigin("http://" + addr); err == nil {
				urls = append(urls, origin)
			}
		}
		st.AccessURLs = DedupeStrings(urls)
		switch {
		case len(st.AccessURLs) > 0:
			st.Active = true
			st.State = "running"
			st.Summary = "已通过本机 Tailscale 接入，可从其他 Tailnet 设备访问。"
		case lastErr != "":
			st.State = "error"
			st.Summary = "本机 Tailscale 接入配置未就绪。"
		case !snap.Installed:
			st.State = "unavailable"
			st.Summary = "未检测到本机 Tailscale 客户端或虚拟网卡；可安装 Tailscale 后重试，或改用「内置 tsnet」模式。"
		case snap.State != "" && snap.State != "Running":
			st.State = "needs_login"
			st.Summary = "检测到本机 Tailscale 尚未登录或未启动连接。"
		default:
			st.State = "unavailable"
			st.Summary = "尚未获取到本机 Tailscale 私网 IP，请确认客户端已连接。"
		}
	case ModeTSNet:
		st.TSNetState = tsState
		st.AuthURL = tsAuthURL
		st.TSNetDNSName = tsDNS
		st.TSNetIPs = addrsToStrings(tsIPs)
		st.TSNetCertReady = tsCertReady
		var urls []string
		if tsState == "Running" {
			if tsHTTPSBound && tsDNS != "" {
				urls = append(urls, "https://"+tsDNS)
			}
			if cfg.TSNetHTTPEnabled() {
				if tsDNS != "" {
					urls = append(urls, "http://"+tsDNS)
				}
				for _, ip := range tsIPs {
					if ip.Is4() {
						urls = append(urls, "http://"+ip.String())
					}
				}
				for _, ip := range tsIPs {
					if ip.Is6() {
						urls = append(urls, "http://["+ip.String()+"]")
					}
				}
			}
		}
		st.TSNetURLs = DedupeStrings(urls)
		st.AccessURLs = st.TSNetURLs
		switch tsState {
		case "Running":
			st.Active = len(st.AccessURLs) > 0
			st.State = "running"
			switch {
			case tsHTTPSBound && cfg.TSNetHTTPEnabled():
				st.Summary = "内置 Tailscale 节点已在线，HTTPS 与 HTTP 访问均已就绪。"
			case tsHTTPSBound:
				st.Summary = "内置 Tailscale 节点已在线，HTTPS 访问已就绪。"
			case cfg.TSNetHTTPSEnabled() && !tsCertReady:
				st.Summary = "内置 Tailscale 节点已在线，Tailnet 尚未启用 HTTPS 证书。"
			default:
				st.Summary = "内置 Tailscale 节点已在线。"
			}
		case "NeedsLogin":
			st.State = "needs_login"
			st.Summary = "节点等待 Tailscale 登录授权，请打开下方授权链接完成接入。"
		case "NeedsMachineAuth":
			st.State = "needs_approval"
			st.Summary = "节点已登录，等待 Tailnet 管理员批准此设备接入。"
		default:
			if lastErr != "" {
				st.State = "error"
				st.Summary = "内置 Tailscale 节点启动出现异常。"
			} else {
				st.State = "starting"
				st.Summary = "正在启动内置 Tailscale 节点并连接控制平面…"
			}
		}
	}
	st.AllowedOrigins = m.computeAllowedOrigins(cfg, snap, tsDNS, tsIPs, tsHTTPSBound)
	return st
}

func (m *Manager) computeAllowedOrigins(cfg Config, snap HostClientSnapshot, tsDNS string, tsIPs []netip.Addr, tsHTTPSBound bool) []string {
	var origins []string
	if m.localOrigin != "" {
		if norm, err := NormalizeOrigin(m.localOrigin); err == nil {
			origins = append(origins, norm)
		}
	}
	if mainHost := m.localHost; mainHost != "" && m.localPort > 0 {
		if ip, err := netip.ParseAddr(mainHost); err == nil && (ip.IsLoopback() || IsTailscaleIP(ip)) {
			origins = append(origins, "http://"+net.JoinHostPort(ip.Unmap().String(), strconv.Itoa(m.localPort)))
		}
	}
	if cfg.NormalizedMode() == ModeClient {
		origins = append(origins, snap.ServeURLs...)
	}

	if cfg.NormalizedMode() == ModeClient && cfg.ClientDirectEnabled() {
		for _, address := range m.clientDirectAddresses(cfg, snap) {
			origins = append(origins, "http://"+address)
		}
		port := m.clientTargetPort(cfg)
		if port > 0 {
			if snap.DNSName != "" {
				origins = append(origins, "http://"+net.JoinHostPort(snap.DNSName, strconv.Itoa(port)))
				if short, _, ok := strings.Cut(snap.DNSName, "."); ok && short != "" {
					origins = append(origins, "http://"+net.JoinHostPort(short, strconv.Itoa(port)))
				}
			}
			if snap.HostName != "" {
				origins = append(origins, "http://"+net.JoinHostPort(snap.HostName, strconv.Itoa(port)))
			}
		}
	}

	if cfg.NormalizedMode() == ModeTSNet {
		if tsDNS != "" {
			if tsHTTPSBound {
				origins = append(origins, "https://"+tsDNS)
			}
			if cfg.TSNetHTTPEnabled() {
				origins = append(origins, "http://"+tsDNS)
				if short, _, ok := strings.Cut(tsDNS, "."); ok && short != "" {
					origins = append(origins, "http://"+short)
				}
			}
		}
		if cfg.TSNetHTTPEnabled() {
			for _, ip := range tsIPs {
				if ip.Is6() {
					origins = append(origins, "http://["+ip.String()+"]")
				} else {
					origins = append(origins, "http://"+ip.String())
				}
			}
		}
	}

	out := make([]string, 0, len(origins))
	for _, raw := range origins {
		if norm, err := NormalizeOrigin(raw); err == nil {
			out = append(out, norm)
		}
	}
	return DedupeStrings(out)
}

func (m *Manager) emitSnapshot() {
	m.mu.Lock()
	cb := m.onChange
	cfg := m.cfg.Clone()
	snap := m.lastClientSnap
	tsDNS := m.tsnetDNSName
	tsIPs := append([]netip.Addr(nil), m.tsnetIPs...)
	tsHTTPSBound := m.tsnetHTTPSBound
	tr := m.tsnetTransport
	m.mu.Unlock()

	if cb == nil {
		return
	}
	var iceIPs []net.IP
	if cfg.NormalizedMode() == ModeClient {
		for _, ip := range snap.IPs {
			iceIPs = append(iceIPs, net.IP(ip.AsSlice()))
		}
	}
	cb(RuntimeSnapshot{
		AllowedOrigins: m.computeAllowedOrigins(cfg, snap, tsDNS, tsIPs, tsHTTPSBound),
		ClientIPs:      iceIPs,
		ClientServeOn:  cfg.NormalizedMode() == ModeClient && (len(snap.ServeURLs) > 0 || cfg.ClientServeEnabled()),
		TSNetTransport: tr,
	})
}

func addrsToStrings(addrs []netip.Addr) []string {
	if len(addrs) == 0 {
		return nil
	}
	out := make([]string, len(addrs))
	for i, a := range addrs {
		out[i] = a.String()
	}
	return out
}
