package platform

import "testing"

func TestLocalTCPAddress(t *testing.T) {
	for input, want := range map[string]string{
		":8787":            "127.0.0.1:8787",
		"0.0.0.0:8787":     "127.0.0.1:8787",
		"[::]:8787":        "[::1]:8787",
		"127.0.0.1:8796":   "127.0.0.1:8796",
		"100.64.10.2:8787": "100.64.10.2:8787",
	} {
		if got := LocalTCPAddress(input); got != want {
			t.Errorf("LocalTCPAddress(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestTCPListenerCovers(t *testing.T) {
	for _, tc := range []struct {
		bound, endpoint string
		covered         bool
	}{
		{":8787", "100.64.10.2:8787", true},
		{"[::]:8787", "100.64.10.2:8787", true},
		{"[::]:8787", "[fd7a:115c:a1e0::2]:8787", true},
		{"0.0.0.0:8787", "100.64.10.2:8787", true},
		{"0.0.0.0:8787", "[fd7a:115c:a1e0::2]:8787", false},
		{"[::]:8787", "100.64.10.2:8796", false},
		{"127.0.0.1:8787", "100.64.10.2:8787", false},
		{"127.0.0.1:8787", "[::ffff:127.0.0.1]:8787", true},
	} {
		if got := TCPListenerCovers(tc.bound, tc.endpoint); got != tc.covered {
			t.Errorf("TCPListenerCovers(%q, %q) = %t, want %t", tc.bound, tc.endpoint, got, tc.covered)
		}
	}
}
