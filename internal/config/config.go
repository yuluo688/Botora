package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"botora/internal/appsettings"
	"botora/internal/limits"
	"botora/internal/platform"
	"botora/internal/tailscale"
)

type Config struct {
	Listen              string                    `json:"listen"`
	PublicOrigin        string                    `json:"public_origin"`
	AllowedOrigins      []string                  `json:"allowed_origins,omitempty"`
	DataDir             string                    `json:"data_dir"`
	BrowserExecutable   string                    `json:"browser_executable"`
	DesktopVideoIP      string                    `json:"desktop_video_ip,omitempty"`
	LoginClientIPHeader string                    `json:"login_client_ip_header,omitempty"`
	Limits              *limits.Overrides         `json:"limits,omitempty"`
	Tailscale           *tailscale.Config         `json:"tailscale,omitempty"`
	RemoteAccess        *appsettings.RemoteAccess `json:"remote_access,omitempty"`
}

func ListenAllInterfaces(address string) bool {
	host, _, err := net.SplitHostPort(address)
	return err == nil && (host == "" || net.ParseIP(host).IsUnspecified())
}

func Load(path string) (Config, error) {
	c := Config{Listen: ":8787", PublicOrigin: "http://127.0.0.1:8787"}
	if path != "" {
		f, err := os.Open(path)
		if err != nil {
			return c, err
		}
		defer f.Close()
		d := json.NewDecoder(f)
		d.DisallowUnknownFields()
		if err := d.Decode(&c); err != nil {
			return c, err
		}
		if d.Decode(new(any)) != io.EOF {
			return c, errors.New("配置必须仅含一个 JSON 对象")
		}
	}
	if c.DataDir == "" {
		var err error
		c.DataDir, err = platform.DataDir()
		if err != nil {
			return c, err
		}
	}
	var err error
	c.DataDir, err = filepath.Abs(c.DataDir)
	if err != nil {
		return c, err
	}
	host, port, err := net.SplitHostPort(c.Listen)
	if err != nil {
		return c, errors.New("listen 地址格式无效，须为 IP:端口或 :端口")
	}
	listenIP := net.ParseIP(host)
	allInterfaces := ListenAllInterfaces(c.Listen)
	if !allInterfaces && !listenIP.IsLoopback() && !tailscale.IsTailscaleNetIP(listenIP) {
		return c, errors.New("主监听须使用 :端口、回环 IP 或 Tailscale 私网 IP")
	}
	publicOrigin, err := tailscale.ValidateAllowedOrigin(c.PublicOrigin)
	if err != nil {
		return c, err
	}
	c.PublicOrigin = publicOrigin
	u, _ := url.Parse(c.PublicOrigin)
	if u.Scheme == "http" && !tailscale.IsTailscaleHost(u.Hostname()) {
		originPort := u.Port()
		if originPort == "" {
			originPort = "80"
		}
		if ip := net.ParseIP(u.Hostname()); !ip.IsLoopback() || originPort != port || (!allInterfaces && !ip.Equal(listenIP)) {
			return c, errors.New("HTTP 主源须使用对应的回环地址或 Tailscale 地址")
		}
	}
	hasHTTPSOrigin := u.Scheme == "https"
	if len(c.AllowedOrigins) > 0 {
		normalized := make([]string, 0, len(c.AllowedOrigins))
		for _, raw := range c.AllowedOrigins {
			norm, err := tailscale.ValidateAllowedOrigin(raw)
			if err != nil {
				return c, fmt.Errorf("allowed_origins 包含无效源 %q: %w", raw, err)
			}
			if strings.HasPrefix(norm, "https://") {
				hasHTTPSOrigin = true
			}
			normalized = append(normalized, norm)
		}
		c.AllowedOrigins = tailscale.DedupeStrings(normalized)
	}
	if c.RemoteAccess != nil {
		access, err := c.RemoteAccess.Normalize()
		if err != nil {
			return c, fmt.Errorf("remote_access 配置无效：%w", err)
		}
		if access.LocalOnly && !allInterfaces && !listenIP.IsLoopback() {
			return c, errors.New("remote_access.local_only 需要主监听使用回环 IP")
		}
		c.RemoteAccess = &access
		for _, origin := range access.AllowedOrigins() {
			hasHTTPSOrigin = hasHTTPSOrigin || strings.HasPrefix(origin, "https://")
		}
	}
	if c.Tailscale != nil {
		tsCfg, err := tailscale.NormalizeAndValidate(*c.Tailscale)
		if err != nil {
			return c, fmt.Errorf("tailscale 配置无效: %w", err)
		}
		c.Tailscale = &tsCfg
		if (tsCfg.Mode == tailscale.ModeClient && tsCfg.ClientServeEnabled()) ||
			(tsCfg.Mode == tailscale.ModeTSNet && tsCfg.TSNetHTTPSEnabled()) {
			hasHTTPSOrigin = true
		}
	}
	if c.LoginClientIPHeader != "" && (!hasHTTPSOrigin ||
		c.LoginClientIPHeader != "X-Forwarded-For" && c.LoginClientIPHeader != "CF-Connecting-IP") {
		return c, errors.New("login_client_ip_header 仅适用于 HTTPS 反代或 Tailscale Serve，支持 X-Forwarded-For 或 CF-Connecting-IP")
	}
	if c.DesktopVideoIP != "" {
		ip, err := netip.ParseAddr(c.DesktopVideoIP)
		if err != nil || ip.Zone() != "" || !ip.Unmap().IsGlobalUnicast() {
			return c, errors.New("desktop_video_ip 必须是指定网卡的单播 IP 地址")
		}
		c.DesktopVideoIP = ip.Unmap().String()
	}
	if _, err := limits.Resolve(c.Limits, 0); err != nil {
		return c, err
	}
	return c, nil
}
