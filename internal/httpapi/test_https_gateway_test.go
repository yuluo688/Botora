package httpapi_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
)

func scopedHTTPSFixture(t *testing.T, host string, handler http.Handler) (*httptest.Server, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: host}, DNSNames: []string{host},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, cert, cert, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	site := httptest.NewUnstartedServer(handler)
	site.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}}
	site.StartTLS()
	t.Cleanup(site.Close)
	roots := x509.NewCertPool()
	roots.AddCert(site.Certificate())
	return site, roots
}

// Map one synthetic HTTPS host to a particular loopback fixture. Nothing else
// can exit this test proxy, and Chromium still performs TLS to the fixture.
func isolatedHTTPSGateway(t *testing.T, host string, site *httptest.Server) string {
	return isolatedHTTPSHosts(t, map[string]*httptest.Server{host: site})
}

func isolatedHTTPSHosts(t *testing.T, hosts map[string]*httptest.Server) string {
	t.Helper()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, port, err := net.SplitHostPort(r.Host)
		site := hosts[host]
		if err != nil || r.Method != http.MethodConnect || port != "443" || site == nil {
			http.Error(w, "fixture egress denied", 403)
			return
		}
		remote, err := net.DialTimeout("tcp", site.Listener.Addr().String(), time.Second)
		if err != nil {
			http.Error(w, "fixture unavailable", 502)
			return
		}
		defer remote.Close()
		local, wire, err := http.NewResponseController(w).Hijack()
		if err != nil {
			return
		}
		defer local.Close()
		_, _ = wire.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n")
		if wire.Flush() != nil {
			return
		}
		done := make(chan struct{})
		go func() { _, _ = io.Copy(remote, wire.Reader); _ = remote.Close(); close(done) }()
		_, _ = io.Copy(local, remote)
		_ = local.Close()
		<-done
	}))
	t.Cleanup(proxy.Close)
	return proxy.URL
}

// This is scoped to the disposable test Chromium, not the system trust store.
func testChromiumCertificate(sites ...*httptest.Server) chromedp.ExecAllocatorOption {
	pins := make([]string, 0, len(sites))
	for _, site := range sites {
		pin := sha256.Sum256(site.Certificate().RawSubjectPublicKeyInfo)
		pins = append(pins, base64.StdEncoding.EncodeToString(pin[:]))
	}
	return chromedp.Flag("ignore-certificate-errors-spki-list", strings.Join(pins, ","))
}
