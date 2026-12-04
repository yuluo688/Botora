package browser

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"botora/internal/sites"
)

type egressGateway struct {
	ctx     context.Context
	slots   chan struct{}
	allowed func(string) bool
}

// StartEgressProxy starts an HTTP CONNECT proxy restricted to public HTTPS endpoints on port 443.
// Plaintext HTTP, private/loopback addresses, non-443 ports, and non-CONNECT requests are rejected.
func StartEgressProxy() (string, func(), error) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	g := &egressGateway{
		ctx:     ctx,
		slots:   make(chan struct{}, 128),
		allowed: func(host string) bool { return sites.PublicHostname(strings.ToLower(host)) },
	}
	s := &http.Server{
		ReadHeaderTimeout: 3 * time.Second,
		IdleTimeout:       10 * time.Second,
		MaxHeaderBytes:    32 << 10,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodConnect {
				g.connect(w, r)
				return
			}
			http.Error(w, "connect only", http.StatusForbidden)
		}),
	}
	go s.Serve(l)
	return "http://" + l.Addr().String(), func() { cancel(); _ = s.Close() }, nil
}

func (g *egressGateway) connect(w http.ResponseWriter, r *http.Request) {
	host, port, err := net.SplitHostPort(r.Host)
	if err != nil || port != "443" || !g.allowed(host) || r.URL.Host != r.Host || r.URL.Scheme != "" || r.URL.User != nil || r.URL.Path != "" || r.URL.RawQuery != "" {
		http.Error(w, "site not allowed", http.StatusForbidden)
		return
	}
	select {
	case g.slots <- struct{}{}:
		defer func() { <-g.slots }()
	default:
		http.Error(w, "too many connections", http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	remote, err := sites.DialPublicHTTPS(ctx, strings.ToLower(host))
	if err != nil {
		http.Error(w, "site unreachable", http.StatusBadGateway)
		return
	}
	defer remote.Close()
	local, wire, err := http.NewResponseController(w).Hijack()
	if err != nil {
		return
	}
	defer local.Close()
	stop := context.AfterFunc(g.ctx, func() { local.Close(); remote.Close() })
	defer stop()
	if _, err = wire.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n"); err != nil {
		return
	}
	if err = wire.Flush(); err != nil {
		return
	}
	done := make(chan struct{})
	go func() { _, _ = io.Copy(remote, wire.Reader); remote.Close(); close(done) }()
	_, _ = io.Copy(local, remote)
	local.Close()
	<-done
}
