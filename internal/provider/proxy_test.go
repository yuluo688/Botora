package provider

import (
	"net/http"
	"testing"
	"time"
)

func TestNewNoRedirectClientTransportPooling(t *testing.T) {
	client := newNoRedirectClient()
	tr, ok := client.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("unexpected transport type: %T", client.Transport)
	}
	if tr.MaxIdleConnsPerHost != 16 {
		t.Fatalf("MaxIdleConnsPerHost = %d, want 16", tr.MaxIdleConnsPerHost)
	}
	if tr.IdleConnTimeout != 30*time.Second {
		t.Fatalf("IdleConnTimeout = %v, want 30s", tr.IdleConnTimeout)
	}
}

func TestSelectWindowsProxyURL(t *testing.T) {
	mustReq := func(raw string) *http.Request {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, raw, nil)
		if err != nil {
			t.Fatal(err)
		}
		return req
	}

	if u, err := selectWindowsProxyURL(mustReq("https://api.openai.com/v1/responses"), "127.0.0.1:7890", "<local>"); err != nil || u == nil || u.String() != "http://127.0.0.1:7890" {
		t.Fatalf("unexpected plain proxy result: %v %v", u, err)
	}
	if u, err := selectWindowsProxyURL(mustReq("http://127.0.0.1:11434/v1/responses"), "127.0.0.1:7890", ""); err != nil || u != nil {
		t.Fatalf("loopback IPv4 must never use system proxy, got %v %v", u, err)
	}
	if u, err := selectWindowsProxyURL(mustReq("http://localhost:8080/v1/responses"), "127.0.0.1:7890", ""); err != nil || u != nil {
		t.Fatalf("localhost must never use system proxy, got %v %v", u, err)
	}
	if u, err := selectWindowsProxyURL(mustReq("https://sub.zhihu.com/v1/responses"), "127.0.0.1:7890", "*zhihu.com;<local>"); err != nil || u != nil {
		t.Fatalf("ProxyOverride wildcard did not bypass, got %v %v", u, err)
	}
	if u, err := selectWindowsProxyURL(mustReq("https://intranet/v1/responses"), "127.0.0.1:7890", "<local>"); err != nil || u != nil {
		t.Fatalf("<local> rule did not bypass single-label host, got %v %v", u, err)
	}
	if u, err := selectWindowsProxyURL(mustReq("https://api.openai.com/v1/responses"), "http=127.0.0.1:8001;https=127.0.0.1:8002;socks=127.0.0.1:1080", ""); err != nil || u == nil || u.String() != "http://127.0.0.1:8002" {
		t.Fatalf("scheme-specific proxy mismatch: %v %v", u, err)
	}
	if u, err := selectWindowsProxyURL(mustReq("https://api.openai.com/v1/responses"), "socks=127.0.0.1:7891", ""); err != nil || u == nil || u.String() != "socks5://127.0.0.1:7891" {
		t.Fatalf("socks fallback mismatch: %v %v", u, err)
	}
}
