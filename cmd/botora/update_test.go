package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"botora/internal/appsettings"
	"botora/internal/buildinfo"
	"botora/internal/store"
	"botora/internal/updater"
)

func TestUpdateCLIUsesSavedChannelUnlessOverridden(t *testing.T) {
	version := buildinfo.Version
	buildinfo.Version = "1.0.0"
	t.Cleanup(func() { buildinfo.Version = version })

	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := appsettings.NewVault(db, dir).Save(appsettings.Settings{UpdateChannel: updater.ChannelBeta}); err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(dir, "config.json")
	config, _ := json.Marshal(map[string]string{"data_dir": dir})
	if err := os.WriteFile(configPath, config, 0600); err != nil {
		t.Fatal(err)
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("BOTORA_UPDATE_PUBLIC_KEY", hex.EncodeToString(pub))
	manifest, _ := json.Marshal(updater.Manifest{
		Version:       "1.1.0-beta.1",
		Channel:       updater.ChannelBeta,
		SchemaVersion: store.SchemaVersion(),
		Assets: map[string]updater.Asset{runtime.GOOS + "-" + runtime.GOARCH + "-archive": {
			Name: "botora.zip", URL: "https://example.invalid/botora.zip", Size: 1,
			SHA256: strings.Repeat("0", 64), Kind: updater.AssetKindArchive,
		}},
	})
	signature, _ := updater.SignManifest(manifest, priv)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.json":
			_, _ = w.Write(manifest)
		case "/manifest.json.sig":
			_, _ = w.Write([]byte(signature))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	args := []string{"check", "-config", configPath, "-manifest-url", srv.URL + "/manifest.json"}
	if err := runUpdateCLI(args); err != nil {
		t.Fatalf("CLI ignored the saved Beta preference: %v", err)
	}
	if err := runUpdateCLI(append(args, "-channel", "stable")); err == nil || !strings.Contains(err.Error(), "清单渠道") {
		t.Fatalf("CLI ignored explicit Stable override: %v", err)
	}
}
