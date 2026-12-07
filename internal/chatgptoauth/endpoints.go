package chatgptoauth

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"botora/internal/provider"
)

const (
	oauthHTTPTimeout      = 20 * time.Second
	discoveryDefaultTTL   = time.Hour
	jwksDefaultTTL        = time.Hour
	maxOAuthResponseBytes = 2 << 20
)

type discoveryDoc struct {
	Issuer                           string   `json:"issuer"`
	AuthorizationEndpoint            string   `json:"authorization_endpoint"`
	TokenEndpoint                    string   `json:"token_endpoint"`
	RevocationEndpoint               string   `json:"revocation_endpoint"`
	JWKSUri                          string   `json:"jwks_uri"`
	IDTokenSigningAlgValuesSupported []string `json:"id_token_signing_alg_values_supported"`
}

func (m *Manager) discover(ctx context.Context) (discoveryDoc, error) {
	now := m.cfg.Clock()
	m.discoveryMu.Lock()
	if m.discoveryCache != nil && now.Before(m.discoveryUntil) {
		doc := *m.discoveryCache
		m.discoveryMu.Unlock()
		return doc, nil
	}
	m.discoveryMu.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.cfg.DiscoveryURL, nil)
	if err != nil {
		if errors.Is(err, context.Canceled) || (ctx != nil && errors.Is(ctx.Err(), context.Canceled)) {
			return discoveryDoc{}, context.Canceled
		}
		return discoveryDoc{}, &Error{
			Code:    "oidc_discovery_request",
			Message: "无法构建 OpenAI OIDC 配置请求",
			Err:     fmt.Errorf("%w: %w", provider.ErrInvalidRequest, err),
		}
	}
	req.Header.Set("Accept", "application/json")
	res, err := m.client.Do(req)
	if err != nil {
		return discoveryDoc{}, wrapOAuthTransportError(ctx, err, provider.StageSendRequest,
			"oidc_discovery_network", "oidc_discovery_timeout",
			"无法连接 OpenAI OIDC 认证服务", "连接 OpenAI OIDC 认证服务超时",
			provider.ErrConnection)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return discoveryDoc{}, &Error{
			Code:    "oidc_discovery_http",
			Message: fmt.Sprintf("获取 OpenAI OIDC 配置失败（HTTP %d）", res.StatusCode),
			Err:     oauthHTTPError(res, ""),
		}
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxOAuthResponseBytes))
	if err != nil {
		return discoveryDoc{}, wrapOAuthTransportError(ctx, err, provider.StageReadResponse,
			"oidc_discovery_read", "oidc_discovery_timeout",
			"读取 OpenAI OIDC 配置响应失败", "读取 OpenAI OIDC 配置超时",
			provider.ErrReadResponse)
	}
	var doc discoveryDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return discoveryDoc{}, wrapOAuthInvalidResponse("oidc_discovery_invalid", "OpenAI OIDC 配置响应格式无效")
	}
	if strings.TrimSuffix(doc.Issuer, "/") != strings.TrimSuffix(m.cfg.Issuer, "/") {
		return discoveryDoc{}, wrapOAuthInvalidResponse("oidc_discovery_invalid", fmt.Sprintf("OIDC issuer 不匹配: %s", doc.Issuer))
	}
	if doc.AuthorizationEndpoint == "" || doc.TokenEndpoint == "" || doc.JWKSUri == "" {
		return discoveryDoc{}, wrapOAuthInvalidResponse("oidc_discovery_invalid", "OIDC 配置缺少关键端点")
	}
	if len(doc.IDTokenSigningAlgValuesSupported) > 0 && !slices.Contains(doc.IDTokenSigningAlgValuesSupported, "RS256") {
		return discoveryDoc{}, wrapOAuthInvalidResponse("oidc_discovery_invalid", "OIDC 配置不支持 RS256 签名算法")
	}

	ttl := parseCacheTTL(res.Header.Get("Cache-Control"), discoveryDefaultTTL)
	m.discoveryMu.Lock()
	m.discoveryCache = &doc
	m.discoveryUntil = m.cfg.Clock().Add(ttl)
	m.discoveryMu.Unlock()
	return doc, nil
}

func (m *Manager) loadJWKS(ctx context.Context, jwksURL string, force bool) (map[string]*rsa.PublicKey, []*rsa.PublicKey, error) {
	now := m.cfg.Clock()
	if !force {
		m.jwksMu.Lock()
		if len(m.jwksAll) > 0 && now.Before(m.jwksUntil) {
			byKid, all := m.jwksByKid, m.jwksAll
			m.jwksMu.Unlock()
			return byKid, all, nil
		}
		m.jwksMu.Unlock()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, jwksURL, nil)
	if err != nil {
		if errors.Is(err, context.Canceled) || (ctx != nil && errors.Is(ctx.Err(), context.Canceled)) {
			return nil, nil, context.Canceled
		}
		return nil, nil, &Error{
			Code:    "jwks_request",
			Message: "无法构建 OpenAI JWKS 请求",
			Err:     fmt.Errorf("%w: %w", provider.ErrInvalidRequest, err),
		}
	}
	req.Header.Set("Accept", "application/json")
	res, err := m.client.Do(req)
	if err != nil {
		return nil, nil, wrapOAuthTransportError(ctx, err, provider.StageSendRequest,
			"jwks_network", "jwks_timeout",
			"无法连接 OpenAI JWKS 公钥服务", "连接 OpenAI JWKS 公钥服务超时",
			provider.ErrConnection)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, nil, &Error{
			Code:    "jwks_http",
			Message: fmt.Sprintf("获取 OpenAI JWKS 公钥失败（HTTP %d）", res.StatusCode),
			Err:     oauthHTTPError(res, ""),
		}
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxOAuthResponseBytes))
	if err != nil {
		return nil, nil, wrapOAuthTransportError(ctx, err, provider.StageReadResponse,
			"jwks_read", "jwks_timeout",
			"读取 OpenAI JWKS 公钥响应失败", "读取 OpenAI JWKS 公钥超时",
			provider.ErrReadResponse)
	}
	var doc jwksDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, nil, wrapOAuthInvalidResponse("jwks_invalid", "OpenAI JWKS 格式无效")
	}
	byKid := make(map[string]*rsa.PublicKey, len(doc.Keys))
	all := make([]*rsa.PublicKey, 0, len(doc.Keys))
	for _, k := range doc.Keys {
		pub, err := parseRSAPublicKey(k)
		if err != nil {
			continue
		}
		all = append(all, pub)
		if kid := strings.TrimSpace(k.Kid); kid != "" {
			byKid[kid] = pub
		}
	}
	if len(all) == 0 {
		return nil, nil, wrapOAuthInvalidResponse("jwks_invalid", "OpenAI JWKS 中没有可用的 RSA 签名公钥")
	}
	ttl := parseCacheTTL(res.Header.Get("Cache-Control"), jwksDefaultTTL)
	m.jwksMu.Lock()
	m.jwksByKid = byKid
	m.jwksAll = all
	m.jwksUntil = m.cfg.Clock().Add(ttl)
	m.jwksMu.Unlock()
	return byKid, all, nil
}

func (m *Manager) verifyIDToken(ctx context.Context, doc discoveryDoc, rawToken, expectedClientID, expectedNonce string, checkNonce bool) (verifiedIdentity, error) {
	_, kid, signedInput, sig, payloadBytes, err := parseIDTokenHeader(rawToken)
	if err != nil {
		return verifiedIdentity{}, wrapIDTokenError(err)
	}
	byKid, allKeys, err := m.loadJWKS(ctx, doc.JWKSUri, false)
	if err != nil {
		return verifiedIdentity{}, err
	}
	err = verifyIDTokenSignature(signedInput, sig, kid, byKid, allKeys)
	if errors.Is(err, errUnknownJWKSKid) {
		byKid, allKeys, err = m.loadJWKS(ctx, doc.JWKSUri, true)
		if err != nil {
			return verifiedIdentity{}, err
		}
		err = verifyIDTokenSignature(signedInput, sig, kid, byKid, allKeys)
	}
	if err != nil {
		return verifiedIdentity{}, wrapIDTokenError(err)
	}
	id, err := validateIDTokenClaims(payloadBytes, doc.Issuer, expectedClientID, expectedNonce, checkNonce, m.cfg.Clock())
	if err != nil {
		return verifiedIdentity{}, wrapIDTokenError(err)
	}
	return id, nil
}

type tokenEndpointResponse struct {
	AccessToken       string `json:"access_token"`
	RefreshToken      string `json:"refresh_token"`
	IDToken           string `json:"id_token"`
	TokenType         string `json:"token_type"`
	ExpiresIn         int64  `json:"expires_in"`
	Scope             string `json:"scope"`
	EarliestRefreshAt any    `json:"earliest_refresh_at"`
}

func (m *Manager) exchangeAuthorizationCode(ctx context.Context, tokenURL, clientID, code, verifier, redirectURI string) (tokenEndpointResponse, string, error) {
	form := url.Values{}
	form.Set("grant_type", "authorization_code")
	form.Set("client_id", clientID)
	form.Set("code", code)
	form.Set("code_verifier", verifier)
	form.Set("redirect_uri", redirectURI)
	form.Set("resource", DefaultResource)
	return m.postTokenForm(ctx, tokenURL, form)
}

func (m *Manager) exchangeRefreshToken(ctx context.Context, tokenURL, clientID, refreshToken string) (tokenEndpointResponse, string, error) {
	form := url.Values{}
	form.Set("grant_type", "refresh_token")
	form.Set("client_id", clientID)
	form.Set("refresh_token", refreshToken)
	form.Set("resource", DefaultResource)
	return m.postTokenForm(ctx, tokenURL, form)
}

func (m *Manager) postTokenForm(ctx context.Context, tokenURL string, form url.Values) (tokenEndpointResponse, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		if errors.Is(err, context.Canceled) || (ctx != nil && errors.Is(ctx.Err(), context.Canceled)) {
			return tokenEndpointResponse{}, "canceled", context.Canceled
		}
		return tokenEndpointResponse{}, "invalid_request", &Error{
			Code:    "token_request",
			Message: "无法构建 OpenAI 令牌请求",
			Err:     fmt.Errorf("%w: %w", provider.ErrInvalidRequest, err),
		}
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	res, err := m.client.Do(req)
	if err != nil {
		code, wrapped := wrapPostTokenTransportError(ctx, err, provider.StageSendRequest,
			"token_network", "network_error",
			"无法连接 OpenAI 令牌接口", "连接 OpenAI 令牌接口超时",
			provider.ErrConnection)
		return tokenEndpointResponse{}, code, wrapped
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxOAuthResponseBytes))
	if err != nil {
		code, wrapped := wrapPostTokenTransportError(ctx, err, provider.StageReadResponse,
			"token_read", "read_error",
			"读取 OpenAI 令牌响应失败", "读取 OpenAI 令牌响应超时",
			provider.ErrReadResponse)
		return tokenEndpointResponse{}, code, wrapped
	}
	if res.StatusCode != http.StatusOK {
		var errBody struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(raw, &errBody)
		code := strings.TrimSpace(errBody.Error)
		if code == "" {
			code = fmt.Sprintf("http_%d", res.StatusCode)
		}
		return tokenEndpointResponse{}, code, &Error{
			Code:    "token_http",
			Message: fmt.Sprintf("OpenAI 令牌接口返回 HTTP %d（%s）", res.StatusCode, code),
			Err:     oauthHTTPError(res, code),
		}
	}
	var out tokenEndpointResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return tokenEndpointResponse{}, "invalid_response", wrapOAuthInvalidResponse("token_invalid_response", "OpenAI 令牌响应 JSON 无效")
	}
	if strings.TrimSpace(out.AccessToken) == "" {
		return tokenEndpointResponse{}, "missing_access_token", wrapOAuthInvalidResponse("token_invalid_response", "OpenAI 令牌响应缺少 access_token")
	}
	return out, "", nil
}

func isOAuthTimeoutError(ctx context.Context, err error) bool {
	if errors.Is(err, context.DeadlineExceeded) || (ctx != nil && errors.Is(ctx.Err(), context.DeadlineExceeded)) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

func wrapOAuthTransportError(ctx context.Context, err error, stage provider.RequestStage, netCode, timeoutCode, netMsg, timeoutMsg string, sentinel error) error {
	if errors.Is(err, context.Canceled) || (ctx != nil && errors.Is(ctx.Err(), context.Canceled)) {
		return context.Canceled
	}
	if isOAuthTimeoutError(ctx, err) {
		return &Error{
			Code:    timeoutCode,
			Message: timeoutMsg,
			Err:     fmt.Errorf("%w: %w", provider.RequestTimeoutError{Stage: stage, Timeout: oauthHTTPTimeout}, err),
		}
	}
	return &Error{
		Code:    netCode,
		Message: netMsg,
		Err:     fmt.Errorf("%w: %w", sentinel, err),
	}
}

func wrapPostTokenTransportError(ctx context.Context, err error, stage provider.RequestStage, netCode, defaultOAuthCode, netMsg, timeoutMsg string, sentinel error) (string, error) {
	wrapped := wrapOAuthTransportError(ctx, err, stage, netCode, "token_timeout", netMsg, timeoutMsg, sentinel)
	if errors.Is(wrapped, context.Canceled) {
		return "canceled", context.Canceled
	}
	var oauthErr *Error
	if errors.As(wrapped, &oauthErr) && oauthErr.Code == "token_timeout" {
		return "timeout", wrapped
	}
	return defaultOAuthCode, wrapped
}

func wrapOAuthInvalidResponse(code, message string) error {
	return &Error{
		Code:    code,
		Message: message,
		Err:     fmt.Errorf("%w: %s", provider.ErrInvalidResponse, message),
	}
}

func wrapIDTokenError(err error) error {
	if err == nil {
		return nil
	}
	return &Error{
		Code:    "invalid_id_token",
		Message: err.Error(),
		Err:     fmt.Errorf("%w: %w", provider.ErrInvalidResponse, err),
	}
}

func oauthHTTPError(res *http.Response, code string) provider.HTTPError {
	return provider.HTTPError{
		Status:     res.StatusCode,
		Protocol:   "ChatGPT OAuth",
		RetryAfter: parseRetryAfterHeader(res.Header.Get("Retry-After")),
		Code:       code,
		RequestID:  strings.TrimSpace(res.Header.Get("X-Request-Id")),
		AuthType:   provider.AuthTypeChatGPTOAuth,
	}
}

func parseRetryAfterHeader(raw string) time.Duration {
	value := strings.TrimSpace(raw)
	if value == "" {
		return 0
	}
	if seconds, err := strconv.ParseInt(value, 10, 32); err == nil && seconds > 0 {
		return time.Duration(seconds) * time.Second
	}
	if until, err := http.ParseTime(value); err == nil {
		return max(0, time.Until(until))
	}
	return 0
}

func (m *Manager) revokeToken(ctx context.Context, revokeURL, clientID, token, tokenTypeHint string) error {
	form := url.Values{}
	form.Set("client_id", clientID)
	form.Set("token", token)
	if tokenTypeHint != "" {
		form.Set("token_type_hint", tokenTypeHint)
	}
	reqCtx, cancel := context.WithTimeout(ctx, oauthHTTPTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, revokeURL, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := m.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("撤销令牌接口返回 HTTP %d", res.StatusCode)
	}
	return nil
}

func normalizeScopes(raw string) []string {
	var out []string
	for _, s := range strings.Fields(raw) {
		if s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func parseEarliestRefresh(v any) time.Time {
	switch x := v.(type) {
	case float64:
		if x > 0 {
			return time.Unix(int64(x), 0).UTC()
		}
	case int64:
		if x > 0 {
			return time.Unix(x, 0).UTC()
		}
	case string:
		x = strings.TrimSpace(x)
		if x == "" {
			return time.Time{}
		}
		if t, err := time.Parse(time.RFC3339, x); err == nil {
			return t.UTC()
		}
		if sec, err := strconv.ParseInt(x, 10, 64); err == nil && sec > 0 {
			return time.Unix(sec, 0).UTC()
		}
	}
	return time.Time{}
}

func parseCacheTTL(cacheControl string, fallback time.Duration) time.Duration {
	for _, part := range strings.Split(cacheControl, ",") {
		part = strings.TrimSpace(strings.ToLower(part))
		if value, ok := strings.CutPrefix(part, "max-age="); ok {
			if sec, err := strconv.Atoi(strings.TrimSpace(value)); err == nil && sec > 0 {
				return min(24*time.Hour, max(time.Minute, time.Duration(sec)*time.Second))
			}
		}
	}
	return fallback
}
