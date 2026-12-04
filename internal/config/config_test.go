package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRetiredConfigFieldsAreRejected(t *testing.T) {
	file := filepath.Join(t.TempDir(), "botora.json")
	for _, field := range []string{
		"production_model", "public_browsing", "preview_proxy",
		"fixture_model", "github_login", "workspace_patches", "desktop_image", "x_account_id", "browser_login_url",
	} {
		if err := os.WriteFile(file, []byte(`{"data_dir":".","`+field+`":null}`), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(file); err == nil || !strings.Contains(err.Error(), field) {
			t.Errorf("retired field %q was not rejected: %v", field, err)
		}
	}
}

func TestDesktopVideoIP(t *testing.T) {
	file := filepath.Join(t.TempDir(), "botora.json")
	for _, tc := range []struct {
		input, want string
		valid       bool
	}{
		{"", "", true},
		{"100.100.12.34", "100.100.12.34", true},
		{"::ffff:100.100.12.34", "100.100.12.34", true},
		{"fd7a:115c:a1e0::1", "fd7a:115c:a1e0::1", true},
		{"0.0.0.0", "", false},
		{"100.100.12.34/32", "", false},
		{"127.0.0.1", "", false},
		{"ff02::1", "", false},
	} {
		t.Run(tc.input, func(t *testing.T) {
			data, err := json.Marshal(map[string]string{"data_dir": ".", "desktop_video_ip": tc.input})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(file, data, 0600); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(file)
			if (err == nil) != tc.valid || (tc.valid && cfg.DesktopVideoIP != tc.want) {
				t.Fatalf("desktop_video_ip = %q, error = %v, want %q (valid: %t)", cfg.DesktopVideoIP, err, tc.want, tc.valid)
			}
		})
	}
}

func TestLimitsConfigValidation(t *testing.T) {
	file := filepath.Join(t.TempDir(), "botora.json")
	if err := os.WriteFile(file, []byte(`{"data_dir":".","limits":{"chat_input_file_max_bytes":67108864,"resource_aware":true}}`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(file)
	if err != nil || cfg.Limits == nil || cfg.Limits.ChatInputFileMaxBytes == nil || *cfg.Limits.ChatInputFileMaxBytes != 67108864 {
		t.Fatalf("expected valid limits override, got cfg=%+v err=%v", cfg, err)
	}
	if err := os.WriteFile(file, []byte(`{"data_dir":".","limits":{"chat_input_file_max_bytes":-1}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(file); err == nil {
		t.Fatal("expected negative limit override to fail config load")
	}
}

func TestTailscaleAndAllowedOriginsConfig(t *testing.T) {
	file := filepath.Join(t.TempDir(), "botora.json")
	if err := os.WriteFile(file, []byte(`{
		"data_dir": ".",
		"listen": "100.64.10.2:8787",
		"public_origin": "http://100.64.10.2:8787",
		"allowed_origins": ["https://botora.tail123.ts.net/", "https://botora.tail123.ts.net"],
		"tailscale": {"mode": "client", "client_direct": true}
	}`), 0600); err == nil {
		// Trailing slash in allowed_origins must fail validation cleanly.
		if _, loadErr := Load(file); loadErr == nil {
			t.Fatal("expected allowed_origins entry with path slash to fail")
		}
	}

	if err := os.WriteFile(file, []byte(`{
		"data_dir": ".",
		"listen": "100.64.10.2:8787",
		"public_origin": "http://100.64.10.2:8787",
		"allowed_origins": ["https://botora.tail123.ts.net:443", "http://127.0.0.1:8787", "https://botora.tail123.ts.net"],
		"tailscale": {"mode": "tsnet", "hostname": "My-Bot", "auth_key": "tskey-auth-1"},
		"login_client_ip_header": "X-Forwarded-For"
	}`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(file)
	if err != nil {
		t.Fatalf("expected valid tailscale config, got err=%v", err)
	}
	if len(cfg.AllowedOrigins) != 2 || cfg.AllowedOrigins[0] != "https://botora.tail123.ts.net" {
		t.Fatalf("unexpected allowed_origins: %v", cfg.AllowedOrigins)
	}
	if cfg.Tailscale == nil || cfg.Tailscale.Mode != "tsnet" || cfg.Tailscale.Hostname != "my-bot" {
		t.Fatalf("unexpected tailscale config: %+v", cfg.Tailscale)
	}

	// Non-Tailscale LAN HTTP must still be rejected.
	if err := os.WriteFile(file, []byte(`{"data_dir":".","listen":"192.168.1.10:8787","public_origin":"http://192.168.1.10:8787"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(file); err == nil {
		t.Fatal("expected LAN HTTP listen to be rejected")
	}
}

func TestRemoteAccessBootstrapConfig(t *testing.T) {
	file := filepath.Join(t.TempDir(), "botora.json")
	for _, test := range []struct {
		name   string
		config string
		valid  bool
	}{
		{
			name:   "public IP behind NAT",
			config: "{\"data_dir\":\".\",\"remote_access\":{\"local_only\":false,\"listen\":\"10.0.0.8:8787\",\"origins\":[\"http://203.0.113.42:18787/\"]}}",
			valid:  true,
		},
		{
			name:   "invalid origin",
			config: "{\"data_dir\":\".\",\"remote_access\":{\"listen\":\"10.0.0.8:8787\",\"origins\":[\"http://example.test/path\"]}}",
		},
		{
			name:   "wildcard bind",
			config: "{\"data_dir\":\".\",\"remote_access\":{\"listen\":\"0.0.0.0:8787\"}}",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := os.WriteFile(file, []byte(test.config), 0600); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(file)
			if !test.valid {
				if err == nil || !strings.Contains(err.Error(), "remote_access") {
					t.Fatalf("invalid bootstrap config was accepted: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			access := cfg.RemoteAccess
			if cfg.Listen != ":8787" || access == nil || access.RequireHTTPS ||
				access.HTTPListen() != "10.0.0.8:8787" || len(access.Origins) != 1 || access.Origins[0] != "http://203.0.113.42:18787" {
				t.Fatalf("unexpected bootstrap settings: main=%s remote=%+v", cfg.Listen, access)
			}
		})
	}
}
