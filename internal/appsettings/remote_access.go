package appsettings

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"botora/internal/tailscale"
)

type RemoteAccess struct {
	LocalOnly    bool     `json:"local_only"`
	RequireHTTPS bool     `json:"require_https"`
	Listen       string   `json:"listen,omitempty"`
	Origins      []string `json:"origins,omitempty"`
}

func (config RemoteAccess) Normalize() (RemoteAccess, error) {
	config.Listen = strings.TrimSpace(config.Listen)
	if config.Listen != "" {
		addr, err := netip.ParseAddrPort(config.Listen)
		ip := addr.Addr().Unmap()
		if err != nil || addr.Port() == 0 || !(ip.IsGlobalUnicast() || ip.IsLoopback()) {
			return config, errors.New("直连监听须填写本机网卡的 IP 和端口，例如 192.168.1.20:8796")
		}
		config.Listen = netip.AddrPortFrom(ip, addr.Port()).String()
	}
	origins := make([]string, 0, len(config.Origins))
	for _, raw := range config.Origins {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		origin, err := tailscale.NormalizeOrigin(strings.TrimSuffix(raw, "/"))
		if err == nil {
			parsed, _ := url.Parse(origin)
			port := parsed.Port()
			n, portErr := strconv.Atoi(port)
			if parsed.Hostname() != "" && !strings.ContainsAny(parsed.Hostname(), "*%") &&
				(port == "" || (portErr == nil && n > 0 && n <= 65535)) {
				origins = append(origins, origin)
				continue
			}
		}
		return config, fmt.Errorf("访问地址 %q 必须是完整的 HTTP 或 HTTPS 源", raw)
	}
	config.Origins = tailscale.DedupeStrings(origins)
	return config, nil
}

// HTTPListen is the optional additional address for direct HTTP access.
func (config RemoteAccess) HTTPListen() string {
	if config.LocalOnly || config.RequireHTTPS {
		return ""
	}
	return config.Listen
}

// AllowedOrigins lists the origins added by the access policy.
func (config RemoteAccess) AllowedOrigins() []string {
	if config.LocalOnly {
		return nil
	}
	origins := slices.Clone(config.Origins)
	if config.RequireHTTPS {
		return slices.DeleteFunc(origins, func(origin string) bool {
			return !strings.HasPrefix(origin, "https://")
		})
	}
	if addr := config.HTTPListen(); addr != "" {
		if origin, err := tailscale.NormalizeOrigin("http://" + addr); err == nil && !slices.Contains(origins, origin) {
			origins = append(origins, origin)
		}
	}
	return origins
}
