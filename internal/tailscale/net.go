package tailscale

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/pion/transport/v5"
	"github.com/pion/transport/v5/stdnet"
	"tailscale.com/tsnet"
)

var (
	tsCGNATPrefix = netip.MustParsePrefix("100.64.0.0/10")
	tsULAPrefix   = netip.MustParsePrefix("fd7a:115c:a1e0::/48")
)

// IsTailscaleIP reports whether addr is inside Tailscale's CGNAT IPv4 range
// (100.64.0.0/10) or Tailscale IPv6 ULA prefix (fd7a:115c:a1e0::/48).
func IsTailscaleIP(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	u := addr.Unmap()
	return tsCGNATPrefix.Contains(u) || tsULAPrefix.Contains(u)
}

// IsTailscaleNetIP reports whether ip is a Tailscale CGNAT or ULA IP address.
func IsTailscaleNetIP(ip net.IP) bool {
	if len(ip) == 0 {
		return false
	}
	addr, ok := netip.AddrFromSlice(ip)
	return ok && IsTailscaleIP(addr)
}

// IsTailscaleDomain reports whether host is a Tailscale MagicDNS FQDN (*.ts.net).
func IsTailscaleDomain(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	return strings.HasSuffix(h, ".ts.net") && len(h) > len(".ts.net")
}

// IsTailscaleHost reports whether host is a Tailscale IP or *.ts.net MagicDNS name.
func IsTailscaleHost(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if h == "" {
		return false
	}
	if addr, err := netip.ParseAddr(h); err == nil {
		return IsTailscaleIP(addr)
	}
	return IsTailscaleDomain(h)
}

// LocalInterfaceIPs discovers active Tailscale interface IP addresses on the host OS.
func LocalInterfaceIPs() []netip.Addr {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	seen := make(map[netip.Addr]struct{})
	var ips []netip.Addr
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, raw := range addrs {
			var ip net.IP
			switch v := raw.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			addr, ok := netip.AddrFromSlice(ip)
			if !ok {
				continue
			}
			addr = addr.Unmap()
			if !IsTailscaleIP(addr) {
				continue
			}
			if _, dup := seen[addr]; dup {
				continue
			}
			seen[addr] = struct{}{}
			ips = append(ips, addr)
		}
	}
	sort.Slice(ips, func(i, j int) bool {
		if ips[i].Is4() != ips[j].Is4() {
			return ips[i].Is4()
		}
		return ips[i].Less(ips[j])
	})
	return ips
}

// NormalizeOrigin validates and canonicalizes a pathless HTTP(S) origin string.
func NormalizeOrigin(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	u, err := url.Parse(trimmed)
	if err != nil || u.Host == "" || u.User != nil || trimmed != u.Scheme+"://"+u.Host {
		return "", errors.New("必须是无路径的完整源（例如 https://example.ts.net 或 http://127.0.0.1:8787）")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", errors.New("源协议仅支持 http 或 https")
	}
	hostname := strings.ToLower(u.Hostname())
	port := u.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	host := hostname
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		host += ":" + port
	}
	return scheme + "://" + host, nil
}

// ValidateAllowedOrigin verifies that raw is permitted as a trusted Botora origin:
// any HTTPS origin, a loopback HTTP origin, or a Tailscale IP / *.ts.net HTTP origin.
func ValidateAllowedOrigin(raw string) (string, error) {
	norm, err := NormalizeOrigin(raw)
	if err != nil {
		return "", err
	}
	u, _ := url.Parse(norm)
	if u.Scheme == "https" {
		return norm, nil
	}
	hostname := u.Hostname()
	if ip := net.ParseIP(hostname); ip != nil && ip.IsLoopback() {
		return norm, nil
	}
	if IsTailscaleHost(hostname) {
		return norm, nil
	}
	return "", errors.New("非本地或 Tailscale 访问必须配置 HTTPS 源")
}

// DedupeStrings preserves order and removes empty or duplicate entries.
func DedupeStrings(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(items))
	out := make([]string, 0, len(items))
	for _, item := range items {
		if item == "" {
			continue
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		out = append(out, item)
	}
	return out
}

type tsnetCtxKey struct{}

// WithTSNetContext marks a request context as originating from the embedded tsnet listener.
func WithTSNetContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, tsnetCtxKey{}, true)
}

// IsTSNetRequest reports whether r arrived through the embedded tsnet server.
func IsTSNetRequest(r *http.Request) bool {
	if r == nil {
		return false
	}
	v, _ := r.Context().Value(tsnetCtxKey{}).(bool)
	return v
}

// NewTSNetTransport creates a pion/transport Net adapter backed by an embedded tsnet.Server
// so WebRTC ICE candidates bind directly on the tsnet virtual tailnet interface.
func NewTSNetTransport(srv *tsnet.Server) (transport.Net, error) {
	if srv == nil {
		return nil, errors.New("tsnet server is nil")
	}
	base, err := stdnet.NewNet()
	if err != nil {
		return nil, err
	}
	return &tsnetTransportNet{Net: base, srv: srv}, nil
}

type tsnetTransportNet struct {
	*stdnet.Net
	srv *tsnet.Server
}

func (n *tsnetTransportNet) Interfaces() ([]*transport.Interface, error) {
	ip4, ip6 := n.srv.TailscaleIPs()
	ifc := transport.NewInterface(net.Interface{
		Index: 1,
		MTU:   1280,
		Name:  "tsnet0",
		Flags: net.FlagUp | net.FlagPointToPoint,
	})
	if ip4.IsValid() {
		ifc.AddAddress(&net.IPNet{IP: ip4.AsSlice(), Mask: net.CIDRMask(32, 32)})
	}
	if ip6.IsValid() {
		ifc.AddAddress(&net.IPNet{IP: ip6.AsSlice(), Mask: net.CIDRMask(128, 128)})
	}
	return []*transport.Interface{ifc}, nil
}

func (n *tsnetTransportNet) InterfaceByIndex(index int) (*transport.Interface, error) {
	ifcs, err := n.Interfaces()
	if err != nil {
		return nil, err
	}
	if idx := slices.IndexFunc(ifcs, func(ifc *transport.Interface) bool { return ifc.Index == index }); idx >= 0 {
		return ifcs[idx], nil
	}
	return nil, fmt.Errorf("%w: index=%d", transport.ErrInterfaceNotFound, index)
}

func (n *tsnetTransportNet) InterfaceByName(name string) (*transport.Interface, error) {
	ifcs, err := n.Interfaces()
	if err != nil {
		return nil, err
	}
	if idx := slices.IndexFunc(ifcs, func(ifc *transport.Interface) bool { return ifc.Name == name }); idx >= 0 {
		return ifcs[idx], nil
	}
	return nil, fmt.Errorf("%w: %s", transport.ErrInterfaceNotFound, name)
}

func (n *tsnetTransportNet) ListenPacket(network, address string) (net.PacketConn, error) {
	return n.srv.ListenPacket(network, address)
}

func (n *tsnetTransportNet) ListenUDP(network string, locAddr *net.UDPAddr) (transport.UDPConn, error) {
	var addr netip.Addr
	port := 0
	if locAddr != nil {
		port = locAddr.Port
		if a, ok := netip.AddrFromSlice(locAddr.IP); ok {
			addr = a.Unmap()
		}
	}
	if !addr.IsValid() || addr.IsUnspecified() {
		ip4, ip6 := n.srv.TailscaleIPs()
		if network == "udp6" && ip6.IsValid() {
			addr = ip6
		} else if ip4.IsValid() {
			addr = ip4
		} else if ip6.IsValid() {
			addr = ip6
		}
	}
	if !addr.IsValid() {
		return nil, transport.ErrNoAddressAssigned
	}
	pc, err := n.srv.ListenPacket(network, netip.AddrPortFrom(addr, uint16(port)).String())
	if err != nil {
		return nil, err
	}
	return &tsnetUDPConn{PacketConn: pc}, nil
}

func (n *tsnetTransportNet) CreateListenConfig(lc *net.ListenConfig) transport.ListenConfig {
	return tsnetListenConfig{net: n, lc: lc}
}

type tsnetListenConfig struct {
	net *tsnetTransportNet
	lc  *net.ListenConfig
}

func (c tsnetListenConfig) Listen(ctx context.Context, network, address string) (net.Listener, error) {
	return c.lc.Listen(ctx, network, address)
}

func (c tsnetListenConfig) ListenPacket(_ context.Context, network, address string) (net.PacketConn, error) {
	return c.net.ListenPacket(network, address)
}

type tsnetUDPConn struct {
	net.PacketConn
}

func (c *tsnetUDPConn) RemoteAddr() net.Addr { return nil }
func (c *tsnetUDPConn) SetReadBuffer(int) error {
	return nil
}
func (c *tsnetUDPConn) SetWriteBuffer(int) error {
	return nil
}
func (c *tsnetUDPConn) Read(b []byte) (int, error) {
	n, _, err := c.PacketConn.ReadFrom(b)
	return n, err
}
func (c *tsnetUDPConn) Write([]byte) (int, error) {
	return 0, errors.New("tsnet udp conn requires WriteTo")
}
func (c *tsnetUDPConn) ReadFromUDP(b []byte) (int, *net.UDPAddr, error) {
	n, addr, err := c.PacketConn.ReadFrom(b)
	return n, toUDPAddr(addr), err
}
func (c *tsnetUDPConn) ReadMsgUDP(b, _ []byte) (n, oobn, flags int, addr *net.UDPAddr, err error) {
	n, a, err := c.PacketConn.ReadFrom(b)
	return n, 0, 0, toUDPAddr(a), err
}
func (c *tsnetUDPConn) WriteToUDP(b []byte, addr *net.UDPAddr) (int, error) {
	return c.PacketConn.WriteTo(b, addr)
}
func (c *tsnetUDPConn) WriteMsgUDP(b, _ []byte, addr *net.UDPAddr) (n, oobn int, err error) {
	n, err = c.PacketConn.WriteTo(b, addr)
	return n, 0, err
}

func toUDPAddr(addr net.Addr) *net.UDPAddr {
	if addr == nil {
		return nil
	}
	if u, ok := addr.(*net.UDPAddr); ok {
		return u
	}
	host, portStr, err := net.SplitHostPort(addr.String())
	if err != nil {
		return nil
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return nil
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return nil
	}
	return &net.UDPAddr{IP: ip, Port: port}
}
