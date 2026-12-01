package updater

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	DefaultRepo       = "yuluo688/Botora"
	StableManifestURL = "https://github.com/" + DefaultRepo + "/releases/latest/download/manifest.json"
	BetaManifestURL   = "https://github.com/" + DefaultRepo + "/releases/download/channel-beta/manifest.json"

	maxManifestBytes = 512 << 10 // 512 KiB
	maxSigBytes      = 4 << 10   // 4 KiB
	maxAssetBytes    = 512 << 20 // 512 MiB
	maxExtractedFile = 256 << 20 // 256 MiB
)

type Options struct {
	CurrentVersion      string
	Commit              string
	SchemaVersion       int
	DataDir             string
	ExecPath            string
	ConfigPath          string
	IsTrayChild         bool
	Channel             string
	MirrorURL           string
	ManifestURLOverride string
	PublicKey           ed25519.PublicKey
	HTTPClient          *http.Client
	EnvironmentOverride *Environment
	TrayPID             int
	HealthURL           string
	OpenPanel           bool
	GitHubToken         string
	GitHubAPIBase       string
}

type CheckResult struct {
	signedManifest    `json:"-"`
	source            updateSource
	Manifest          Manifest `json:"manifest"`
	AssetKey          string   `json:"asset_key"`
	Asset             Asset    `json:"asset"`
	UpdateAvailable   bool     `json:"update_available"`
	SchemaCompatible  bool     `json:"schema_compatible"`
	SignatureVerified bool     `json:"signature_verified"`
	ManifestURL       string   `json:"manifest_url"`
	CheckedAt         string   `json:"checked_at"`
}

type StagedUpdate struct {
	signedManifest
	Source           updateSource `json:"source"`
	Manifest         Manifest     `json:"-"`
	AssetKey         string       `json:"asset_key"`
	AssetPath        string       `json:"asset_path"`
	InstallKind      InstallKind  `json:"install_kind"`
	SchemaCompatible bool         `json:"-"`
	StagedAt         string       `json:"staged_at"`
}

type signedManifest struct {
	Document  []byte `json:"manifest_document"`
	Signature string `json:"manifest_signature"`
}

type updateSource struct {
	Channel     string `json:"channel"`
	Mirror      string `json:"mirror,omitempty"`
	ManifestURL string `json:"manifest_url,omitempty"`
}

func sourceFor(opts Options) updateSource {
	channel := ChannelStable
	if strings.TrimSpace(opts.Channel) == ChannelBeta {
		channel = ChannelBeta
	}
	return updateSource{Channel: channel, Mirror: opts.MirrorURL, ManifestURL: resolveManifestOverride(opts)}
}

func (s signedManifest) verify(pub ed25519.PublicKey) (Manifest, error) {
	if err := VerifyManifestSignature(s.Document, s.Signature, pub); err != nil {
		return Manifest{}, err
	}
	return ParseManifest(s.Document)
}

// ValidateMirrorURL checks that mirrorPrefix is either empty or a clean https:// URL.
func ValidateMirrorURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if len(raw) > 512 {
		return "", errors.New("更新镜像地址过长")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", errors.New("更新镜像地址必须是无凭据和查询参数的完整 HTTPS 地址")
	}
	if u.Scheme != "https" {
		return "", errors.New("更新镜像地址必须使用 HTTPS")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// ApplyMirror rewrites targetURL through mirrorPrefix if configured.
func ApplyMirror(targetURL, mirrorPrefix string) (string, error) {
	prefix, err := ValidateMirrorURL(mirrorPrefix)
	if err != nil {
		return "", err
	}
	if prefix == "" {
		return targetURL, nil
	}
	return prefix + "/" + strings.TrimLeft(targetURL, "/"), nil
}

// ResolveManifestURL returns the manifest URL for the channel and optional mirror.
func ResolveManifestURL(channel, mirrorPrefix, override string) (string, error) {
	if strings.TrimSpace(override) != "" {
		return validateDownloadURL(strings.TrimSpace(override), "")
	}
	base := StableManifestURL
	if strings.TrimSpace(channel) == ChannelBeta {
		base = BetaManifestURL
	}
	resolved, err := ApplyMirror(base, mirrorPrefix)
	if err != nil {
		return "", err
	}
	return validateDownloadURL(resolved, mirrorPrefix)
}

func validateDownloadURL(raw, mirrorPrefix string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil {
		return "", fmt.Errorf("无效下载地址: %q", raw)
	}
	if u.Scheme == "https" {
		return u.String(), nil
	}
	if u.Scheme == "http" && isLoopbackHost(u.Hostname()) {
		return u.String(), nil
	}
	_ = mirrorPrefix
	return "", fmt.Errorf("更新地址必须使用 HTTPS: %q", raw)
}

func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.IsLoopback()
	}
	return false
}

func effectiveHTTPClient(custom *http.Client) *http.Client {
	if custom != nil {
		return custom
	}
	transport := &http.Transport{
		Proxy:                  http.ProxyFromEnvironment,
		MaxResponseHeaderBytes: 64 << 10,
	}
	return &http.Client{
		Timeout:   5 * time.Minute,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 8 {
				return errors.New("更新下载重定向次数过多")
			}
			if req.URL.Scheme != "https" && !(req.URL.Scheme == "http" && isLoopbackHost(req.URL.Hostname())) {
				return errors.New("拒绝重定向到非 HTTPS 地址")
			}
			if len(via) > 0 && !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
				req.Header.Del("Authorization")
				req.Header.Del("Accept")
			}
			return nil
		},
	}
}

func resolvePublicKey(opts Options) (ed25519.PublicKey, error) {
	if len(opts.PublicKey) > 0 {
		if len(opts.PublicKey) != ed25519.PublicKeySize {
			return nil, errors.New("无效的 Ed25519 公钥")
		}
		return opts.PublicKey, nil
	}
	if DefaultPublicKeyHex != "" {
		return ParsePublicKeyHex(DefaultPublicKeyHex)
	}
	if raw := strings.TrimSpace(os.Getenv("BOTORA_UPDATE_PUBLIC_KEY")); raw != "" {
		return ParsePublicKeyHex(raw)
	}
	return nil, errors.New("未配置更新签名验证公钥")
}

func resolveManifestOverride(opts Options) string {
	if strings.TrimSpace(opts.ManifestURLOverride) != "" {
		return strings.TrimSpace(opts.ManifestURLOverride)
	}
	return strings.TrimSpace(os.Getenv("BOTORA_UPDATE_MANIFEST_URL"))
}

func resolveGitHubToken(opts Options) string {
	if strings.TrimSpace(opts.GitHubToken) != "" {
		return strings.TrimSpace(opts.GitHubToken)
	}
	return strings.TrimSpace(os.Getenv("BOTORA_UPDATE_GITHUB_TOKEN"))
}

func resolveGitHubAPIBase(opts Options) string {
	if base := strings.TrimSpace(opts.GitHubAPIBase); base != "" {
		return strings.TrimRight(base, "/")
	}
	if base := strings.TrimSpace(os.Getenv("BOTORA_UPDATE_GITHUB_API_BASE")); base != "" {
		return strings.TrimRight(base, "/")
	}
	return "https://api.github.com"
}

type githubReleaseAsset struct {
	Name string `json:"name"`
	URL  string `json:"url"`
}

type githubRelease struct {
	TagName    string               `json:"tag_name"`
	Draft      bool                 `json:"draft"`
	Prerelease bool                 `json:"prerelease"`
	Assets     []githubReleaseAsset `json:"assets"`
}

func findReleaseAssetURL(rel githubRelease, name string) (string, bool) {
	for _, a := range rel.Assets {
		if a.Name == name && a.URL != "" {
			return a.URL, true
		}
	}
	return "", false
}

func fetchGitHubJSON(ctx context.Context, client *http.Client, rawURL, token string, dst any) (int, error) {
	if _, err := validateDownloadURL(rawURL, ""); err != nil {
		return 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", "Botora-Updater/1.0")
	req.Header.Set("Accept", "application/vnd.github+json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxManifestBytes))
	if err != nil {
		return resp.StatusCode, err
	}
	return resp.StatusCode, json.Unmarshal(body, dst)
}

func fetchGitHubReleaseForChannel(ctx context.Context, client *http.Client, apiBase, repo, channel, token string) (githubRelease, error) {
	if channel == ChannelBeta {
		var rel githubRelease
		status, err := fetchGitHubJSON(ctx, client, fmt.Sprintf("%s/repos/%s/releases/tags/channel-beta", apiBase, repo), token, &rel)
		if err == nil {
			return rel, nil
		}
		if status != http.StatusNotFound {
			return githubRelease{}, err
		}
		var list []githubRelease
		if _, err := fetchGitHubJSON(ctx, client, fmt.Sprintf("%s/repos/%s/releases?per_page=10", apiBase, repo), token, &list); err != nil {
			return githubRelease{}, err
		}
		for _, item := range list {
			if !item.Draft {
				return item, nil
			}
		}
		return githubRelease{}, errors.New("未找到可用的预发布版本")
	}
	var rel githubRelease
	if _, err := fetchGitHubJSON(ctx, client, fmt.Sprintf("%s/repos/%s/releases/latest", apiBase, repo), token, &rel); err != nil {
		return githubRelease{}, err
	}
	return rel, nil
}

func isGitHubAPIURL(rawURL, apiBase string) bool {
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	b, err := url.Parse(apiBase)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Host, b.Host)
}

// Check queries the release manifest, verifies its signature (when configured),
// and determines compatibility with the running version and database schema.
func Check(ctx context.Context, opts Options) (CheckResult, error) {
	env := detectFromOptions(opts)
	source := sourceFor(opts)
	pubKey, err := resolvePublicKey(opts)
	if err != nil {
		return CheckResult{}, err
	}
	channel, override := source.Channel, source.ManifestURL
	token := resolveGitHubToken(opts)
	apiBase := resolveGitHubAPIBase(opts)
	client := effectiveHTTPClient(opts.HTTPClient)

	var (
		manifestURL   string
		manifestBytes []byte
		sigBytes      []byte
		privateRel    *githubRelease
	)

	if override == "" && token != "" {
		rel, relErr := fetchGitHubReleaseForChannel(ctx, client, apiBase, DefaultRepo, channel, token)
		if relErr != nil {
			return CheckResult{}, fmt.Errorf("检查私有仓库更新失败: %w", relErr)
		}
		privateRel = &rel
		mAssetURL, ok := findReleaseAssetURL(rel, "manifest.json")
		if !ok {
			return CheckResult{}, errors.New("私有仓库 Release 中缺少 manifest.json")
		}
		manifestURL = mAssetURL
		manifestBytes, err = fetchSmallAuth(ctx, client, mAssetURL, maxManifestBytes, token, apiBase)
		if err != nil {
			return CheckResult{}, fmt.Errorf("检查更新失败: %w", err)
		}
		sAssetURL, ok := findReleaseAssetURL(rel, "manifest.json.sig")
		if !ok {
			return CheckResult{}, errors.New("私有仓库 Release 中缺少 manifest.json.sig")
		}
		sigBytes, err = fetchSmallAuth(ctx, client, sAssetURL, maxSigBytes, token, apiBase)
	} else {
		manifestURL, err = ResolveManifestURL(channel, opts.MirrorURL, override)
		if err != nil {
			return CheckResult{}, err
		}
		manifestBytes, err = fetchSmall(ctx, client, manifestURL, maxManifestBytes)
		if err != nil {
			return CheckResult{}, fmt.Errorf("检查更新失败: %w", err)
		}
		sigBytes, err = fetchSmall(ctx, client, manifestURL+".sig", maxSigBytes)
	}
	if err != nil {
		return CheckResult{}, fmt.Errorf("无法获取更新清单签名: %w", err)
	}
	signed := signedManifest{Document: manifestBytes, Signature: strings.TrimSpace(string(sigBytes))}
	manifest, err := signed.verify(pubKey)
	if err != nil {
		return CheckResult{}, err
	}
	if manifest.Channel != channel {
		return CheckResult{}, errors.New("更新清单渠道与当前设置不匹配")
	}
	key, asset, ok := SelectAsset(manifest, runtime.GOOS, runtime.GOARCH, env.Kind)
	if !ok {
		return CheckResult{}, fmt.Errorf("更新清单未包含当前平台产物 (%s/%s)", runtime.GOOS, runtime.GOARCH)
	}
	if privateRel != nil {
		if assetAPIURL, found := findReleaseAssetURL(*privateRel, asset.Name); found {
			asset.URL = assetAPIURL
		} else {
			tagName := "v" + strings.TrimPrefix(manifest.Version, "v")
			var targetRel githubRelease
			if _, err := fetchGitHubJSON(ctx, client, fmt.Sprintf("%s/repos/%s/releases/tags/%s", apiBase, DefaultRepo, tagName), token, &targetRel); err == nil {
				if assetAPIURL, found := findReleaseAssetURL(targetRel, asset.Name); found {
					asset.URL = assetAPIURL
				}
			}
		}
	} else if opts.MirrorURL != "" && override == "" {
		mirrored, err := ApplyMirror(asset.URL, opts.MirrorURL)
		if err != nil {
			return CheckResult{}, err
		}
		asset.URL = mirrored
	}
	if _, err := validateDownloadURL(asset.URL, opts.MirrorURL); err != nil {
		return CheckResult{}, err
	}
	cmp, err := CompareVersions(manifest.Version, opts.CurrentVersion)
	if err != nil {
		return CheckResult{}, err
	}
	schemaOK := opts.SchemaVersion == 0 || manifest.SchemaVersion == opts.SchemaVersion
	return CheckResult{
		signedManifest:    signed,
		source:            source,
		Manifest:          manifest,
		AssetKey:          key,
		Asset:             asset,
		UpdateAvailable:   cmp > 0,
		SchemaCompatible:  schemaOK,
		SignatureVerified: true,
		ManifestURL:       manifestURL,
		CheckedAt:         time.Now().UTC().Format(time.RFC3339),
	}, nil
}

func detectFromOptions(opts Options) Environment {
	if opts.EnvironmentOverride != nil {
		return *opts.EnvironmentOverride
	}
	return DetectEnvironment(opts.ExecPath, opts.CurrentVersion, opts.IsTrayChild)
}

func fetchSmall(ctx context.Context, client *http.Client, rawURL string, limit int64) ([]byte, error) {
	return fetchSmallAuth(ctx, client, rawURL, limit, "", "")
}

func fetchSmallAuth(ctx context.Context, client *http.Client, rawURL string, limit int64, token, apiBase string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Botora-Updater/1.0")
	if token != "" && apiBase != "" && isGitHubAPIURL(rawURL, apiBase) {
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept", "application/octet-stream")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("响应大小超过安全限制")
	}
	return data, nil
}

// StagingRoot returns <data_dir>/updates.
func StagingRoot(dataDir string) string {
	return filepath.Join(dataDir, "updates")
}

// StagedMetadataPath returns the persisted staged update descriptor path.
func StagedMetadataPath(dataDir string) string {
	return filepath.Join(StagingRoot(dataDir), "staged.json")
}

// LoadStaged loads any staged update metadata if present and still valid on disk.
func LoadStaged(dataDir string, opts Options) (*StagedUpdate, error) {
	metaPath := StagedMetadataPath(dataDir)
	data, err := os.ReadFile(metaPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var staged StagedUpdate
	if err := json.Unmarshal(data, &staged); err != nil {
		return nil, err
	}
	pubKey, err := resolvePublicKey(opts)
	if err != nil {
		return nil, err
	}
	staged.Manifest, err = staged.signedManifest.verify(pubKey)
	if err != nil {
		return nil, err
	}
	staged.SchemaCompatible = opts.SchemaVersion == 0 || staged.Manifest.SchemaVersion == opts.SchemaVersion
	if opts.CurrentVersion != "" && staged.Source != sourceFor(opts) {
		return nil, nil
	}
	return &staged, nil
}

// Download fetches the release asset, verifies disk space, size, and SHA-256,
// and saves the signed manifest alongside the verified archive.
func Download(ctx context.Context, opts Options, check CheckResult, onProgress func(percent int, downloaded, total int64)) (StagedUpdate, error) {
	staged, err := downloadAsset(ctx, opts, check, onProgress)
	if err != nil {
		return StagedUpdate{}, err
	}
	if err := saveStaged(opts.DataDir, staged); err != nil {
		return StagedUpdate{}, err
	}
	return staged, nil
}

func downloadAsset(ctx context.Context, opts Options, check CheckResult, onProgress func(percent int, downloaded, total int64)) (StagedUpdate, error) {
	if opts.DataDir == "" {
		return StagedUpdate{}, errors.New("缺少 data_dir，无法暂存更新")
	}
	pubKey, err := resolvePublicKey(opts)
	if err != nil {
		return StagedUpdate{}, err
	}
	manifest, err := check.signedManifest.verify(pubKey)
	if err != nil {
		return StagedUpdate{}, err
	}
	source := sourceFor(opts)
	if check.source != source || manifest.Channel != source.Channel {
		return StagedUpdate{}, errors.New("更新来源已改变，请重新检查更新")
	}
	env := detectFromOptions(opts)
	key, asset, found := SelectAsset(manifest, runtime.GOOS, runtime.GOARCH, env.Kind)
	if !found || key != check.AssetKey {
		return StagedUpdate{}, errors.New("更新清单未包含当前安装形态的产物")
	}
	if opts.SchemaVersion != 0 && manifest.SchemaVersion != opts.SchemaVersion {
		return StagedUpdate{}, ErrSchemaMismatch
	}
	if _, err := validateDownloadURL(check.Asset.URL, opts.MirrorURL); err != nil {
		return StagedUpdate{}, err
	}
	updatesDir, err := filepath.Abs(StagingRoot(opts.DataDir))
	if err != nil {
		return StagedUpdate{}, err
	}
	if err := os.MkdirAll(updatesDir, 0700); err != nil {
		return StagedUpdate{}, err
	}
	requiredFree := uint64(asset.Size)*3 + (32 << 20)
	if free, err := FreeDiskBytes(updatesDir); err == nil && free < requiredFree {
		return StagedUpdate{}, fmt.Errorf("磁盘可用空间不足（需要至少 %d MiB，当前剩余 %d MiB）", requiredFree>>20, free>>20)
	}
	if env.CanSelfUpdate {
		if free, err := FreeDiskBytes(env.ExecDir); err == nil && free < uint64(asset.Size)*2 {
			return StagedUpdate{}, fmt.Errorf("程序所在磁盘可用空间不足（需要至少 %d MiB）", (uint64(asset.Size)*2)>>20)
		}
	}

	versionDir := filepath.Join(updatesDir, "staging", sanitizeVersionDir(manifest.Version))
	if err := os.RemoveAll(versionDir); err != nil {
		return StagedUpdate{}, err
	}
	if err := os.MkdirAll(versionDir, 0700); err != nil {
		return StagedUpdate{}, err
	}
	assetName := asset.Name
	partPath := filepath.Join(versionDir, assetName+".part")
	finalAssetPath := filepath.Join(versionDir, assetName)

	client := effectiveHTTPClient(opts.HTTPClient)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, check.Asset.URL, nil)
	if err != nil {
		return StagedUpdate{}, err
	}
	req.Header.Set("User-Agent", "Botora-Updater/1.0")
	token := resolveGitHubToken(opts)
	apiBase := resolveGitHubAPIBase(opts)
	if token != "" && isGitHubAPIURL(check.Asset.URL, apiBase) {
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Accept", "application/octet-stream")
	}
	resp, err := client.Do(req)
	if err != nil {
		return StagedUpdate{}, fmt.Errorf("下载更新包失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return StagedUpdate{}, fmt.Errorf("下载更新包返回 HTTP %d", resp.StatusCode)
	}

	out, err := os.OpenFile(partPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0600)
	if err != nil {
		return StagedUpdate{}, err
	}
	hasher := sha256.New()
	var written int64
	buf := make([]byte, 64<<10)
	lastPct := -1
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			written += int64(n)
			if written > asset.Size {
				_ = out.Close()
				_ = os.Remove(partPath)
				return StagedUpdate{}, errors.New("下载内容大小超过清单声明")
			}
			if _, err := out.Write(buf[:n]); err != nil {
				_ = out.Close()
				_ = os.Remove(partPath)
				return StagedUpdate{}, err
			}
			_, _ = hasher.Write(buf[:n])
			if onProgress != nil {
				pct := int((written * 100) / asset.Size)
				if pct > 100 {
					pct = 100
				}
				if pct != lastPct {
					lastPct = pct
					onProgress(pct, written, asset.Size)
				}
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			_ = out.Close()
			_ = os.Remove(partPath)
			return StagedUpdate{}, fmt.Errorf("读取更新包中断: %w", readErr)
		}
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return StagedUpdate{}, err
	}
	if err := out.Close(); err != nil {
		return StagedUpdate{}, err
	}
	if written != asset.Size {
		_ = os.Remove(partPath)
		return StagedUpdate{}, fmt.Errorf("更新包大小不匹配（期望 %d 字节，实际 %d 字节）", asset.Size, written)
	}
	actualSHA := hex.EncodeToString(hasher.Sum(nil))
	if !strings.EqualFold(actualSHA, asset.SHA256) {
		_ = os.Remove(partPath)
		return StagedUpdate{}, errors.New("更新包 SHA-256 校验失败，已丢弃文件")
	}
	if err := os.Rename(partPath, finalAssetPath); err != nil {
		return StagedUpdate{}, err
	}

	staged := StagedUpdate{
		signedManifest:   check.signedManifest,
		Source:           source,
		Manifest:         manifest,
		AssetKey:         key,
		AssetPath:        finalAssetPath,
		InstallKind:      env.Kind,
		SchemaCompatible: true,
		StagedAt:         time.Now().UTC().Format(time.RFC3339),
	}

	return staged, nil
}

func saveStaged(dataDir string, staged StagedUpdate) error {
	metaBytes, err := json.MarshalIndent(staged, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(StagedMetadataPath(dataDir), metaBytes, 0600)
}

type updateFiles struct {
	InstallerPath string
	BinaryPath    string
	TrayPath      string
	ChecksumsPath string
}

func extractZipTargets(zipPath, destDir string, staged *updateFiles) error {
	if err := os.MkdirAll(destDir, 0700); err != nil {
		return err
	}
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("打开 ZIP 更新包失败: %w", err)
	}
	defer r.Close()
	mainName := "botora"
	if runtime.GOOS == "windows" {
		mainName = "botora.exe"
	}
	for _, f := range r.File {
		if f.FileInfo().IsDir() || f.Mode()&os.ModeSymlink != 0 {
			continue
		}
		clean := path.Clean(strings.ReplaceAll(f.Name, "\\", "/"))
		if clean == "." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
			continue
		}
		base := path.Base(clean)
		var outTarget *string
		var mode os.FileMode = 0755
		switch base {
		case mainName:
			outTarget = &staged.BinaryPath
		case "botora-tray.exe":
			if runtime.GOOS == "windows" {
				outTarget = &staged.TrayPath
			}
		case "SHA256SUMS":
			outTarget = &staged.ChecksumsPath
			mode = 0644
		}
		if outTarget == nil {
			continue
		}
		if f.UncompressedSize64 > maxExtractedFile {
			return errors.New("ZIP 内文件超出大小限制")
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		dst := filepath.Join(destDir, base)
		err = writeLimitedFile(dst, rc, maxExtractedFile, mode)
		_ = rc.Close()
		if err != nil {
			return err
		}
		*outTarget = dst
	}
	return nil
}

func extractTarGzTargets(archivePath, destDir string, staged *updateFiles) error {
	if err := os.MkdirAll(destDir, 0700); err != nil {
		return err
	}
	f, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("读取 tar.gz 更新包失败: %w", err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	mainName := "botora"
	if runtime.GOOS == "windows" {
		mainName = "botora.exe"
	}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("读取 tar.gz 归档项失败: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		clean := path.Clean(strings.ReplaceAll(hdr.Name, "\\", "/"))
		if clean == "." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
			continue
		}
		base := path.Base(clean)
		var outTarget *string
		var mode os.FileMode = 0755
		switch base {
		case mainName:
			outTarget = &staged.BinaryPath
		case "SHA256SUMS":
			outTarget = &staged.ChecksumsPath
			mode = 0644
		}
		if outTarget == nil {
			continue
		}
		if hdr.Size < 0 || hdr.Size > maxExtractedFile {
			return errors.New("归档内文件超出大小限制")
		}
		dst := filepath.Join(destDir, base)
		if err := writeLimitedFile(dst, tr, maxExtractedFile, mode); err != nil {
			return err
		}
		*outTarget = dst
	}
	return nil
}

func writeLimitedFile(dst string, src io.Reader, limit int64, mode os.FileMode) error {
	tmp := dst + ".part"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	n, err := io.Copy(out, io.LimitReader(src, limit+1))
	if err == nil && n > limit {
		err = errors.New("解压文件超出最大安全大小")
	}
	if err == nil {
		err = out.Sync()
	}
	closeErr := out.Close()
	if err != nil || closeErr != nil {
		_ = os.Remove(tmp)
		return errors.Join(err, closeErr)
	}
	return os.Rename(tmp, dst)
}

func writeFileAtomic(dst string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
		return err
	}
	tmp := dst + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

func sanitizeVersionDir(v string) string {
	v = strings.TrimSpace(strings.TrimPrefix(v, "v"))
	var b strings.Builder
	for _, r := range v {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "unknown"
	}
	return b.String()
}
