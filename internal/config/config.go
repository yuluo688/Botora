package config

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"

	"botora/internal/platform"
	"botora/internal/provider"
	"botora/internal/sites"
	"github.com/cloudwego/eino/components/model"
)

type Config struct {
	Listen              string           `json:"listen"`
	PublicOrigin        string           `json:"public_origin"`
	DataDir             string           `json:"data_dir"`
	BrowserExecutable   string           `json:"browser_executable"`
	FixtureModel        *provider.Config `json:"fixture_model"`
	XAccount            string           `json:"x_account_id"`
	GitHubLogin         bool             `json:"github_login"`
	BrowserLoginURL     string           `json:"browser_login_url"`      // opt-in first-party manual login
	BrowserLoginRead    string           `json:"browser_login_read_url"` // optional single document after handoff
	BrowserLoginText    string           `json:"browser_login_read_selector"`
	BrowserLoginPath    string           `json:"browser_login_read_path_prefix"`
	BrowserLoginJSON    string           `json:"browser_login_read_json_prefix"`
	WorkspacePatches    bool             `json:"workspace_patches"`
	DesktopImage        string           `json:"desktop_image"`
	DesktopVideoIP      string           `json:"desktop_video_ip,omitempty"`
	LoginClientIPHeader string           `json:"login_client_ip_header,omitempty"`
}

// NewFixtureModel returns nil for the default local demo. The key is only
// provided by the process environment, never by the JSON file.
func (c Config) NewFixtureModel(key string) (model.ToolCallingChatModel, error) {
	if c.FixtureModel == nil {
		return nil, nil
	}
	opts := *c.FixtureModel
	opts.APIKey = key
	m, err := provider.NewResponses(opts)
	if err != nil {
		return nil, err
	}
	return m, nil
}

func Load(path string) (Config, error) {
	c := Config{Listen: "127.0.0.1:8787", PublicOrigin: "http://127.0.0.1:8787"}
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
	host, _, err := net.SplitHostPort(c.Listen)
	if err != nil || !net.ParseIP(host).IsLoopback() {
		return c, errors.New("Botora 只允许监听回环 IP；远程访问请配置 HTTPS 反代")
	}
	u, err := url.Parse(c.PublicOrigin)
	if err != nil || u.Host == "" || u.User != nil || c.PublicOrigin != u.Scheme+"://"+u.Host {
		return c, errors.New("public_origin 必须是无路径的完整源")
	}
	if u.Scheme != "https" && (u.Scheme != "http" || !net.ParseIP(u.Hostname()).IsLoopback() || u.Host != c.Listen) {
		return c, errors.New("非本地访问必须配置 HTTPS 源")
	}
	if c.LoginClientIPHeader != "" && (u.Scheme != "https" ||
		c.LoginClientIPHeader != "X-Forwarded-For" && c.LoginClientIPHeader != "CF-Connecting-IP") {
		return c, errors.New("login_client_ip_header 仅适用于 HTTPS 反代，支持 X-Forwarded-For 或 CF-Connecting-IP")
	}
	if c.DesktopVideoIP != "" {
		ip, err := netip.ParseAddr(c.DesktopVideoIP)
		if err != nil || ip.Zone() != "" || !ip.Unmap().IsGlobalUnicast() {
			return c, errors.New("desktop_video_ip 必须是指定网卡的单播 IP 地址")
		}
		c.DesktopVideoIP = ip.Unmap().String()
	}
	if c.BrowserLoginURL != "" {
		site, ok := sites.LoginEntry(c.BrowserLoginURL)
		if !ok {
			return c, errors.New("browser_login_url 必须是无凭据、查询参数或端口的公开 HTTPS 网址；可使用站点首页")
		}
		c.BrowserLoginURL = site.URL
	}
	if c.BrowserLoginPath != "" || c.BrowserLoginJSON != "" {
		if c.BrowserLoginURL == "" || c.BrowserLoginRead != "" || !sites.LoginReadSelector(c.BrowserLoginText) || !sites.LoginReadPrefix(c.BrowserLoginPath) || (c.BrowserLoginJSON != "" && !sites.LoginReadPrefix(c.BrowserLoginJSON)) {
			return c, errors.New("动态登录续跑需要登录入口、只读页面路径前缀（如 /articles/）和正文选择器；可另配只读 JSON 路径前缀，不可同时设固定页面")
		}
	} else if c.BrowserLoginRead != "" || c.BrowserLoginText != "" {
		site, ok := sites.LoginRead(c.BrowserLoginURL, c.BrowserLoginRead)
		if !ok || !sites.LoginReadSelector(c.BrowserLoginText) {
			return c, errors.New("人工登录续跑需要同一主机的独立只读 HTTPS 页面，以及简单的内容选择器（如 main、#article 或 .content）")
		}
		c.BrowserLoginRead = site.URL
	}
	return c, nil
}
