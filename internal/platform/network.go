package platform

import (
	"net"
	"net/netip"
	"strconv"
	"strings"
)

// LocalTCPAddress replaces a wildcard listener address with an address on the same host.
func LocalTCPAddress(address string) string {
	address = strings.TrimSpace(address)
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return address
	}
	ip, _ := netip.ParseAddr(host)
	switch {
	case host == "" || ip.Unmap() == netip.IPv4Unspecified():
		return net.JoinHostPort("127.0.0.1", port)
	case ip == netip.IPv6Unspecified():
		return net.JoinHostPort("::1", port)
	default:
		return address
	}
}

// TCPListenerCovers reports whether a tcp listener's bound address covers a specific endpoint.
func TCPListenerCovers(boundAddress, endpoint string) bool {
	host, port, err := net.SplitHostPort(boundAddress)
	target, targetErr := netip.ParseAddrPort(endpoint)
	if err != nil || targetErr != nil || port != strconv.Itoa(int(target.Port())) {
		return false
	}
	if host == "" {
		return true
	}
	bound, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	bound, ip := bound.Unmap(), target.Addr().Unmap()
	return bound == ip || (bound.IsUnspecified() && (bound.Is6() || ip.Is4()))
}
