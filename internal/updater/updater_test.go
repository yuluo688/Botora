package updater

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"botora/internal/store"
)

func TestMain(m *testing.M) {
	if os.Getenv("BOTORA_TEST_UPDATER_CRASH") == "1" {
		os.Exit(2)
	}
	os.Exit(m.Run())
}

func TestSemVerCompare(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.0.0", "1.0.0", 0},
		{"v1.0.1", "1.0.0", 1},
		{"1.0.0", "1.0.1", -1},
		{"1.0.0-dev", "1.0.0", -1},
		{"1.0.0-beta.1", "1.0.0-alpha.9", 1},
		{"1.0.0-beta.2", "1.0.0-beta.10", -1},
		{"1.2.0", "1.2.0-rc.1", 1},
		{"1.2.0+build-with-hyphens.01", "1.2.0", 0},
		{"1.2.0-100000000000000000000", "1.2.0-99999999999999999999", 1},
		{"1.2.0-100000000000000000000", "1.2.0-a", -1},
		{"100000000000000000000.0.0", "99999999999999999999.0.0", 1},
	}
	for _, tc := range cases {
		got, err := CompareVersions(tc.a, tc.b)
		if err != nil {
			t.Fatalf("CompareVersions(%q, %q) error: %v", tc.a, tc.b, err)
		}
		if got != tc.want {
			t.Errorf("CompareVersions(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestParseVersionRejectsInvalidSemVer(t *testing.T) {
	for _, version := range []string{"channel-beta", "v1.2", "1.2.03", "1.2.3-", "1.2.3-beta.01", "1.2.3-beta_1", "1.2.3+", "1.2.3+build..1"} {
		if _, err := ParseVersion(version); err == nil {
			t.Errorf("accepted invalid version %q", version)
		}
	}
}

func TestManifestEd25519SignAndVerify(t *testing.T) {
	pubHex, privHex, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	pub, err := ParsePublicKeyHex(pubHex)
	if err != nil {
		t.Fatal(err)
	}
	priv, err := ParsePrivateKeyHex(privHex)
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte(`{"version":"1.2.0"}`)
	sig, err := SignManifest(payload, priv)
	if err != nil {
		t.Fatal(err)
	}
	if err := VerifyManifestSignature(payload, sig, pub); err != nil {
		t.Fatalf("expected valid signature: %v", err)
	}
	if err := VerifyManifestSignature([]byte(`{"version":"1.2.1"}`), sig, pub); err == nil {
		t.Fatal("tampered manifest passed signature check")
	}
	otherPubHex, _, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	otherPub, _ := ParsePublicKeyHex(otherPubHex)
	if err := VerifyManifestSignature(payload, sig, otherPub); err == nil {
		t.Fatal("wrong public key passed signature check")
	}
}

func TestMacOSAppUpdatesUseUniversalInstaller(t *testing.T) {
	app := filepath.Join(t.TempDir(), "Renamed Botora.app", "Contents", "MacOS", "botora")
	if !macOSAppExecutable(app) || macOSAppExecutable(filepath.Join("bin", "darwin-arm64", "botora")) {
		t.Fatal("the app bundle and portable binary must be distinguished")
	}
	if runtime.GOOS == "darwin" {
		env := DetectEnvironment(app, "1.0.0", false)
		if env.Kind != KindMacOSApp || env.CanSelfUpdate || env.CanSelfRestart {
			t.Fatalf("bundle update environment = %+v", env)
		}
	}
	manifest := Manifest{Assets: map[string]Asset{
		"darwin-universal-installer": {Name: "botora-macos.dmg", Kind: AssetKindInstaller},
		"darwin-arm64-archive":       {Name: "botora-darwin-arm64.tar.gz", Kind: AssetKindArchive},
	}}
	for _, arch := range []string{"arm64", "amd64"} {
		_, asset, ok := SelectAsset(manifest, "darwin", arch, KindMacOSApp)
		if !ok || asset.Name != "botora-macos.dmg" {
			t.Errorf("%s app selected %+v", arch, asset)
		}
	}
	if _, asset, ok := SelectAsset(manifest, "darwin", "arm64", KindLinuxWritable); !ok || asset.Kind != AssetKindArchive {
		t.Fatalf("portable build selected %+v", asset)
	}
	if err := ApplyStaged(t.Context(), HelperConfig{Kind: KindMacOSApp, TargetExe: app}); !errors.Is(err, ErrMacOSAppManualUpdate) {
		t.Fatalf("in-place replacement must be rejected before staging: %v", err)
	}
}

func buildTestZipArchive(t *testing.T, exeName string, exeBytes []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("botora-test/" + exeName)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(exeBytes); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(exeBytes)
	sw, err := zw.Create("botora-test/SHA256SUMS")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := sw.Write([]byte(hex.EncodeToString(sum[:]) + "  " + exeName + "\n")); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestCheckDownloadVerifyAndSchemaMismatch(t *testing.T) {
	pubHex, privHex, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	pub, _ := ParsePublicKeyHex(pubHex)
	priv, _ := ParsePrivateKeyHex(privHex)

	exeName := "botora"
	if runtime.GOOS == "windows" {
		exeName = "botora.exe"
	}
	archiveBytes := buildTestZipArchive(t, exeName, []byte("mock-botora-v1.1.0-binary"))
	archiveSHA := sha256.Sum256(archiveBytes)

	var srvURL string
	version := "1.1.0"
	var schemaVer int = 30
	var tamperZip bool
	currentManifestBytes := func() []byte {
		man := Manifest{
			Version:          version,
			Channel:          ChannelStable,
			PublishedAt:      "2026-11-28T10:00:00Z",
			SchemaVersion:    schemaVer,
			MinSchemaVersion: schemaVer,
			ReleaseNotes:     "测试发布说明",
			Assets: map[string]Asset{
				runtime.GOOS + "-" + runtime.GOARCH + "-archive": {
					Name:   "botora.zip",
					URL:    srvURL + "/botora.zip",
					Size:   int64(len(archiveBytes)),
					SHA256: hex.EncodeToString(archiveSHA[:]),
					Kind:   AssetKindArchive,
				},
			},
		}
		b, _ := json.Marshal(man)
		return b
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.json":
			_, _ = w.Write(currentManifestBytes())
		case "/manifest.json.sig":
			sig, _ := SignManifest(currentManifestBytes(), priv)
			_, _ = w.Write([]byte(sig))
		case "/botora.zip":
			out := append([]byte(nil), archiveBytes...)
			if tamperZip {
				out[len(out)-1] ^= 0xff
			}
			_, _ = w.Write(out)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	dataDir := t.TempDir()
	execDir := t.TempDir()
	envKind := KindLinuxWritable
	if runtime.GOOS == "windows" {
		envKind = KindWindowsPortable
	}
	opts := Options{
		CurrentVersion:      "1.0.0",
		Commit:              "abc1234",
		SchemaVersion:       30,
		DataDir:             dataDir,
		ExecPath:            filepath.Join(execDir, exeName),
		ManifestURLOverride: srvURL + "/manifest.json",
		PublicKey:           pub,
		EnvironmentOverride: &Environment{
			ExecPath:       filepath.Join(execDir, exeName),
			ExecDir:        execDir,
			Kind:           envKind,
			CanSelfUpdate:  true,
			CanSelfRestart: true,
		},
	}

	noKey := opts
	noKey.PublicKey = nil
	noKey.MirrorURL = "https://mirror.example.test"
	t.Setenv("BOTORA_UPDATE_PUBLIC_KEY", "")
	if _, err := Check(t.Context(), noKey); err == nil || !strings.Contains(err.Error(), "公钥") {
		t.Fatalf("update without a trust key was accepted: %v", err)
	}

	res, err := Check(context.Background(), opts)
	if err != nil {
		t.Fatalf("Check failed: %v", err)
	}
	if !res.UpdateAvailable || !res.SchemaCompatible || !res.SignatureVerified {
		t.Fatalf("unexpected CheckResult: %+v", res)
	}

	// Tampered download must be rejected by SHA-256 verification.
	tamperZip = true
	if _, err := Download(context.Background(), opts, res, nil); err == nil {
		t.Fatal("tampered zip download succeeded unexpectedly")
	}
	tamperZip = false

	// Valid download should extract binary and write staged.json.
	staged, err := Download(context.Background(), opts, res, nil)
	if err != nil {
		t.Fatalf("Download failed: %v", err)
	}
	if err := VerifyStagedIntegrity(staged, opts); err != nil {
		t.Fatalf("VerifyStagedIntegrity failed: %v", err)
	}
	if runtime.GOOS == "windows" {
		if _, err := os.Stat(filepath.Join(execDir, "botora.next.exe")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("download created a launcher drop-in: %v", err)
		}
	}
	asset, err := verifiedStagedAsset(staged, envKind, opts.CurrentVersion, opts.SchemaVersion, opts.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	// The application's binaries must be freshly extracted from the verified package.
	oldExtract := filepath.Join(filepath.Dir(staged.AssetPath), "extracted")
	if err := os.MkdirAll(oldExtract, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oldExtract, exeName), []byte("unverified placeholder"), 0600); err != nil {
		t.Fatal(err)
	}
	files, err := prepareUpdateFiles(staged, asset, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	actual, err := os.ReadFile(files.BinaryPath)
	if err != nil || string(actual) != "mock-botora-v1.1.0-binary" {
		t.Fatalf("application used the wrong file: %q %v", actual, err)
	}

	// Cross-schema update must report SchemaCompatible=false and block apply.
	schemaVer = 31
	resMismatch, err := Check(context.Background(), opts)
	if err != nil {
		t.Fatalf("Check mismatch failed: %v", err)
	}
	if resMismatch.SchemaCompatible {
		t.Fatal("expected SchemaCompatible=false when manifest.SchemaVersion=31")
	}
	if _, err := Download(context.Background(), opts, resMismatch, nil); !errors.Is(err, ErrSchemaMismatch) {
		t.Fatalf("expected schema mismatch, got %v", err)
	}

	version = "1.1.0-rc.1"
	if _, err := Check(t.Context(), opts); err == nil || !strings.Contains(err.Error(), "清单渠道") {
		t.Fatalf("Stable accepted a prerelease from a custom manifest: %v", err)
	}
}

func TestWindowsArchiveRemainsPortableWithTray(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows layout")
	}
	dir := t.TempDir()
	for _, exe := range []string{"botora.exe", "botora-tray.exe"} {
		if err := os.WriteFile(filepath.Join(dir, exe), []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	env := DetectEnvironment(filepath.Join(dir, "botora.exe"), "1.0.0", true)
	if env.Kind != KindWindowsPortable || !env.ManagedByTray {
		t.Fatalf("archive was misidentified: %+v", env)
	}
}

func TestApplyWithBackupAndAutoRollback(t *testing.T) {
	// Initialize a real store so BackupBeforeUpdate exercises platform.Backup.
	rootDir := t.TempDir()
	dataDir := filepath.Join(rootDir, "data")
	db, err := store.Open(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.CreateBot("req-backup-test", "保留测试机器人", "测试角色"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// Use the current test binary itself as a failing executable (when invoked with
	// `serve`, standard `go test` binary prints flag error and exits non-zero!).
	selfBin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	selfBytes, err := os.ReadFile(selfBin)
	if err != nil {
		t.Fatal(err)
	}
	binDir := filepath.Join(rootDir, "bin")
	if err := os.MkdirAll(binDir, 0755); err != nil {
		t.Fatal(err)
	}
	exeName := "botora"
	if runtime.GOOS == "windows" {
		exeName = "botora.exe"
	}
	targetExe := filepath.Join(binDir, exeName)
	if err := os.WriteFile(targetExe, []byte("old-known-good-exe"), 0755); err != nil {
		t.Fatal(err)
	}

	archiveBytes := buildTestZipArchive(t, exeName, selfBytes)
	archiveSHA := sha256.Sum256(archiveBytes)
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.json", "/manifest.json.sig":
			doc, _ := json.Marshal(Manifest{
				Version:       "1.1.0",
				Channel:       ChannelStable,
				PublishedAt:   "2026-11-28T10:00:00Z",
				SchemaVersion: store.SchemaVersion(),
				Assets: map[string]Asset{
					runtime.GOOS + "-" + runtime.GOARCH + "-archive": {
						Name:   "botora.zip",
						URL:    "http://" + r.Host + "/botora.zip",
						Size:   int64(len(archiveBytes)),
						SHA256: hex.EncodeToString(archiveSHA[:]),
						Kind:   AssetKindArchive,
					},
				},
			})
			if r.URL.Path == "/manifest.json.sig" {
				sig, _ := SignManifest(doc, priv)
				doc = []byte(sig)
			}
			_, _ = w.Write(doc)
		case "/botora.zip":
			_, _ = w.Write(archiveBytes)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	kind := KindLinuxWritable
	if runtime.GOOS == "windows" {
		kind = KindWindowsPortable
	}
	opts := Options{
		CurrentVersion:      "1.0.0",
		SchemaVersion:       store.SchemaVersion(),
		DataDir:             dataDir,
		ExecPath:            targetExe,
		ManifestURLOverride: srv.URL + "/manifest.json",
		PublicKey:           pub,
		EnvironmentOverride: &Environment{
			ExecPath:       targetExe,
			ExecDir:        binDir,
			Kind:           kind,
			CanSelfUpdate:  true,
			CanSelfRestart: true,
		},
	}
	res, err := Check(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	staged, err := Download(context.Background(), opts, res, nil)
	if err != nil {
		t.Fatal(err)
	}

	// Launching `selfBytes` with BOTORA_TEST_UPDATER_CRASH=1 fails immediately -> triggers automatic rollback!
	t.Setenv("BOTORA_TEST_UPDATER_CRASH", "1")
	err = ApplyStaged(context.Background(), HelperConfig{
		Kind:          kind,
		TargetExe:     targetExe,
		DataDir:       dataDir,
		OldVersion:    "1.0.0",
		Relaunch:      true,
		HealthURL:     "http://127.0.0.1:1/never-healthy",
		Staged:        staged,
		PublicKey:     pub,
		SchemaVersion: store.SchemaVersion(),
		BackupParent:  filepath.Join(rootDir, "backups"),
	})
	if err == nil {
		t.Fatal("expected rollback error when newly launched binary exits prematurely")
	}
	restoredBytes, err := os.ReadFile(targetExe)
	if err != nil {
		t.Fatal(err)
	}
	if string(restoredBytes) != "old-known-good-exe" {
		t.Fatalf("binary was not rolled back! got len=%d", len(restoredBytes))
	}
	backupEntries, err := os.ReadDir(filepath.Join(rootDir, "backups"))
	if err != nil || len(backupEntries) != 1 {
		t.Fatalf("expected 1 pre-update backup folder, got %v (%v)", backupEntries, err)
	}
	if _, err := os.Stat(filepath.Join(rootDir, "backups", backupEntries[0].Name(), "botora.sqlite")); err != nil {
		t.Fatalf("backup missing botora.sqlite: %v", err)
	}
}

func TestUpdateReadinessRequiresSetupResponse(t *testing.T) {
	for _, tc := range []struct {
		status int
		body   string
		ready  bool
	}{
		{http.StatusOK, `{"required":false}`, true},
		{http.StatusOK, `{"required":true}`, true},
		{http.StatusFound, `{"required":false}`, false},
		{http.StatusNotFound, `{"required":false}`, false},
		{http.StatusOK, `<html>another service</html>`, false},
		{http.StatusOK, `{}`, false},
	} {
		response := httptest.NewRecorder()
		response.WriteHeader(tc.status)
		response.Body.WriteString(tc.body)
		res := response.Result()
		got := setupReady(res)
		res.Body.Close()
		if got != tc.ready {
			t.Errorf("setupReady(%d, %q) = %t, want %t", tc.status, tc.body, got, tc.ready)
		}
	}
}

func TestManagerWaitIdleAndForceApply(t *testing.T) {
	exeName := "botora"
	if runtime.GOOS == "windows" {
		exeName = "botora.exe"
	}
	archiveBytes := buildTestZipArchive(t, exeName, []byte("v1.0.1-bytes"))
	archiveSHA := sha256.Sum256(archiveBytes)

	var srvURL string
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/manifest.json", "/manifest.json.sig":
			doc, _ := json.Marshal(Manifest{
				Version:       "1.0.1",
				Channel:       ChannelStable,
				PublishedAt:   "2026-11-28T10:00:00Z",
				SchemaVersion: 30,
				Assets: map[string]Asset{
					runtime.GOOS + "-" + runtime.GOARCH + "-archive": {
						Name:   "botora.zip",
						URL:    srvURL + "/botora.zip",
						Size:   int64(len(archiveBytes)),
						SHA256: hex.EncodeToString(archiveSHA[:]),
						Kind:   AssetKindArchive,
					},
				},
			})
			if r.URL.Path == "/manifest.json.sig" {
				sig, _ := SignManifest(doc, priv)
				doc = []byte(sig)
			}
			_, _ = w.Write(doc)
		case "/botora.zip":
			_, _ = w.Write(archiveBytes)
		}
	}))
	defer srv.Close()
	srvURL = srv.URL

	var activeCount atomic.Int32
	activeCount.Store(1)
	applied := make(chan HelperConfig, 1)

	kind := KindLinuxWritable
	if runtime.GOOS == "windows" {
		kind = KindWindowsPortable
	}
	execDir := t.TempDir()
	mgr := NewManager(t.Context(), Options{
		CurrentVersion:      "1.0.0",
		SchemaVersion:       30,
		DataDir:             t.TempDir(),
		ExecPath:            filepath.Join(execDir, exeName),
		ManifestURLOverride: srvURL + "/manifest.json",
		PublicKey:           pub,
		EnvironmentOverride: &Environment{
			ExecPath:       filepath.Join(execDir, exeName),
			ExecDir:        execDir,
			Kind:           kind,
			CanSelfUpdate:  true,
			CanSelfRestart: true,
		},
	}, Preferences{AutoCheck: false, AutoDownload: false, Channel: ChannelStable}, func() Blockers {
		return Blockers{ActiveTasks: int(activeCount.Load())}
	}, func(cfg HelperConfig) error {
		applied <- cfg
		return nil
	})

	if _, err := mgr.CheckNow(t.Context()); err != nil {
		t.Fatal(err)
	}
	if st, err := mgr.DownloadNow(t.Context()); err != nil || !st.ReadyToInstall {
		t.Fatalf("DownloadNow failed: %v %+v", err, st)
	}

	if _, err := mgr.Apply(ApplyRequest{}); !errors.Is(err, ErrApplyBlocked) {
		t.Fatalf("expected ErrApplyBlocked, got %v", err)
	}
	st, err := mgr.Apply(ApplyRequest{WaitIdle: true})
	if err != nil || !st.WaitIdlePending || st.State != StateWaitIdle {
		t.Fatalf("expected StateWaitIdle, got err=%v status=%+v", err, st)
	}
	mgr.UpdatePreferences(Preferences{Channel: ChannelBeta})
	if st := mgr.Status(); st.ReadyToInstall || st.WaitIdlePending || st.UpdateAvailable {
		t.Fatalf("changing channel retained a stale candidate: %+v", st)
	}
	mgr.UpdatePreferences(Preferences{Channel: ChannelStable})
	if _, err := mgr.CheckNow(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.DownloadNow(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Apply(ApplyRequest{WaitIdle: true}); err != nil {
		t.Fatal(err)
	}

	activeCount.Store(0)
	mgr.maybeApplyWhenIdle()

	select {
	case cfg := <-applied:
		if cfg.Staged.Manifest.Version != "1.0.1" {
			t.Fatalf("unexpected applied version: %s", cfg.Staged.Manifest.Version)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for idle update apply")
	}
}

func TestPrivateGitHubAPICheckAndDownload(t *testing.T) {
	pubHex, privHex, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	pub, _ := ParsePublicKeyHex(pubHex)
	priv, _ := ParsePrivateKeyHex(privHex)

	exeName := "botora"
	if runtime.GOOS == "windows" {
		exeName = "botora.exe"
	}
	archiveBytes := buildTestZipArchive(t, exeName, []byte("private-repo-v1.0.2"))
	archiveSHA := sha256.Sum256(archiveBytes)

	const tok = "ghp_synthetic_private_test_token"
	man := Manifest{
		Version:       "1.0.2-beta.1",
		Channel:       ChannelBeta,
		PublishedAt:   "2026-11-29T00:00:00Z",
		SchemaVersion: 30,
		Assets: map[string]Asset{
			runtime.GOOS + "-" + runtime.GOARCH + "-archive": {
				Name:   "botora-archive.zip",
				URL:    "https://github.com/yuluo688/Botora/releases/download/v1.0.2-beta.1/botora-archive.zip",
				Size:   int64(len(archiveBytes)),
				SHA256: hex.EncodeToString(archiveSHA[:]),
				Kind:   AssetKindArchive,
			},
		},
	}
	manBytes, _ := json.Marshal(man)
	sig, _ := SignManifest(manBytes, priv)

	// Separate CDN server (different port -> different host in URL) to verify redirect strips Authorization.
	cdnSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Errorf("Authorization header leaked across redirect to %s", r.Host)
			http.Error(w, "auth leaked", http.StatusBadRequest)
			return
		}
		_, _ = w.Write(archiveBytes)
	}))
	defer cdnSrv.Close()

	var apiSrvURL string
	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+tok {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/repos/" + DefaultRepo + "/releases":
			assetsURL := apiSrvURL + "/repos/" + DefaultRepo + "/releases/assets/"
			_ = json.NewEncoder(w).Encode([]githubRelease{{
				TagName:    "v1.0.2-beta.1",
				Prerelease: true,
				Assets: []githubReleaseAsset{
					{Name: "manifest.json", APIURL: assetsURL + "1"},
					{Name: "manifest.json.sig", APIURL: assetsURL + "2"},
					{Name: "botora-archive.zip", APIURL: assetsURL + "3"},
				},
			}})
		case "/repos/" + DefaultRepo + "/releases/assets/1":
			if r.Header.Get("Accept") != "application/octet-stream" {
				http.Error(w, "missing octet-stream accept", http.StatusBadRequest)
				return
			}
			_, _ = w.Write(manBytes)
		case "/repos/" + DefaultRepo + "/releases/assets/2":
			_, _ = w.Write([]byte(sig))
		case "/repos/" + DefaultRepo + "/releases/assets/3":
			http.Redirect(w, r, cdnSrv.URL+"/signed-asset", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer apiSrv.Close()
	apiSrvURL = apiSrv.URL

	execDir := t.TempDir()
	kind := KindLinuxWritable
	if runtime.GOOS == "windows" {
		kind = KindWindowsPortable
	}
	opts := Options{
		CurrentVersion: "1.0.0",
		SchemaVersion:  30,
		DataDir:        t.TempDir(),
		ExecPath:       filepath.Join(execDir, exeName),
		Channel:        ChannelBeta,
		PublicKey:      pub,
		GitHubToken:    tok,
		GitHubAPIBase:  apiSrvURL,
		EnvironmentOverride: &Environment{
			ExecPath:       filepath.Join(execDir, exeName),
			ExecDir:        execDir,
			Kind:           kind,
			CanSelfUpdate:  true,
			CanSelfRestart: true,
		},
	}
	res, err := Check(context.Background(), opts)
	if err != nil {
		t.Fatalf("private Check failed: %v", err)
	}
	if !res.UpdateAvailable || !res.SignatureVerified || res.Manifest.Version != "1.0.2-beta.1" {
		t.Fatalf("unexpected private check result: %+v", res)
	}
	staged, err := Download(context.Background(), opts, res, nil)
	if err != nil {
		t.Fatalf("private Download failed: %v", err)
	}
	if staged.AssetPath == "" {
		t.Fatal("expected extracted binary from private download")
	}
}
