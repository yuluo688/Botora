package tailscale

import (
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"tailscale.com/ipn"
)

func TestIsTailscaleIPAndDomain(t *testing.T) {
	for _, tc := range []struct {
		addr string
		want bool
	}{
		{"100.64.0.1", true},
		{"100.100.100.100", true},
		{"100.127.255.254", true},
		{"::ffff:100.80.1.2", true},
		{"fd7a:115c:a1e0::1", true},
		{"100.63.255.255", false},
		{"100.128.0.1", false},
		{"127.0.0.1", false},
		{"192.168.1.10", false},
		{"8.8.8.8", false},
	} {
		a, err := netip.ParseAddr(tc.addr)
		if err != nil {
			t.Fatalf("parse %q: %v", tc.addr, err)
		}
		if got := IsTailscaleIP(a); got != tc.want {
			t.Errorf("IsTailscaleIP(%q) = %t, want %t", tc.addr, got, tc.want)
		}
	}

	for _, tc := range []struct {
		host string
		want bool
	}{
		{"botora.tail1234.ts.net", true},
		{"BOTORA.TAIL1234.TS.NET.", true},
		{"ts.net", false},
		{".ts.net", false},
		{"example.com", false},
		{"localhost", false},
	} {
		if got := IsTailscaleDomain(tc.host); got != tc.want {
			t.Errorf("IsTailscaleDomain(%q) = %t, want %t", tc.host, got, tc.want)
		}
	}
}

func TestValidateAllowedOrigin(t *testing.T) {
	for _, tc := range []struct {
		raw   string
		want  string
		valid bool
	}{
		{"https://botora.tail123.ts.net", "https://botora.tail123.ts.net", true},
		{"https://botora.tail123.ts.net:443", "https://botora.tail123.ts.net", true},
		{"https://botora.example.com:8443", "https://botora.example.com:8443", true},
		{"http://127.0.0.1:8787", "http://127.0.0.1:8787", true},
		{"http://[::1]:8787", "http://[::1]:8787", true},
		{"http://100.88.1.9:8787", "http://100.88.1.9:8787", true},
		{"http://[fd7a:115c:a1e0::5]:80", "http://[fd7a:115c:a1e0::5]", true},
		{"http://botora.tail123.ts.net", "http://botora.tail123.ts.net", true},
		{"http://192.168.1.50:8787", "", false},
		{"http://example.com", "", false},
		{"http://127.0.0.1:8787/", "", false},
		{"https://user:pass@botora.tail123.ts.net", "", false},
		{"ws://127.0.0.1:8787", "", false},
	} {
		got, err := ValidateAllowedOrigin(tc.raw)
		if (err == nil) != tc.valid || (tc.valid && got != tc.want) {
			t.Errorf("ValidateAllowedOrigin(%q) = (%q, %v), want (%q, valid=%t)", tc.raw, got, err, tc.want, tc.valid)
		}
	}
}

func TestNormalizeAndValidateConfigAndSecrets(t *testing.T) {
	f := false
	if _, err := NormalizeAndValidate(Config{
		Mode:         ModeClient,
		ClientDirect: &f,
		ClientServe:  &f,
	}); err == nil {
		t.Fatal("expected client mode with both direct and serve disabled to fail")
	}

	if _, err := NormalizeAndValidate(Config{
		Mode:     ModeTSNet,
		Hostname: "-bad-",
	}); err == nil {
		t.Fatal("expected invalid tsnet hostname to fail")
	}

	if _, err := NormalizeAndValidate(Config{
		Mode:       ModeTSNet,
		ControlURL: "http://192.168.1.20:8080",
	}); err == nil {
		t.Fatal("expected insecure LAN control URL to fail")
	}

	cfg, err := NormalizeAndValidate(Config{
		Mode:       " TSNET ",
		Hostname:   "  My-Botora ",
		AuthKey:    " tskey-auth-123 ",
		ControlURL: "https://headscale.example.com/",
	})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if cfg.Mode != ModeTSNet || cfg.Hostname != "my-botora" || cfg.AuthKey != "tskey-auth-123" || cfg.ControlURL != "https://headscale.example.com" {
		t.Fatalf("unexpected normalized config: %+v", cfg)
	}

	pub := cfg.Public()
	if !*pub.TSNetHTTP || *pub.TSNetHTTPS {
		t.Fatalf("embedded node should default to HTTP only: %+v", pub)
	}
	if !pub.HasAuthKey || pub.AuthKey != "" {
		t.Fatalf("Public() leaked or failed to flag auth key: %+v", pub)
	}
	sealed := cfg.Sealed()
	if sealed.HasAuthKey || sealed.AuthKey != "tskey-auth-123" {
		t.Fatalf("Sealed() altered secret unexpectedly: %+v", sealed)
	}

	preserved := Config{Mode: ModeTSNet}
	MergeSecrets(&preserved, &cfg)
	if preserved.AuthKey != "tskey-auth-123" {
		t.Fatalf("MergeSecrets failed to preserve existing AuthKey: %q", preserved.AuthKey)
	}
	cleared := Config{Mode: ModeTSNet, ClearAuthKey: true}
	MergeSecrets(&cleared, &cfg)
	if cleared.AuthKey != "" || cleared.ClearAuthKey {
		t.Fatalf("MergeSecrets failed to clear AuthKey: %+v", cleared)
	}
}

func TestExtractServeURLsAndBuildCommand(t *testing.T) {
	if got := BuildServeCommand("127.0.0.1:8787", 443); got != "tailscale serve --bg http://127.0.0.1:8787" {
		t.Fatalf("BuildServeCommand default = %q", got)
	}
	if got := BuildServeCommand("127.0.0.1:8787", 8443); got != "tailscale serve --bg --https=8443 http://127.0.0.1:8787" {
		t.Fatalf("BuildServeCommand custom = %q", got)
	}
	if got := BuildServeCommand(":8787", 443); got != "tailscale serve --bg http://127.0.0.1:8787" {
		t.Fatalf("BuildServeCommand wildcard = %q", got)
	}
	if got := BuildServeCommand("[::]:8787", 443); got != "tailscale serve --bg http://[::1]:8787" {
		t.Fatalf("BuildServeCommand IPv6 wildcard = %q", got)
	}

	const dns = "botora.tail9.ts.net"
	sc := new(ipn.ServeConfig)
	sc.SetWebHandler(&ipn.HTTPHandler{Proxy: "http://127.0.0.1:8787"}, dns, 443, "/", true, "")
	sc.SetWebHandler(&ipn.HTTPHandler{Proxy: "http://127.0.0.1:9999"}, dns, 8443, "/", true, "")
	sc.SetWebHandler(&ipn.HTTPHandler{Proxy: "http://127.0.0.1:8787"}, dns, 10443, "/other", true, "")
	urls := extractServeURLs(sc, "[::]:8787")
	if len(urls) != 1 || urls[0] != "https://botora.tail9.ts.net" {
		t.Fatalf("extractServeURLs = %v", urls)
	}
}

func TestChangeServePortPreservesOtherRules(t *testing.T) {
	const dns = "botora.tail9.ts.net"
	const listen = "[::]:8787"
	const oldHostPort = ipn.HostPort(dns + ":443")
	const newHostPort = ipn.HostPort(dns + ":8443")
	sc := new(ipn.ServeConfig)
	sc.SetWebHandler(&ipn.HTTPHandler{Proxy: "http://:8787"}, dns, 443, "/", true, "")
	sc.SetWebHandler(&ipn.HTTPHandler{Proxy: "http://127.0.0.1:9999"}, dns, 443, "/other", true, "")
	sc.SetTCPForwarding(8443, "127.0.0.1:2200", false, 0, dns)
	if changed, err := updateServeRules(sc, dns, listen, 8443, 443); err == nil || changed || sc.GetWebHandler("", oldHostPort, "/") == nil {
		t.Fatalf("existing TCP forward must block the move without removing the old rule: (%t, %v)", changed, err)
	}
	delete(sc.TCP, 8443)
	if changed, err := updateServeRules(sc, dns, listen, 8443, 443); err != nil || !changed {
		t.Fatalf("changing Serve port = (%t, %v)", changed, err)
	}
	if sc.GetWebHandler("", oldHostPort, "/") != nil || sc.GetWebHandler("", oldHostPort, "/other") == nil || !sc.IsServingHTTPS(443, "") {
		t.Fatal("changing Serve port must remove only Botora's old root handler")
	}
	if handler := sc.GetWebHandler("", newHostPort, "/"); handler == nil || handler.Proxy != "http://[::1]:8787" {
		t.Fatalf("new handler = %+v", handler)
	}
	if changed, err := updateServeRules(sc, dns, listen, 8443, 8443); err != nil || changed {
		t.Fatalf("reapplying the same rule wrote to Serve: (%t, %v)", changed, err)
	}
}

func TestClientDirectReusesMainListener(t *testing.T) {
	m := NewManager(t.Context(), t.TempDir(), "[::]:8787", "http://127.0.0.1:8787", false)
	m.cfg = Config{Mode: ModeClient}
	snap := HostClientSnapshot{
		IPs:     []netip.Addr{netip.MustParseAddr("100.64.1.2"), netip.MustParseAddr("fd7a:115c:a1e0::2")},
		DNSName: "botora.tail9.ts.net",
	}
	if stopped, err := m.reconcileClientLocked(t.Context(), m.cfg, snap, 0, false); err != nil || len(stopped) != 0 || len(m.clientListeners) != 0 {
		t.Fatalf("reconciling the main port opened or stopped extra listeners: %v, %v", stopped, err)
	}
	want := []string{"http://botora.tail9.ts.net:8787", "http://100.64.1.2:8787", "http://[fd7a:115c:a1e0::2]:8787"}
	if status := m.Status(); !status.Active || !slices.Equal(status.AccessURLs, want) {
		t.Fatalf("status with shared main listener = %+v", status)
	}
}

func TestClientBindFailurePreservesThePreviousListener(t *testing.T) {
	busy, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer busy.Close()
	port := busy.Addr().(*net.TCPAddr).Port
	m := NewManager(t.Context(), t.TempDir(), "127.0.0.1:8787", "http://127.0.0.1:8787", false)
	const oldAddress = "100.64.1.2:8787"
	old := &http.Server{}
	m.clientListeners[oldAddress] = old
	snap := HostClientSnapshot{IPs: []netip.Addr{netip.MustParseAddr("127.0.0.1")}}
	if stopped, err := m.reconcileClientLocked(t.Context(), Config{Mode: ModeClient, ClientPort: port}, snap, 0, false); err == nil || len(stopped) != 0 {
		t.Fatalf("bind failure yielded (%v, %v)", stopped, err)
	}
	if m.clientListeners[oldAddress] != old {
		t.Fatal("failed port change displaced the previous listener")
	}
}

func TestManagerComputeOriginsAndRollback(t *testing.T) {
	m := NewManager(t.Context(), t.TempDir(), "127.0.0.1:8787", "http://127.0.0.1:8787", false)
	st := m.Status()
	if st.Mode != ModeOff || st.State != "disabled" {
		t.Fatalf("initial status = %+v", st)
	}
	if len(st.AllowedOrigins) != 1 || st.AllowedOrigins[0] != "http://127.0.0.1:8787" {
		t.Fatalf("initial AllowedOrigins = %v", st.AllowedOrigins)
	}

	// Verify ServeURLs from host snapshot do NOT widen origins when ModeOff.
	originsOff := m.computeAllowedOrigins(Config{Mode: ModeOff}, HostClientSnapshot{
		ServeURLs: []string{"https://botora.tail9.ts.net"},
		IPs:       []netip.Addr{netip.MustParseAddr("100.64.1.2")},
		DNSName:   "botora.tail9.ts.net",
	}, "", nil, false)
	if len(originsOff) != 1 || originsOff[0] != "http://127.0.0.1:8787" {
		t.Fatalf("ModeOff leaked dynamic origins: %v", originsOff)
	}

	// ModeClient includes direct CGNAT/ULA IPs, MagicDNS FQDN, short name, and Serve URLs.
	originsClient := m.computeAllowedOrigins(Config{Mode: ModeClient, ClientPort: 80}, HostClientSnapshot{
		ServeURLs: []string{"https://botora.tail9.ts.net"},
		IPs: []netip.Addr{
			netip.MustParseAddr("100.64.1.2"),
			netip.MustParseAddr("fd7a:115c:a1e0::2"),
		},
		DNSName:  "botora.tail9.ts.net",
		HostName: "mywin",
	}, "", nil, false)
	joined := strings.Join(originsClient, ",")
	for _, want := range []string{
		"http://127.0.0.1:8787",
		"https://botora.tail9.ts.net",
		"http://100.64.1.2",
		"http://[fd7a:115c:a1e0::2]",
		"http://botora.tail9.ts.net",
		"http://botora",
		"http://mywin",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("ModeClient AllowedOrigins %v missing %q", originsClient, want)
		}
	}

	// Invalid Apply preserves prior state and returns error.
	if err := m.Apply(Config{Mode: "invalid"}); err == nil {
		t.Fatal("expected invalid mode error")
	}
	if got := m.Status(); got.Mode != ModeOff {
		t.Fatalf("status after invalid Apply = %+v", got)
	}
}
