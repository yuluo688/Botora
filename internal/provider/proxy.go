package provider

import (
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
)

func proxyForRequest(req *http.Request) (*url.URL, error) {
	if u, err := http.ProxyFromEnvironment(req); u != nil || err != nil {
		return u, err
	}
	for _, key := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		if os.Getenv(key) != "" {
			return nil, nil
		}
	}
	return systemProxyForRequest(req)
}

func selectWindowsProxyURL(req *http.Request, server, override string) (*url.URL, error) {
	if req == nil || req.URL == nil {
		return nil, nil
	}
	host := req.URL.Hostname()
	if host == "" || isLoopbackHost(host) || proxyBypassed(host, override) {
		return nil, nil
	}
	raw := pickProxyEntry(req.URL.Scheme, server)
	if raw == "" {
		return nil, nil
	}
	if !strings.Contains(raw, "://") {
		if strings.HasPrefix(strings.ToLower(server), "socks=") || strings.Contains(strings.ToLower(server), ";socks=") && !strings.Contains(strings.ToLower(server), "http") {
			raw = "socks5://" + raw
		} else {
			raw = "http://" + raw
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return nil, nil
	}
	return u, nil
}

func pickProxyEntry(scheme, server string) string {
	server = strings.TrimSpace(server)
	if server == "" {
		return ""
	}
	if !strings.Contains(server, "=") {
		return server
	}
	byScheme := map[string]string{}
	for part := range strings.SplitSeq(server, ";") {
		part = strings.TrimSpace(part)
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		k, v = strings.ToLower(strings.TrimSpace(k)), strings.TrimSpace(v)
		if k != "" && v != "" {
			byScheme[k] = v
		}
	}
	scheme = strings.ToLower(scheme)
	if v := byScheme[scheme]; v != "" {
		return v
	}
	if scheme == "https" && byScheme["http"] != "" {
		return byScheme["http"]
	}
	if v := byScheme["socks"]; v != "" {
		if !strings.Contains(v, "://") {
			return "socks5://" + v
		}
		return v
	}
	return ""
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func proxyBypassed(host, override string) bool {
	if override == "" {
		return false
	}
	host = strings.ToLower(host)
	for rule := range strings.SplitSeq(override, ";") {
		rule = strings.ToLower(strings.TrimSpace(rule))
		if rule == "" {
			continue
		}
		if rule == "<local>" {
			if !strings.Contains(host, ".") {
				return true
			}
			continue
		}
		if i := strings.LastIndexByte(rule, ':'); i > 0 && !strings.Contains(rule, "]") {
			rule = rule[:i]
		}
		if wildcardMatch(rule, host) {
			return true
		}
	}
	return false
}

func wildcardMatch(pattern, s string) bool {
	if pattern == s {
		return true
	}
	if !strings.Contains(pattern, "*") {
		return false
	}
	parts := strings.Split(pattern, "*")
	if parts[0] != "" && !strings.HasPrefix(s, parts[0]) {
		return false
	}
	s = s[len(parts[0]):]
	for _, part := range parts[1 : len(parts)-1] {
		if part == "" {
			continue
		}
		idx := strings.Index(s, part)
		if idx < 0 {
			return false
		}
		s = s[idx+len(part):]
	}
	last := parts[len(parts)-1]
	return last == "" || strings.HasSuffix(s, last)
}
