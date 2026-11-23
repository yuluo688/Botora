package sites

import (
	"context"
	"errors"
	"net"
	"time"
)

// DialPublicHTTPS resolves the original hostname once and connects to a
// validated numeric address, leaving TLS hostname verification to the caller.
func DialPublicHTTPS(ctx context.Context, host string) (net.Conn, error) {
	if !PublicHostname(host) {
		return nil, errors.New("invalid public hostname")
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	d := net.Dialer{Timeout: 2 * time.Second}
	for _, ip := range ips {
		if !PublicIP(ip) {
			continue
		}
		c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), "443"))
		if err == nil {
			return c, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return nil, errors.New("no reachable public IP")
}
