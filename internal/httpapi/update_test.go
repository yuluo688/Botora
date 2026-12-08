package httpapi

import (
	"archive/zip"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"botora/internal/appsettings"
	"botora/internal/buildinfo"
	"botora/internal/store"
	"botora/internal/tasks"
	"botora/internal/updater"
)

func TestUpdateChannelDefaultsAndPersists(t *testing.T) {
	originalVersion := buildinfo.Version
	t.Cleanup(func() { buildinfo.Version = originalVersion })
	for _, tt := range []struct {
		initial, replacement, want string
	}{
		{"1.2.0+build-with-hyphens", "1.3.0-beta.1", updater.ChannelStable},
		{"v1.2.0-rc.1+build", "1.2.0", updater.ChannelBeta},
	} {
		t.Run(tt.initial, func(t *testing.T) {
			dir := t.TempDir()
			db, err := store.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()

			for _, version := range []string{tt.initial, tt.replacement} {
				buildinfo.Version = version
				settings, _, err := NewApplicationSettings(db, dir, "http://localhost", appsettings.Settings{}, nil)
				if err != nil {
					t.Fatal(err)
				}
				prefs := settings.UpdatePreferences()
				settings.Close()
				if prefs.Channel != tt.want {
					t.Fatalf("running %s with channel %q, want %q", version, prefs.Channel, tt.want)
				}
			}
		})
	}
}

func TestSystemUpdateEndpointsAndPreferencesValidation(t *testing.T) {
	originalVersion := buildinfo.Version
	buildinfo.Version = "1.0.0"
	t.Cleanup(func() { buildinfo.Version = originalVersion })

	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	const origin = "http://127.0.0.1:8792"
	settings, opts, err := NewApplicationSettings(db, dir, origin, appsettings.Settings{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	svc := tasks.New(t.Context(), db, nil, opts)
	defer svc.Close()

	exeName := "botora"
	if runtime.GOOS == "windows" {
		exeName = "botora.exe"
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	wZip, _ := zw.Create("pkg/" + exeName)
	_, _ = wZip.Write([]byte("new-binary-v1.0.2"))
	_ = zw.Close()
	zipBytes := buf.Bytes()
	zipSHA := sha256.Sum256(zipBytes)

	var srvURL string
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.json", "/manifest.json.sig":
			doc, _ := json.Marshal(updater.Manifest{
				Version:       "1.0.2",
				Channel:       updater.ChannelStable,
				PublishedAt:   "2026-11-28T10:00:00Z",
				SchemaVersion: store.SchemaVersion(),
				ReleaseNotes:  "HTTP API 测试发布说明",
				Assets: map[string]updater.Asset{
					runtime.GOOS + "-" + runtime.GOARCH + "-archive": {
						Name:   "botora.zip",
						URL:    srvURL + "/botora.zip",
						Size:   int64(len(zipBytes)),
						SHA256: hex.EncodeToString(zipSHA[:]),
						Kind:   updater.AssetKindArchive,
					},
				},
			})
			if r.URL.Path == "/manifest.json.sig" {
				sig, _ := updater.SignManifest(doc, priv)
				doc = []byte(sig)
			}
			_, _ = w.Write(doc)
		case "/botora.zip":
			_, _ = w.Write(zipBytes)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	var blocked atomic.Bool
	blocked.Store(true)
	var applied atomic.Bool
	kind := updater.KindLinuxWritable
	if runtime.GOOS == "windows" {
		kind = updater.KindWindowsPortable
	}
	execDir := t.TempDir()
	mgr := updater.NewManager(t.Context(), updater.Options{
		CurrentVersion:      "1.0.0",
		Commit:              "testsha",
		SchemaVersion:       store.SchemaVersion(),
		DataDir:             dir,
		ExecPath:            filepath.Join(execDir, exeName),
		ManifestURLOverride: srvURL + "/manifest.json",
		PublicKey:           pub,
		EnvironmentOverride: &updater.Environment{
			ExecPath:       filepath.Join(execDir, exeName),
			ExecDir:        execDir,
			Kind:           kind,
			CanSelfUpdate:  true,
			CanSelfRestart: true,
		},
	}, settings.UpdatePreferences(), func() updater.Blockers {
		if blocked.Load() {
			return updater.Blockers{ActiveTasks: 1}
		}
		return updater.Blockers{}
	}, func(updater.HelperConfig) error {
		applied.Store(true)
		return nil
	})
	settings.SetUpdater(mgr)
	h := NewApplication(db, svc, origin, "", settings)

	// Unauthenticated check must fail with 401.
	if w := webCall(h, "GET", origin, "/api/system/update", "", nil, ""); w.Code != 401 {
		t.Fatalf("expected 401 unauthenticated, got %d", w.Code)
	}

	setupResp := webCall(h, "POST", origin, "/api/setup", `{"password":"Web1!Test","confirm_password":"Web1!Test"}`, nil, "")
	if setupResp.Code != 201 {
		t.Fatalf("setup failed: %d %s", setupResp.Code, setupResp.Body.String())
	}
	cookie := setupResp.Result().Cookies()[0]
	var sess struct{ CSRF string }
	_ = json.Unmarshal(setupResp.Body.Bytes(), &sess)

	// CSRF is required on POST endpoints.
	if w := webCall(h, "POST", origin, "/api/system/update/check", "", cookie, ""); w.Code != 403 {
		t.Fatalf("expected 403 without CSRF, got %d", w.Code)
	}

	// Settings validation rejects non-HTTPS mirror URLs and invalid channels.
	badMirror := `{"revision":0,"update_mirror_url":"http://insecure.example"}`
	if w := webCall(h, "PUT", origin, "/api/settings", badMirror, cookie, sess.CSRF); w.Code != 400 {
		t.Fatalf("expected 400 for http mirror, got %d %s", w.Code, w.Body.String())
	}
	goodSettings := `{"revision":0,"update_auto_check":false,"update_auto_download":false,"update_channel":"beta","update_mirror_url":"https://mirror.example.com/"}`
	if w := webCall(h, "PUT", origin, "/api/settings", goodSettings, cookie, sess.CSRF); w.Code != 200 {
		t.Fatalf("expected 200 for valid update prefs, got %d %s", w.Code, w.Body.String())
	}
	withoutChannel := `{"revision":1,"update_auto_check":false,"update_auto_download":false,"update_mirror_url":"https://mirror.example.com"}`
	w := webCall(h, "PUT", origin, "/api/settings", withoutChannel, cookie, sess.CSRF)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"update_channel":"beta"`) || mgr.Status().Preferences.Channel != updater.ChannelBeta {
		t.Fatalf("omitting the channel changed Beta preference: %d %s", w.Code, w.Body.String())
	}

	// Check + Download + Blocked Apply -> 409; Unblocked Apply -> 202.
	checkResp := webCall(h, "POST", origin, "/api/system/update/check", "", cookie, sess.CSRF)
	if checkResp.Code != 200 || !strings.Contains(checkResp.Body.String(), `"update_available":true`) {
		t.Fatalf("unexpected check response: %d %s", checkResp.Code, checkResp.Body.String())
	}
	dlResp := webCall(h, "POST", origin, "/api/system/update/download", "", cookie, sess.CSRF)
	if dlResp.Code != 200 || !strings.Contains(dlResp.Body.String(), `"ready_to_install":true`) {
		t.Fatalf("unexpected download response: %d %s", dlResp.Code, dlResp.Body.String())
	}
	blockedResp := webCall(h, "POST", origin, "/api/system/update/apply", `{}`, cookie, sess.CSRF)
	if blockedResp.Code != 409 || !strings.Contains(blockedResp.Body.String(), `"update_blocked"`) {
		t.Fatalf("expected 409 update_blocked, got %d %s", blockedResp.Code, blockedResp.Body.String())
	}
	blocked.Store(false)
	applyResp := webCall(h, "POST", origin, "/api/system/update/apply", `{}`, cookie, sess.CSRF)
	if applyResp.Code != 202 || !applied.Load() {
		t.Fatalf("expected 202 and apply trigger, got %d %s", applyResp.Code, applyResp.Body.String())
	}
}
