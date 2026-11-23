package fixture

import (
	"io"
	"net"
	"net/http"
	"net/url"
	"testing"
	"time"
)

func TestClosedProxy(t *testing.T) {
	addr, stop, err := Start()
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	proxy, _ := url.Parse(addr)
	tr := &http.Transport{Proxy: http.ProxyURL(proxy)}
	defer tr.CloseIdleConnections()
	c := &http.Client{Transport: tr, Timeout: 2 * time.Second}
	for _, tt := range []struct {
		url  string
		want int
	}{
		{URL + "?bot=b2", 200},
		{URL + "unexpected", 404},
		{"http://127.0.0.1:8787/api/bots", 403},
		{"http://other.invalid/", 403},
	} {
		r, err := c.Get(tt.url)
		if err != nil {
			t.Fatal(err)
		}
		_ = r.Body.Close()
		if r.StatusCode != tt.want {
			t.Fatalf("%s: got %d want %d", tt.url, r.StatusCode, tt.want)
		}
	}
	if r, err := c.Get("https://other.invalid/"); err == nil {
		r.Body.Close()
		t.Fatal("proxy accepted CONNECT")
	}
}

func TestPublicWebGatewayRejectsUnrelatedAndLocalHosts(t *testing.T) {
	if _, _, err := StartPublicWeb("127.0.0.1"); err == nil {
		t.Fatal("accepted a loopback literal")
	}
	addr, stop, err := StartPublicWeb("www.iana.org")
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	proxy, _ := url.Parse(addr)
	for _, line := range []struct{ request, host string }{
		{"GET " + URL, Host},
		{"CONNECT www.iana.org:444", "www.iana.org:444"},
		{"CONNECT iana.org:443", "iana.org:443"},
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
