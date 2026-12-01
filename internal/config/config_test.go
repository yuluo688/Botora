package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"botora/internal/sites"
)

func TestFixtureModelOptIn(t *testing.T) {
	if m, err := (Config{}).NewFixtureModel("unused"); err != nil || m != nil {
		t.Fatal("the default must not call an external model")
	}
	path := filepath.Join(t.TempDir(), "botora.json")
	write := func(modelJSON string) {
		t.Helper()
		b := []byte(`{"data_dir":".","fixture_model":{` + modelJSON + `}}`)
		if err := os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	const opts = `"endpoint":"https://example.org/v1/responses","model":"test-model","protocol":"responses"`
	write(opts)
	c, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if m, err := c.NewFixtureModel(""); err == nil || m != nil {
		t.Fatal("an explicitly configured model must not silently fall back")
	}
	if m, err := c.NewFixtureModel("test-only"); err != nil || m == nil {
		t.Fatal("valid opt-in fixture model config rejected", err)
	}
	write(opts + `,"api_key":"must-not-be-in-json"`)
	if _, err := Load(path); err == nil {
		t.Fatal("accepted a key in the JSON config")
	}
}

func TestBrowserLoginConfigOnlyAcceptsPublicHTTPS(t *testing.T) {
	if _, ok := sites.PublicWeb("https://example.org/login"); ok {
		t.Fatal("a login entry must remain unavailable to anonymous browsing")
	}
	path := filepath.Join(t.TempDir(), "botora.json")
	for entry, want := range map[string]string{
		"": "", "https://Example.org/login": "https://example.org/login", "https://example.org": "https://example.org/",
		"http://example.org/login": "", "https://example.org:443/login": "", "https://127.0.0.1/login": "",
		"https://box.internal/login": "", "https://user:pass@example.org/login": "", "https://example.org/login?token=sensitive": "",
		"https://example.org/login#code": "", "https://example.org/checkout": "",
	} {
		data, err := json.Marshal(map[string]string{"data_dir": ".", "browser_login_url": entry})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(path)
		if entry != "" && want == "" {
			if err == nil {
				t.Errorf("unexpectedly accepted %q", entry)
			}
		} else if err != nil || cfg.BrowserLoginURL != want {
			t.Errorf("wanted %q, got %q (%v)", want, cfg.BrowserLoginURL, err)
		}
	}
}

func TestLoginReadRequiresExplicitSameHostDocumentAndSelector(t *testing.T) {
	const login = "https://example.org/login"
	for _, tc := range []struct {
		entry, document, selector string
		ok                        bool
	}{
		{login, "", "", true},
		{login, "https://Example.org/report", "#report", true},
		{"", "https://example.org/report", "main", false},
		{login, "https://example.org/report", "", false},
		{login, "", "main", false},
		{login, "https://example.org/report", "body *", false},
		{login, login, "main", false},
		{login, "https://example.org/verify", "main", false},
		{login, "https://other.example.org/report", "main", false},
		{login, "https://example.org/report?token=abc", "main", false},
	} {
		data, _ := json.Marshal(map[string]string{"data_dir": ".", "browser_login_url": tc.entry, "browser_login_read_url": tc.document, "browser_login_read_selector": tc.selector})
		path := filepath.Join(t.TempDir(), "botora.json")
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		if cfg, err := Load(path); (err == nil) != tc.ok || (tc.ok && cfg.BrowserLoginRead != strings.Replace(tc.document, "Example.org", "example.org", 1)) {
			t.Errorf("unexpected login read validation for %+v: %+v, %v", tc, cfg, err)
		}
	}
}

func TestRetiredConfigFieldsAreRejected(t *testing.T) {
	file := filepath.Join(t.TempDir(), "botora.json")
	for _, field := range []string{"production_model", "public_browsing", "preview_proxy"} {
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

func TestScopedLoginReadConfig(t *testing.T) {
	for _, tc := range []struct {
		path, data, fixed string
		ok                bool
	}{
		{"/articles/", "", "", true},
		{"/articles/", "/api/read/", "", true},
		{"/", "", "", false},
		{"/articles", "", "", false},
		{"/articles/../", "", "", false},
		{"/articles/", "https://example.org/api/", "", false},
		{"/articles/", "/logout/", "", false},
		{"/articles/", "", "https://example.org/report", false},
	} {
		data, _ := json.Marshal(map[string]string{
			"data_dir": ".", "browser_login_url": "https://example.org/login", "browser_login_read_selector": "article",
			"browser_login_read_path_prefix": tc.path, "browser_login_read_json_prefix": tc.data, "browser_login_read_url": tc.fixed,
		})
		file := filepath.Join(t.TempDir(), "botora.json")
		if err := os.WriteFile(file, data, 0600); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(file)
		if (err == nil) != tc.ok || tc.ok && (cfg.BrowserLoginPath != tc.path || cfg.BrowserLoginJSON != tc.data) {
			t.Errorf("unexpected scoped login validation for %+v: %v", tc, err)
		}
	}
}
