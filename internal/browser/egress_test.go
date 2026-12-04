package browser

import (
	"io"
	"net"
	"net/http"
	"net/url"
	"testing"
	"time"
)

func TestEgressProxyRejectsDisallowedRequests(t *testing.T) {
	addr, stop, err := StartEgressProxy()
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	proxy, err := url.Parse(addr)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{
		Transport: &http.Transport{Proxy: http.ProxyURL(proxy)},
		Timeout:   2 * time.Second,
	}
	resp, err := client.Get("http://127.0.0.1:8796/api/bots")
	if err == nil {
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("expected 403 for plaintext HTTP request, got %d", resp.StatusCode)
		}
	}
	for _, line := range []struct{ request, host string }{
		{"CONNECT www.iana.org:444", "www.iana.org:444"},
		{"CONNECT localhost:443", "localhost:443"},
		{"CONNECT 127.0.0.1:443", "127.0.0.1:443"},
	} {
		c, err := net.DialTimeout("tcp", proxy.Host, time.Second)
		if err != nil {
			t.Fatal(err)
		}
		_ = c.SetDeadline(time.Now().Add(2 * time.Second))
		_, _ = io.WriteString(c, line.request+" HTTP/1.1\r\nHost: "+line.host+"\r\nConnection: close\r\n\r\n")
		prefix := make([]byte, len("HTTP/1.1 403"))
		_, err = io.ReadFull(c, prefix)
		c.Close()
		if err != nil || string(prefix) != "HTTP/1.1 403" {
			t.Errorf("gateway did not reject %s: %s %v", line.request, prefix, err)
		}
	}
}
