// Package updater implements signed GitHub Release checking, verification, backup, and self-updating.
package updater

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

const (
	ChannelStable = "stable"
	ChannelBeta   = "beta"

	AssetKindInstaller = "installer"
	AssetKindArchive   = "archive"
	AssetKindBinary    = "binary"
)

// DefaultPublicKeyHex may be injected at release build time via -ldflags
// "-X botora/internal/updater.DefaultPublicKeyHex=<64-hex-chars>".
var DefaultPublicKeyHex = ""

type Asset struct {
	Name   string `json:"name"`
	URL    string `json:"url"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
	Kind   string `json:"kind"`
}

type Manifest struct {
	Version          string           `json:"version"`
	Channel          string           `json:"channel"`
	PublishedAt      string           `json:"published_at"`
	SchemaVersion    int              `json:"schema_version"`
	MinSchemaVersion int              `json:"min_schema_version,omitempty"`
	ReleaseNotes     string           `json:"release_notes,omitempty"`
	ReleaseURL       string           `json:"release_url,omitempty"`
	Assets           map[string]Asset `json:"assets"`
}

func (m Manifest) supportsChannel(channel string) bool {
	switch channel {
	case ChannelBeta:
		return m.Channel == ChannelStable || m.Channel == ChannelBeta
	case ChannelStable:
		return m.Channel == ChannelStable && DefaultChannel(m.Version) == ChannelStable
	default:
		return false
	}
}

// ParseManifest decodes and validates a release manifest JSON payload.
func ParseManifest(data []byte) (Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return Manifest{}, fmt.Errorf("解析更新清单失败: %w", err)
	}
	m.Version = strings.TrimSpace(m.Version)
	m.Channel = strings.TrimSpace(m.Channel)
	if _, err := ParseVersion(m.Version); err != nil {
		return Manifest{}, fmt.Errorf("更新清单版本号无效: %w", err)
	}
	if m.Channel == "" {
		m.Channel = ChannelStable
	}
	if m.Channel != ChannelStable && m.Channel != ChannelBeta {
		return Manifest{}, fmt.Errorf("更新清单渠道无效: %q", m.Channel)
	}
	if m.SchemaVersion <= 0 {
		return Manifest{}, errors.New("更新清单缺少有效的 schema_version")
	}
	if len(m.Assets) == 0 {
		return Manifest{}, errors.New("更新清单不包含可用下载产物")
	}
	for key, asset := range m.Assets {
		if !filepath.IsLocal(asset.Name) || strings.ContainsAny(asset.Name, `/\:`) || strings.TrimSpace(asset.URL) == "" {
			return Manifest{}, fmt.Errorf("产物 %q 的文件名或下载地址无效", key)
		}
		if asset.Kind != AssetKindInstaller && asset.Kind != AssetKindArchive && asset.Kind != AssetKindBinary {
			return Manifest{}, fmt.Errorf("产物 %q 的类型无效", key)
		}
		if asset.Size <= 0 || asset.Size > maxAssetBytes {
			return Manifest{}, fmt.Errorf("产物 %q 文件大小无效", key)
		}
		if !isValidSHA256Hex(asset.SHA256) {
			return Manifest{}, fmt.Errorf("产物 %q 缺少有效的 SHA-256 摘要", key)
		}
	}
	return m, nil
}

func isValidSHA256Hex(sum string) bool {
	if len(sum) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(sum)
	return err == nil
}

// ParsePublicKeyHex parses a 32-byte Ed25519 public key from hex.
func ParsePublicKeyHex(raw string) (ed25519.PublicKey, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	b, err := hex.DecodeString(raw)
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil, errors.New("更新公钥格式无效（需要 64 位十六进制 Ed25519 公钥）")
	}
	return ed25519.PublicKey(b), nil
}

// ParsePrivateKeyHex parses a 64-byte Ed25519 private key or 32-byte seed from hex.
func ParsePrivateKeyHex(raw string) (ed25519.PrivateKey, error) {
	raw = strings.TrimSpace(raw)
	b, err := hex.DecodeString(raw)
	if err != nil {
		return nil, errors.New("更新私钥十六进制格式无效")
	}
	switch len(b) {
	case ed25519.SeedSize:
		return ed25519.NewKeyFromSeed(b), nil
	case ed25519.PrivateKeySize:
		return ed25519.PrivateKey(b), nil
	default:
		return nil, errors.New("更新私钥长度无效（需要 32 字节种子或 64 字节 Ed25519 私钥）")
	}
}

// GenerateKeyPair generates a fresh Ed25519 keypair encoded as hex strings.
func GenerateKeyPair() (publicHex, privateHex string, err error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", "", err
	}
	return hex.EncodeToString(pub), hex.EncodeToString(priv), nil
}

// SignManifest signs raw manifest bytes using Ed25519 and returns base64-encoded signature.
func SignManifest(manifestBytes []byte, priv ed25519.PrivateKey) (string, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return "", errors.New("无效的 Ed25519 私钥")
	}
	sig := ed25519.Sign(priv, manifestBytes)
	return base64.StdEncoding.EncodeToString(sig), nil
}

// VerifyManifestSignature verifies base64-encoded Ed25519 signature over manifestBytes.
func VerifyManifestSignature(manifestBytes []byte, sigBase64 string, pub ed25519.PublicKey) error {
	if len(pub) != ed25519.PublicKeySize {
		return errors.New("缺少有效的 Ed25519 公钥")
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(sigBase64))
	if err != nil || len(sig) != ed25519.SignatureSize {
		return errors.New("更新清单签名格式无效")
	}
	if !ed25519.Verify(pub, manifestBytes, sig) {
		return errors.New("更新清单签名校验未通过，已拒绝此更新")
	}
	return nil
}

// SelectAsset picks the matching download asset for the current OS, architecture, and install kind.
func SelectAsset(m Manifest, goos, goarch string, kind InstallKind) (string, Asset, bool) {
	platform := goos + "-" + goarch
	var candidates []string
	switch kind {
	case KindWindowsInstaller:
		candidates = []string{platform + "-installer"}
	case KindMacOSApp:
		candidates = []string{"darwin-universal-installer"}
	case KindWindowsPortable:
		candidates = []string{platform + "-archive", platform + "-binary"}
	case KindLinuxWritable, KindLinuxReadOnly:
		candidates = []string{platform + "-archive", platform + "-binary"}
	default:
		candidates = []string{platform + "-archive", platform + "-installer", platform + "-binary"}
	}
	for _, key := range candidates {
		if asset, ok := m.Assets[key]; ok {
			return key, asset, true
		}
	}
	return "", Asset{}, false
}
