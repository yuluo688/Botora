package tailscale

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"botora/internal/platform"
	"tailscale.com/client/local"
	"tailscale.com/ipn"
	"tailscale.com/ipn/ipnstate"
)

type HostClientSnapshot struct {
	Installed  bool
	State      string
	DNSName    string
	HostName   string
	IPs        []netip.Addr
	HTTPSReady bool
	ServeURLs  []string
}

func (snap HostClientSnapshot) hasServePort(port int) bool {
	return slices.Contains(snap.ServeURLs, serveOrigin(snap.DNSName, port))
}

func serveOrigin(host string, port int) string {
	if port != DefaultServePort {
		host = net.JoinHostPort(host, strconv.Itoa(port))
	}
	return "https://" + host
}

// FindCLI locates the official Tailscale CLI binary on Windows, macOS, and Linux.
func FindCLI() string {
	if p, err := exec.LookPath("tailscale"); err == nil {
		return p
	}
	var candidates []string
	switch runtime.GOOS {
	case "windows":
		for _, env := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)")} {
			if env != "" {
				candidates = append(candidates, filepath.Join(env, "Tailscale", "tailscale.exe"))
			}
		}
	case "darwin":
		candidates = []string{
			"/Applications/Tailscale.app/Contents/MacOS/Tailscale",
			"/opt/homebrew/bin/tailscale",
			"/usr/local/bin/tailscale",
		}
	default:
		candidates = []string{
			"/usr/bin/tailscale",
			"/usr/sbin/tailscale",
			"/usr/local/bin/tailscale",
		}
	}
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() {
			return candidate
		}
	}
	return ""
}

// BuildServeCommand returns the copyable CLI command for exposing localListenAddr over HTTPS.
func BuildServeCommand(localListenAddr string, servePort int) string {
	target := "http://" + platform.LocalTCPAddress(localListenAddr)
	if servePort <= 0 || servePort == DefaultServePort {
		return "tailscale serve --bg " + target
	}
	return fmt.Sprintf("tailscale serve --bg --https=%d %s", servePort, target)
}

// InspectHostClient probes the local OS Tailscale daemon and network interfaces.
func InspectHostClient(ctx context.Context, localListenAddr string) HostClientSnapshot {
	snap := HostClientSnapshot{
		IPs: LocalInterfaceIPs(),
	}
	cliPath := FindCLI()
	if cliPath != "" || len(snap.IPs) > 0 {
		snap.Installed = true
	}

	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	lc := &local.Client{}
	st, err := lc.StatusWithoutPeers(probeCtx)
	if err != nil && cliPath != "" {
		st = readStatusViaCLI(probeCtx, cliPath)
	}
	if st != nil {
		snap.Installed = true
		snap.State = st.BackendState
		if len(st.TailscaleIPs) > 0 {
			snap.IPs = mergeAddrs(snap.IPs, st.TailscaleIPs)
		}
		if st.Self != nil {
			snap.DNSName = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(st.Self.DNSName)), ".")
			snap.HostName = strings.ToLower(strings.TrimSpace(st.Self.HostName))
		}
		snap.HTTPSReady = st.CurrentTailnet != nil && st.CurrentTailnet.MagicDNSEnabled && len(st.CertDomains) > 0
	}

	if sc, err := lc.GetServeConfig(probeCtx); err == nil && sc != nil {
		snap.ServeURLs = extractServeURLs(sc, localListenAddr)
	} else if cliPath != "" && st != nil {
		if sc := readServeViaCLI(probeCtx, cliPath); sc != nil {
			snap.ServeURLs = extractServeURLs(sc, localListenAddr)
		}
	}
	return snap
}

func readStatusViaCLI(ctx context.Context, cliPath string) *ipnstate.Status {
	cmd := exec.CommandContext(ctx, cliPath, "status", "--json", "--peers=false")
	configureCLIProcess(cmd)
	out, err := cmd.Output()
	if err != nil || len(out) == 0 {
		return nil
	}
	var st ipnstate.Status
	if json.Unmarshal(out, &st) != nil {
		return nil
	}
	return &st
}

func readServeViaCLI(ctx context.Context, cliPath string) *ipn.ServeConfig {
	cmd := exec.CommandContext(ctx, cliPath, "serve", "status", "--json")
	configureCLIProcess(cmd)
	out, err := cmd.Output()
	if err != nil || len(out) == 0 {
		return nil
	}
	var sc ipn.ServeConfig
	if json.Unmarshal(out, &sc) != nil {
		return nil
	}
	return &sc
}

func mergeAddrs(existing, extra []netip.Addr) []netip.Addr {
	seen := make(map[netip.Addr]struct{}, len(existing)+len(extra))
	var out []netip.Addr
	for _, list := range [][]netip.Addr{existing, extra} {
		for _, a := range list {
			u := a.Unmap()
			if !IsTailscaleIP(u) {
				continue
			}
			if _, ok := seen[u]; ok {
				continue
			}
			seen[u] = struct{}{}
			out = append(out, u)
		}
	}
	return out
}

func extractServeURLs(sc *ipn.ServeConfig, localListenAddr string) []string {
	if sc == nil {
		return nil
	}
	var urls []string
	for hp := range sc.Web {
		host, portStr, err := net.SplitHostPort(string(hp))
		if err != nil || host == "" {
			continue
		}
		port, err := strconv.ParseUint(portStr, 10, 16)
		if err != nil || port == 0 || !sc.IsServingHTTPS(uint16(port), "") || sc.View().HasFunnelForTarget(hp) {
			continue
		}
		root := sc.GetWebHandler("", hp, "/")
		if root != nil && proxyMatchesLocal(root.Proxy, localListenAddr, false) {
			urls = append(urls, serveOrigin(strings.TrimSuffix(strings.ToLower(host), "."), int(port)))
		}
	}
	slices.Sort(urls)
	return DedupeStrings(urls)
}

func proxyMatchesLocal(proxy, listenAddr string, allowWildcard bool) bool {
	address, ok := strings.CutPrefix(strings.TrimSuffix(proxy, "/"), "http://")
	if !ok {
		return false
	}
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return false
	}
	if host == "" || net.ParseIP(host).IsUnspecified() {
		// An earlier Botora version wrote the wildcard address into Serve directly.
		return allowWildcard && platform.LocalTCPAddress(listenAddr) != listenAddr &&
			platform.TCPListenerCovers(listenAddr, platform.LocalTCPAddress(address))
	}
	if strings.EqualFold(host, "localhost") {
		return platform.TCPListenerCovers(listenAddr, net.JoinHostPort("127.0.0.1", port)) ||
			platform.TCPListenerCovers(listenAddr, net.JoinHostPort("::1", port))
	}
	return address == listenAddr || (net.ParseIP(host).IsLoopback() && platform.TCPListenerCovers(listenAddr, address))
}

// applyServeConfig updates Botora's current and previous HTTPS ports in one LocalAPI write.
// A zero port means the corresponding rule should be absent.
func applyServeConfig(ctx context.Context, localListenAddr string, servePort, previousPort int) error {
	opCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	lc := &local.Client{}
	st, err := lc.StatusWithoutPeers(opCtx)
	if err != nil {
		if servePort != 0 && local.IsAccessDeniedError(err) {
			return fmt.Errorf("无权访问本机 Tailscale Serve 接口，请手工执行 %q 或使用「网段直连」/「内置 tsnet」", BuildServeCommand(localListenAddr, servePort))
		}
		return fmt.Errorf("无法连接本机 Tailscale 服务，请确认 Tailscale 已安装并启动: %w", err)
	}
	if st.Self == nil || strings.TrimSpace(st.Self.DNSName) == "" || (servePort != 0 && st.BackendState != "Running") {
		return errors.New("本机 Tailscale 尚未登录或未连接，请先在 Tailscale 客户端完成登录")
	}
	dnsName := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(st.Self.DNSName)), ".")
	if servePort != 0 {
		httpsReady := st.CurrentTailnet != nil && st.CurrentTailnet.MagicDNSEnabled && len(st.CertDomains) > 0
		if !httpsReady {
			return errors.New("当前 Tailnet 未启用 MagicDNS 或 HTTPS 证书；请先在 Tailscale 管理台 DNS 页面开启 MagicDNS 与 HTTPS Certificates，或改用「网段直连 HTTP」")
		}
	}

	sc, err := lc.GetServeConfig(opCtx)
	if err != nil {
		return formatServeWriteErr(err, localListenAddr, servePort)
	}
	if sc == nil {
		sc = new(ipn.ServeConfig)
	}
	changed, err := updateServeRules(sc, dnsName, localListenAddr, uint16(servePort), uint16(previousPort))
	if err != nil || !changed {
		return err
	}
	if err := lc.SetServeConfig(opCtx, sc); err != nil {
		return formatServeWriteErr(err, localListenAddr, servePort)
	}
	return nil
}

func updateServeRules(sc *ipn.ServeConfig, dnsName, listenAddr string, port, previousPort uint16) (bool, error) {
	changed := false
	if port != 0 {
		hp := ipn.HostPort(net.JoinHostPort(dnsName, strconv.Itoa(int(port))))
		root := sc.GetWebHandler("", hp, "/")
		_, foreground := sc.View().FindForegroundTCP(port)
		if foreground || sc.View().HasFunnelForTarget(hp) || (sc.TCP[port] != nil && !sc.IsServingHTTPS(port, "")) ||
			(root != nil && !proxyMatchesLocal(root.Proxy, listenAddr, true)) {
			return false, fmt.Errorf("Tailscale 端口 %d 已有其他转发规则，请选择其他 HTTPS 端口", port)
		}
		if root == nil || !sc.IsServingHTTPS(port, "") || !proxyMatchesLocal(root.Proxy, listenAddr, false) {
			proxy := "http://" + platform.LocalTCPAddress(listenAddr)
			sc.SetWebHandler(&ipn.HTTPHandler{Proxy: proxy}, dnsName, port, "/", true, "")
			changed = true
		}
	}
	if previousPort != 0 && previousPort != port {
		hp := ipn.HostPort(net.JoinHostPort(dnsName, strconv.Itoa(int(previousPort))))
		root := sc.GetWebHandler("", hp, "/")
		if root != nil && sc.IsServingHTTPS(previousPort, "") && !sc.View().HasFunnelForTarget(hp) &&
			proxyMatchesLocal(root.Proxy, listenAddr, true) {
			removeServeRoot(sc, hp, previousPort)
			changed = true
		}
	}
	return changed, nil
}

func removeServeRoot(sc *ipn.ServeConfig, hp ipn.HostPort, port uint16) {
	handlers := sc.Web[hp].Handlers
	delete(handlers, "/")
	if len(handlers) > 0 {
		return
	}
	delete(sc.Web, hp)
	suffix := ":" + strconv.Itoa(int(port))
	for host := range sc.Web {
		if strings.HasSuffix(string(host), suffix) {
			return
		}
	}
	delete(sc.TCP, port)
}

func formatServeWriteErr(err error, localListenAddr string, servePort int) error {
	if local.IsAccessDeniedError(err) {
		if servePort == 0 {
			return fmt.Errorf("无权清理本机 Tailscale Serve 配置: %w", err)
		}
		return fmt.Errorf("无权修改本机 Tailscale Serve 配置（请以管理员权限运行一次 %q，或在 Linux 上配置 operator 权限）", BuildServeCommand(localListenAddr, servePort))
	}
	return fmt.Errorf("配置 Tailscale Serve 失败: %w", err)
}
