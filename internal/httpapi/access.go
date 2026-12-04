package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"

	"botora/internal/appsettings"
	"botora/internal/config"
	"botora/internal/platform"
	"botora/internal/tailscale"
)

type accessRuntime struct {
	server        *http.Server
	startupTS     *tailscale.Config
	startupAccess *appsettings.RemoteAccess

	// The origin lock protects the active policy and its request context.
	config        appsettings.RemoteAccess
	unlistedHosts bool
	ctx           context.Context
	cancel        context.CancelFunc

	// The application settings lock serializes listener replacements.
	listener    net.Listener
	listenError string
}

func loopbackOrigin(origin string) bool {
	parsed, err := url.Parse(origin)
	if err != nil {
		return false
	}
	host := parsed.Hostname()
	ip, err := netip.ParseAddr(host)
	return strings.EqualFold(host, "localhost") || (err == nil && ip.Unmap().IsLoopback())
}

func loopbackPeer(r *http.Request) bool {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	return err == nil && peer.Addr().Unmap().IsLoopback()
}

func unproxiedLoopback(r *http.Request) bool {
	return loopbackPeer(r) && !tailscale.IsTSNetRequest(r) &&
		r.Header.Get("Forwarded") == "" && r.Header.Get("X-Forwarded-For") == "" &&
		r.Header.Get("X-Forwarded-Proto") == "" && r.Header.Get("X-Real-IP") == "" &&
		r.Header.Get("CF-Connecting-IP") == "" && r.Header.Get("Tailscale-User-Login") == ""
}

func localAccessOrigins(address string) []string {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil
	}
	hosts := []string{host}
	if config.ListenAllInterfaces(address) {
		hosts = []string{"127.0.0.1", "::1", "localhost"}
	} else if ip := net.ParseIP(host); ip.IsLoopback() {
		if host == "127.0.0.1" || host == "::1" {
			hosts = append(hosts, "localhost")
		}
	} else {
		return nil
	}
	origins := make([]string, 0, len(hosts))
	for _, loopback := range hosts {
		if origin, err := tailscale.NormalizeOrigin("http://" + net.JoinHostPort(loopback, port)); err == nil {
			origins = append(origins, origin)
		}
	}
	return origins
}

func (a *API) configuredTailscale(saved appsettings.Settings) tailscale.Config {
	if a.access.startupTS != nil {
		return *a.access.startupTS
	}
	if saved.Tailscale != nil {
		return *saved.Tailscale
	}
	return tailscale.Config{Mode: tailscale.ModeOff}
}

func (a *API) listensOnAllInterfaces() bool {
	return a.access.server != nil && config.ListenAllInterfaces(a.access.server.Addr)
}

func (a *API) remoteAccessConfig(saved appsettings.Settings) appsettings.RemoteAccess {
	if saved.RemoteAccess != nil {
		return *saved.RemoteAccess
	}
	if a.access.startupAccess != nil {
		return *a.access.startupAccess
	}
	if a.listensOnAllInterfaces() || a.configuredTailscale(saved).Enabled() {
		return appsettings.RemoteAccess{}
	}
	for _, origin := range a.baseOrigins {
		if !loopbackOrigin(origin) {
			return appsettings.RemoteAccess{}
		}
	}
	return appsettings.RemoteAccess{LocalOnly: true}
}

func (a *API) allowsUnlistedHosts(policy appsettings.RemoteAccess) bool {
	if policy.LocalOnly || len(policy.Origins) != 0 || !a.listensOnAllInterfaces() {
		return false
	}
	for _, origin := range a.baseOrigins {
		if !loopbackOrigin(origin) {
			return false
		}
	}
	return true
}

func (a *API) activeTailscale(saved appsettings.Settings) tailscale.Config {
	config := a.configuredTailscale(saved)
	access := a.remoteAccessConfig(saved)
	if access.LocalOnly {
		return tailscale.Config{Mode: tailscale.ModeOff}
	}
	if !access.RequireHTTPS {
		return config
	}
	switch config.NormalizedMode() {
	case tailscale.ModeClient:
		if !config.ClientServeEnabled() {
			return tailscale.Config{Mode: tailscale.ModeOff}
		}
		config.ClientDirect = new(false)
	case tailscale.ModeTSNet:
		if !config.TSNetHTTPSEnabled() {
			return tailscale.Config{Mode: tailscale.ModeOff}
		}
		config.TSNetHTTP = new(false)
	}
	return config
}

func (a *API) startRemoteAccess() {
	config := a.remoteAccessConfig(a.settings.current)
	listener, err := a.prepareRemoteListener(config)
	if err != nil {
		a.access.listenError = err.Error()
		slog.Warn("远程直连监听未启动", "error", err)
	}
	a.activateRemoteAccess(config, listener)
}

func (a *API) prepareRemoteListener(policy appsettings.RemoteAccess) (net.Listener, error) {
	address := policy.HTTPListen()
	if address == "" {
		return nil, nil
	}
	if a.access.server == nil {
		return nil, errors.New("当前实例不支持远程直连监听")
	}
	if platform.TCPListenerCovers(a.access.server.Addr, address) {
		return nil, nil
	}
	if listener := a.access.listener; listener != nil && address == a.access.config.HTTPListen() {
		return listener, nil
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return nil, fmt.Errorf("无法监听 %s：%w", address, err)
	}
	return listener, nil
}

func (a *API) activateRemoteAccess(config appsettings.RemoteAccess, listener net.Listener) {
	a.originMu.Lock()
	oldCancel := a.access.cancel
	a.access.config = config
	a.access.unlistedHosts = a.allowsUnlistedHosts(config)
	a.access.ctx, a.access.cancel = context.WithCancel(context.Background())
	a.rebuildOrigins()
	a.originMu.Unlock()
	if oldCancel != nil {
		oldCancel()
	}

	if listener == a.access.listener {
		return
	}
	if a.access.listener != nil {
		_ = a.access.listener.Close()
	}
	a.access.listener = listener
	if listener != nil {
		go func() {
			if err := a.access.server.Serve(listener); err != nil && !errors.Is(err, net.ErrClosed) && !errors.Is(err, http.ErrServerClosed) {
				slog.Error("远程直连监听退出", "addr", listener.Addr(), "error", err)
			}
		}()
	}
}

func (a *API) requestOrigin(r *http.Request) string {
	scheme := "http"
	if a.isHTTPSRequest(r) {
		scheme = "https"
	}
	if strings.ContainsAny(r.Host, "*%") {
		return ""
	}
	origin, _ := tailscale.NormalizeOrigin(scheme + "://" + r.Host)
	return origin
}

func (a *API) serveWithAccessPolicy(w http.ResponseWriter, r *http.Request, next http.Handler) {
	origin := a.requestOrigin(r)
	a.originMu.RLock()
	config, accessCtx, origins, unlistedHosts := a.access.config, a.access.ctx, a.allowedOriginSet, a.access.unlistedHosts
	a.originMu.RUnlock()

	_, allowed := origins[origin]
	localOrigin := loopbackOrigin(origin)
	local := allowed && localOrigin && unproxiedLoopback(r)
	if local {
		next.ServeHTTP(w, r)
		return
	}
	if config.LocalOnly {
		a.problem(w, r, http.StatusForbidden, "local_access_only", "Botora 当前仅允许本机访问", nil)
		return
	}
	if config.RequireHTTPS && !strings.HasPrefix(origin, "https://") {
		target, _ := tailscale.NormalizeOrigin("https://" + r.Host)
		if _, ok := origins[target]; ok && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
			http.Redirect(w, r, target+r.URL.RequestURI(), http.StatusTemporaryRedirect)
			return
		}
		a.problem(w, r, http.StatusForbidden, "https_required", "远程访问需要使用已配置的 HTTPS 地址", nil)
		return
	}
	if (!allowed && !unlistedHosts) || origin == "" || localOrigin {
		a.problem(w, r, http.StatusForbidden, "access_address_not_allowed", "当前 IP 或域名未加入允许访问的地址", nil)
		return
	}

	ctx, cancel := context.WithCancel(r.Context())
	stop := context.AfterFunc(accessCtx, cancel)
	defer stop()
	defer cancel()
	next.ServeHTTP(w, r.WithContext(ctx))
}
