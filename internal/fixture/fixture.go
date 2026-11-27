// Package fixture serves the synthetic site and scoped HTTPS gateways.
package fixture

import (
	"context"
	_ "embed"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"botora/internal/sites"
)

const Host = "fixture.botora.test"
const URL = "http://" + Host + "/"

//go:embed site.html
var site string

func Start() (string, func(), error) {
	return start(nil)
}

// StartPublicWeb creates a separate CONNECT gateway scoped to one DNS name.
// It serves no fixture and never delegates DNS to an
// upstream proxy. The dialer revalidates the IP for every new connection.
func StartPublicWeb(host string) (string, func(), error) {
	if !sites.PublicHostname(host) {
		return "", nil, errors.New("invalid public web hostname")
	}
	return start(func(candidate string) bool { return strings.EqualFold(host, candidate) })
}

// StartManualWeb is used only by a disposable, human-controlled browser
// context. Cross-origin HTTPS is needed for scripts, CDNs and sign-in flows.
// No plaintext HTTP, private address, custom port or upstream proxy is used.
func StartManualWeb() (string, func(), error) {
	return start(func(host string) bool { return sites.PublicHostname(strings.ToLower(host)) })
}

// The authorized renderer receives its document and resources through CDP.
// Requests not intercepted there must not fall through to a real site.
func StartOfflineWeb() (string, func(), error) {
	return start(func(string) bool { return false })
}

// StartGitHubLogin never serves the fixture or delegates DNS to a proxy.
func StartGitHubLogin() (string, func(), error) {
	return start(func(host string) bool {
		switch strings.ToLower(host) {
		case "github.com", "api.github.com", "github.githubassets.com", "avatars.githubusercontent.com":
			return true
		default:
			return false
		}
	})
}

func start(allow func(string) bool) (string, func(), error) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	g := &gateway{ctx: ctx, slots: make(chan struct{}, 128), allowed: allow}
	s := &http.Server{ReadHeaderTimeout: 3 * time.Second, IdleTimeout: 10 * time.Second, MaxHeaderBytes: 32 << 10, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if allow != nil && r.Method == http.MethodConnect {
			g.connect(w, r)
			return
		}
		if allow != nil || r.Method != http.MethodGet || r.URL.Scheme != "http" || r.URL.Host != Host || r.Host != Host {
			http.Error(w, "M0 fixture only", http.StatusForbidden)
			return
		}
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; form-action 'none'; base-uri 'none'")
		_, _ = io.WriteString(w, site)
	})}
	go s.Serve(l)
	return "http://" + l.Addr().String(), func() { cancel(); _ = s.Close() }, nil
}
