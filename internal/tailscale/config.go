package tailscale

import (
	"errors"
	"net"
	"net/netip"
	"net/url"
	"strings"
)

const (
	ModeOff    = "off"
	ModeClient = "client"
	ModeTSNet  = "tsnet"

	DefaultHostname  = "botora"
	DefaultServePort = 443
)

// Config describes Web-managed or startup-bootstrapped Tailscale settings.
type Config struct {
	Mode         string `json:"mode,omitempty"`
	ClientDirect *bool  `json:"client_direct,omitempty"`
	ClientServe  *bool  `json:"client_serve,omitempty"`
	ClientPort   int    `json:"client_port,omitempty"`
	ServePort    int    `json:"serve_port,omitempty"`
	Hostname     string `json:"hostname,omitempty"`
	AuthKey      string `json:"auth_key,omitempty"`
	HasAuthKey   bool   `json:"has_auth_key,omitempty"`
	ClearAuthKey bool   `json:"clear_auth_key,omitempty"`
	ControlURL   string `json:"control_url,omitempty"`
	TSNetHTTP    *bool  `json:"tsnet_http,omitempty"`
	TSNetHTTPS   *bool  `json:"tsnet_https,omitempty"`
}

func (c Config) NormalizedMode() string {
	switch strings.ToLower(strings.TrimSpace(c.Mode)) {
	case "", ModeOff:
		return ModeOff
	case ModeClient:
		return ModeClient
	case ModeTSNet:
		return ModeTSNet
	default:
		return strings.ToLower(strings.TrimSpace(c.Mode))
	}
}

func (c Config) Enabled() bool {
	m := c.NormalizedMode()
	return m == ModeClient || m == ModeTSNet
}

func (c Config) ClientDirectEnabled() bool {
	return c.ClientDirect == nil || *c.ClientDirect
}

func (c Config) ClientServeEnabled() bool {
	return c.ClientServe != nil && *c.ClientServe
}

func (c Config) EffectiveServePort() int {
	if c.ServePort > 0 {
		return c.ServePort
	}
	return DefaultServePort
}

func (c Config) TSNetHTTPEnabled() bool {
	return c.TSNetHTTP == nil || *c.TSNetHTTP
}

func (c Config) TSNetHTTPSEnabled() bool {
	return c.TSNetHTTPS != nil && *c.TSNetHTTPS
}

func (c Config) EffectiveHostname() string {
	h := strings.ToLower(strings.TrimSpace(c.Hostname))
	if h == "" {
		return DefaultHostname
	}
	return h
}

// Clone returns a deep copy of Config so callers can redact or modify fields safely.
func (c Config) Clone() Config {
	out := c
	if c.ClientDirect != nil {
		v := *c.ClientDirect
		out.ClientDirect = &v
	}
	if c.ClientServe != nil {
		v := *c.ClientServe
		out.ClientServe = &v
	}
	if c.TSNetHTTP != nil {
		v := *c.TSNetHTTP
		out.TSNetHTTP = &v
	}
	if c.TSNetHTTPS != nil {
		v := *c.TSNetHTTPS
		out.TSNetHTTPS = &v
	}
	return out
}

// Public returns a redacted copy safe for HTTP responses.
func (c Config) Public() Config {
	out := c.Clone()
	out.Mode = out.NormalizedMode()
	out.HasAuthKey = out.AuthKey != ""
	out.AuthKey = ""
	out.ClearAuthKey = false
	if out.Mode == ModeClient {
		vDirect := out.ClientDirectEnabled()
		vServe := out.ClientServeEnabled()
		out.ClientDirect = &vDirect
		out.ClientServe = &vServe
	} else if out.Mode == ModeTSNet {
		vHTTP := out.TSNetHTTPEnabled()
		vHTTPS := out.TSNetHTTPSEnabled()
		out.TSNetHTTP = &vHTTP
		out.TSNetHTTPS = &vHTTPS
		out.Hostname = out.EffectiveHostname()
	}
	return out
}

// Sealed returns a copy prepared for encrypted vault persistence.
func (c Config) Sealed() Config {
	out := c.Clone()
	out.HasAuthKey = false
	out.ClearAuthKey = false
	return out
}

// MergeSecrets retains the previously stored AuthKey unless replaced or explicitly cleared.
func MergeSecrets(next, old *Config) {
	if next == nil {
		return
	}
	if next.ClearAuthKey {
		next.AuthKey = ""
		next.ClearAuthKey = false
		return
	}
	if next.AuthKey == "" && old != nil {
		next.AuthKey = old.AuthKey
	}
	next.ClearAuthKey = false
}

// NormalizeAndValidate normalizes and validates a Tailscale configuration.
func NormalizeAndValidate(in Config) (Config, error) {
	out := in.Clone()
	out.HasAuthKey = false
	out.ClearAuthKey = false
	out.Mode = out.NormalizedMode()
	out.Hostname = strings.ToLower(strings.TrimSpace(out.Hostname))
	out.AuthKey = strings.TrimSpace(out.AuthKey)
	out.ControlURL = strings.TrimSpace(out.ControlURL)

	switch out.Mode {
	case ModeOff, ModeClient, ModeTSNet:
	default:
		return out, errors.New("Tailscale 模式仅支持 off、client 或 tsnet")
	}

	if out.ClientPort < 0 || out.ClientPort > 65535 {
		return out, errors.New("Tailscale 直连端口须在 1 至 65535 之间（留空或 0 表示复用主端口）")
	}
	if out.ServePort < 0 || out.ServePort > 65535 {
		return out, errors.New("Tailscale Serve 端口须在 1 至 65535 之间（默认 443）")
	}
	if len(out.AuthKey) > 512 || strings.ContainsAny(out.AuthKey, " \t\r\n\x00") {
		return out, errors.New("Tailscale Auth Key 格式无效")
	}
	if out.ControlURL != "" {
		u, err := url.Parse(out.ControlURL)
		if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return out, errors.New("控制服务器地址必须是有效的 HTTP(S) URL")
		}
		if u.Scheme != "https" && (u.Scheme != "http" || !IsLoopbackOrTailscaleHost(u.Hostname())) {
			return out, errors.New("控制服务器地址必须使用 HTTPS（仅本机或 Tailscale 私网允许 HTTP）")
		}
		out.ControlURL = strings.TrimRight(u.String(), "/")
	}
	if out.Mode == ModeClient && !out.ClientDirectEnabled() && !out.ClientServeEnabled() {
		return out, errors.New("本机 Tailscale 客户端模式至少需要开启直连监听或 Tailscale Serve 之一")
	}
	if out.Mode == ModeTSNet {
		if out.Hostname == "" {
			out.Hostname = DefaultHostname
		}
		if !ValidHostname(out.Hostname) {
			return out, errors.New("Tailscale 节点名称须为 1 至 63 位小写字母、数字或连字符，且不能以连字符开头或结尾")
		}
		if !out.TSNetHTTPEnabled() && !out.TSNetHTTPSEnabled() {
			return out, errors.New("内置 tsnet 模式至少需要启用 HTTP 或 HTTPS 访问")
		}
	}
	return out, nil
}

// ValidHostname reports whether name is a valid single DNS label for a Tailscale node.
func ValidHostname(name string) bool {
	if len(name) < 1 || len(name) > 63 {
		return false
	}
	for i := 0; i < len(name); i++ {
		ch := name[i]
		isAlphaNum := (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9')
		if !isAlphaNum && ch != '-' {
			return false
		}
		if (i == 0 || i == len(name)-1) && ch == '-' {
			return false
		}
	}
	return true
}

// EqualConfig reports whether two normalized configs are functionally identical.
func EqualConfig(a, b Config) bool {
	return a.NormalizedMode() == b.NormalizedMode() &&
		a.ClientDirectEnabled() == b.ClientDirectEnabled() &&
		a.ClientServeEnabled() == b.ClientServeEnabled() &&
		a.ClientPort == b.ClientPort &&
		a.EffectiveServePort() == b.EffectiveServePort() &&
		a.EffectiveHostname() == b.EffectiveHostname() &&
		a.AuthKey == b.AuthKey &&
		a.ControlURL == b.ControlURL &&
		a.TSNetHTTPEnabled() == b.TSNetHTTPEnabled() &&
		a.TSNetHTTPSEnabled() == b.TSNetHTTPSEnabled()
}

// IsLoopbackOrTailscaleHost reports whether host is a loopback IP, localhost, Tailscale IP, or *.ts.net domain.
func IsLoopbackOrTailscaleHost(host string) bool {
	h := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(host)), ".")
	if h == "" {
		return false
	}
	if h == "localhost" {
		return true
	}
	if addr, err := netip.ParseAddr(h); err == nil {
		u := addr.Unmap()
		return u.IsLoopback() || IsTailscaleIP(u)
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback()
	}
	return IsTailscaleDomain(h)
}

// Status describes the live Tailscale connectivity and reachable endpoints.
type Status struct {
	Mode             string   `json:"mode"`
	Active           bool     `json:"active"`
	State            string   `json:"state"`
	Summary          string   `json:"summary"`
	Error            string   `json:"error,omitempty"`
	AuthURL          string   `json:"auth_url,omitempty"`
	AccessURLs       []string `json:"access_urls,omitempty"`
	AllowedOrigins   []string `json:"allowed_origins,omitempty"`
	LocalURL         string   `json:"local_url,omitempty"`
	ClientInstalled  bool     `json:"client_installed"`
	ClientState      string   `json:"client_state,omitempty"`
	ClientDNSName    string   `json:"client_dns_name,omitempty"`
	ClientIPs        []string `json:"client_ips,omitempty"`
	ClientServeURLs  []string `json:"client_serve_urls,omitempty"`
	ClientServeCmd   string   `json:"client_serve_cmd,omitempty"`
	ClientHTTPSReady bool     `json:"client_https_ready"`
	TSNetState       string   `json:"tsnet_state,omitempty"`
	TSNetDNSName     string   `json:"tsnet_dns_name,omitempty"`
	TSNetIPs         []string `json:"tsnet_ips,omitempty"`
	TSNetCertReady   bool     `json:"tsnet_cert_ready"`
	TSNetURLs        []string `json:"tsnet_urls,omitempty"`
	ConfigManaged    bool     `json:"config_managed,omitempty"`
}
