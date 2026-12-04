package chatgptoauth

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strings"
	"time"
)

const jwtClockSkew = 60 * time.Second

type jwkKey struct {
	Kty string `json:"kty"`
	Use string `json:"use"`
	Alg string `json:"alg"`
	Kid string `json:"kid"`
	N   string `json:"n"`
	E   string `json:"e"`
}

type jwksDocument struct {
	Keys []jwkKey `json:"keys"`
}

type idTokenClaims struct {
	Iss   string          `json:"iss"`
	Sub   string          `json:"sub"`
	Aud   json.RawMessage `json:"aud"`
	Exp   int64           `json:"exp"`
	Nbf   *int64          `json:"nbf"`
	Iat   *int64          `json:"iat"`
	Nonce string          `json:"nonce"`
	Email string          `json:"email"`
	Name  string          `json:"name"`
	Sid   string          `json:"sid"`
}

type verifiedIdentity struct {
	Issuer  string
	Subject string
	Email   string
	Name    string
	Sid     string
}

func parseRSAPublicKey(k jwkKey) (*rsa.PublicKey, error) {
	if k.Kty != "RSA" {
		return nil, errors.New("unsupported JWK key type")
	}
	if k.Use != "" && k.Use != "sig" {
		return nil, errors.New("JWK key not valid for signature")
	}
	if k.Alg != "" && k.Alg != "RS256" {
		return nil, errors.New("unsupported JWK algorithm")
	}
	nb, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(k.N))
	if err != nil || len(nb) == 0 {
		return nil, errors.New("invalid RSA modulus")
	}
	eb, err := base64.RawURLEncoding.DecodeString(strings.TrimSpace(k.E))
	if err != nil || len(eb) == 0 {
		return nil, errors.New("invalid RSA exponent")
	}
	n := new(big.Int).SetBytes(nb)
	eBig := new(big.Int).SetBytes(eb)
	if !eBig.IsInt64() {
		return nil, errors.New("invalid RSA exponent size")
	}
	e := int(eBig.Int64())
	if e < 3 || n.BitLen() < 1024 {
		return nil, errors.New("weak RSA public key")
	}
	return &rsa.PublicKey{N: n, E: e}, nil
}

func parseIDTokenHeader(token string) (alg, kid string, signedInput []byte, signature []byte, payloadBytes []byte, err error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "", "", nil, nil, nil, errors.New("ID Token 格式无效")
	}
	headerBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", "", nil, nil, nil, errors.New("ID Token 头部解码失败")
	}
	var hdr struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if json.Unmarshal(headerBytes, &hdr) != nil {
		return "", "", nil, nil, nil, errors.New("ID Token 头部 JSON 无效")
	}
	if hdr.Alg != "RS256" {
		return "", "", nil, nil, nil, fmt.Errorf("不支持的 ID Token 签名算法: %s", hdr.Alg)
	}
	payloadBytes, err = base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", "", nil, nil, nil, errors.New("ID Token 载荷解码失败")
	}
	signature, err = base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(signature) == 0 {
		return "", "", nil, nil, nil, errors.New("ID Token 签名解码失败")
	}
	return hdr.Alg, strings.TrimSpace(hdr.Kid), []byte(parts[0] + "." + parts[1]), signature, payloadBytes, nil
}

func verifyIDTokenSignature(signedInput, signature []byte, kid string, keys map[string]*rsa.PublicKey, allKeys []*rsa.PublicKey) error {
	sum := sha256.Sum256(signedInput)
	if kid != "" {
		pub, ok := keys[kid]
		if !ok {
			return errUnknownJWKSKid
		}
		if rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], signature) != nil {
			return errors.New("ID Token 签名校验失败")
		}
		return nil
	}
	if len(allKeys) == 0 {
		return errUnknownJWKSKid
	}
	for _, pub := range allKeys {
		if rsa.VerifyPKCS1v15(pub, crypto.SHA256, sum[:], signature) == nil {
			return nil
		}
	}
	return errors.New("ID Token 签名校验失败")
}

func parseAudience(raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 {
		return nil, errors.New("缺少 aud 声明")
	}
	var single string
	if json.Unmarshal(raw, &single) == nil {
		if single == "" {
			return nil, errors.New("空 aud 声明")
		}
		return []string{single}, nil
	}
	var many []string
	if json.Unmarshal(raw, &many) == nil && len(many) > 0 {
		return many, nil
	}
	return nil, errors.New("无效的 aud 声明")
}

func validateIDTokenClaims(payloadBytes []byte, expectedIssuer, expectedClientID, expectedNonce string, checkNonce bool, now time.Time) (verifiedIdentity, error) {
	var claims idTokenClaims
	if json.Unmarshal(payloadBytes, &claims) != nil {
		return verifiedIdentity{}, errors.New("ID Token 载荷 JSON 无效")
	}
	if strings.TrimSuffix(claims.Iss, "/") != strings.TrimSuffix(expectedIssuer, "/") {
		return verifiedIdentity{}, fmt.Errorf("ID Token issuer 不匹配: %s", claims.Iss)
	}
	auds, err := parseAudience(claims.Aud)
	if err != nil || !slices.Contains(auds, expectedClientID) {
		return verifiedIdentity{}, errors.New("ID Token audience 与已注册 client_id 不匹配")
	}
	if claims.Exp <= 0 || now.After(time.Unix(claims.Exp, 0).Add(jwtClockSkew)) {
		return verifiedIdentity{}, errors.New("ID Token 已过期")
	}
	if claims.Nbf != nil && now.Add(jwtClockSkew).Before(time.Unix(*claims.Nbf, 0)) {
		return verifiedIdentity{}, errors.New("ID Token 尚未生效")
	}
	if claims.Iat != nil && now.Add(5*time.Minute).Before(time.Unix(*claims.Iat, 0)) {
		return verifiedIdentity{}, errors.New("ID Token 签发时间无效")
	}
	if checkNonce {
		if expectedNonce == "" || len(claims.Nonce) == 0 || subtle.ConstantTimeCompare([]byte(claims.Nonce), []byte(expectedNonce)) != 1 {
			return verifiedIdentity{}, errors.New("ID Token nonce 校验失败")
		}
	}
	sub := strings.TrimSpace(claims.Sub)
	if sub == "" {
		return verifiedIdentity{}, errors.New("ID Token 缺少 sub 身份标识")
	}
	return verifiedIdentity{
		Issuer:  claims.Iss,
		Subject: sub,
		Email:   strings.TrimSpace(claims.Email),
		Name:    strings.TrimSpace(claims.Name),
		Sid:     strings.TrimSpace(claims.Sid),
	}, nil
}

var errUnknownJWKSKid = errors.New("unknown JWKS kid")
