package chatgptoauth

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
)

// GenerateHostID creates a stable host identifier compliant with RFC 9278
// JWK thumbprint URI format ("urn:ietf:params:oauth:jwk-thumbprint:sha-256:...").
func GenerateHostID() (string, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", fmt.Errorf("生成 ChatGPT Host ID 密钥失败: %w", err)
	}
	const coordSize = 32 // P-256 scalar byte length
	xb := make([]byte, coordSize)
	yb := make([]byte, coordSize)
	key.PublicKey.X.FillBytes(xb)
	key.PublicKey.Y.FillBytes(yb)

	// RFC 7638 canonical JSON key ordering for EC public JWK: crv, kty, x, y.
	canonical, err := json.Marshal(struct {
		Crv string `json:"crv"`
		Kty string `json:"kty"`
		X   string `json:"x"`
		Y   string `json:"y"`
	}{
		Crv: "P-256",
		Kty: "EC",
		X:   base64.RawURLEncoding.EncodeToString(xb),
		Y:   base64.RawURLEncoding.EncodeToString(yb),
	})
	if err != nil {
		return "", fmt.Errorf("编码 Host JWK 失败: %w", err)
	}
	sum := sha256.Sum256(canonical)
	return "urn:ietf:params:oauth:jwk-thumbprint:sha-256:" + base64.RawURLEncoding.EncodeToString(sum[:]), nil
}

// ValidHostID checks whether hostID uses one of the documented OpenAI host URI formats.
func ValidHostID(hostID string) bool {
	s := strings.TrimSpace(hostID)
	return (strings.HasPrefix(s, "urn:ietf:params:oauth:jwk-thumbprint:sha-256:") && len(s) > len("urn:ietf:params:oauth:jwk-thumbprint:sha-256:")) ||
		(strings.HasPrefix(s, "urn:uuid:") && len(s) > len("urn:uuid:")) ||
		(strings.HasPrefix(s, "did:key:") && len(s) > len("did:key:"))
}
