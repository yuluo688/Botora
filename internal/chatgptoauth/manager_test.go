package chatgptoauth

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"botora/internal/i18n"
	"botora/internal/provider"
)

type memoryVaultStore struct {
	mu  sync.Mutex
	raw []byte
}

func (m *memoryVaultStore) LoadRaw(context.Context) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.raw == nil {
		return nil, nil
	}
	cp := make([]byte, len(m.raw))
	copy(cp, m.raw)
	return cp, nil
}

func (m *memoryVaultStore) SaveRaw(_ context.Context, raw []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := make([]byte, len(raw))
	copy(cp, raw)
	m.raw = cp
	return nil
}

type fakeOIDC struct {
	server *httptest.Server
	key    *rsa.PrivateKey
	kid    string
	mu     sync.Mutex

	tokenRequests  []url.Values
	revokeRequests []url.Values
	refreshCalls   atomic.Int32

	nextAccessToken  string
	nextRefreshToken string
	nextScope        string
	nextSub          string
	nextEmail        string
	tokenStatus      int
	tokenErrCode     string
	modelsBody       string
}

func newFakeOIDC(t *testing.T) *fakeOIDC {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate RSA key: %v", err)
	}
	f := &fakeOIDC{
		key:              priv,
		kid:              "kid-v1",
		nextAccessToken:  "access-tok-1",
		nextRefreshToken: "refresh-tok-1",
		nextScope:        RequestedScopes,
		nextSub:          "sub-user-1",
		nextEmail:        "user@example.com",
		tokenStatus:      http.StatusOK,
		modelsBody:       `{"models":[{"slug":"gpt-5.3-codex","display_name":"GPT-5.3 Codex","visibility":"list"},{"slug":"hidden","display_name":"Hidden","visibility":"hide"}]}`,
	}
	f.server = httptest.NewServer(http.HandlerFunc(f.serveHTTP))
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeOIDC) serveHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/.well-known/openid-configuration":
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                f.server.URL,
			"authorization_endpoint":                f.server.URL + "/api/accounts/authorize",
			"token_endpoint":                        f.server.URL + "/api/accounts/oauth/token",
			"revocation_endpoint":                   f.server.URL + "/api/accounts/oauth/revoke",
			"jwks_uri":                              f.server.URL + "/.well-known/jwks.json",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	case "/.well-known/jwks.json":
		f.mu.Lock()
		priv := f.key
		kid := f.kid
		f.mu.Unlock()
		eBytes := big.NewInt(int64(priv.E)).Bytes()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"keys": []map[string]any{{
				"kty": "RSA",
				"use": "sig",
				"alg": "RS256",
				"kid": kid,
				"n":   base64.RawURLEncoding.EncodeToString(priv.N.Bytes()),
				"e":   base64.RawURLEncoding.EncodeToString(eBytes),
			}},
		})
	case "/api/accounts/oauth/token":
		_ = r.ParseForm()
		f.mu.Lock()
		f.tokenRequests = append(f.tokenRequests, cloneURLValues(r.PostForm))
		grant := r.PostForm.Get("grant_type")
		if grant == "refresh_token" {
			f.refreshCalls.Add(1)
		}
		status := f.tokenStatus
		errCode := f.tokenErrCode
		sub := f.nextSub
		email := f.nextEmail
		access := f.nextAccessToken
		refresh := f.nextRefreshToken
		scope := f.nextScope
		clientID := r.PostForm.Get("client_id")
		f.mu.Unlock()
		if status != http.StatusOK {
			w.WriteHeader(status)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": errCode})
			return
		}
		nonce := ""
		if grant == "authorization_code" {
			nonce = r.Header.Get("X-Test-Nonce")
			// Look up nonce passed from authorize step via stored test helper if unset in header.
		}
		idTok := f.signIDToken(clientID, sub, email, nonce)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  access,
			"refresh_token": refresh,
			"id_token":      idTok,
			"token_type":    "Bearer",
			"expires_in":    3600,
			"scope":         scope,
		})
	case "/api/accounts/oauth/revoke":
		_ = r.ParseForm()
		f.mu.Lock()
		f.revokeRequests = append(f.revokeRequests, cloneURLValues(r.PostForm))
		f.mu.Unlock()
		w.WriteHeader(http.StatusOK)
	case "/v1/models":
		_, _ = w.Write([]byte(f.modelsBody))
	default:
		http.NotFound(w, r)
	}
}

var testNonceStore sync.Map

func (f *fakeOIDC) signIDToken(aud, sub, email, nonce string) string {
	f.mu.Lock()
	priv := f.key
	kid := f.kid
	f.mu.Unlock()

	if nonce == "" {
		if v, ok := testNonceStore.Load(aud); ok {
			nonce, _ = v.(string)
		}
	}
	now := time.Now()
	hdr, _ := json.Marshal(map[string]string{"alg": "RS256", "typ": "JWT", "kid": kid})
	claims, _ := json.Marshal(map[string]any{
		"iss":   f.server.URL,
		"aud":   aud,
		"sub":   sub,
		"email": email,
		"name":  "Test User",
		"nonce": nonce,
		"iat":   now.Unix(),
		"nbf":   now.Unix(),
		"exp":   now.Add(time.Hour).Unix(),
	})
	signingInput := base64.RawURLEncoding.EncodeToString(hdr) + "." + base64.RawURLEncoding.EncodeToString(claims)
	sum := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, priv, crypto.SHA256, sum[:])
	if err != nil {
		panic(err)
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestManagerDynamicRegistrationPKCEAndMultiAccount(t *testing.T) {
	oidc := newFakeOIDC(t)
	store := &memoryVaultStore{}
	var openedURL string
	mgr, err := NewManager(context.Background(), store, Config{
		Issuer:                  oidc.server.URL,
		DiscoveryURL:            oidc.server.URL + "/.well-known/openid-configuration",
		ModelsEndpoint:          oidc.server.URL + "/v1/models",
		HTTPClient:              oidc.server.Client(),
		DesktopBrowserSupported: func() bool { return true },
		OpenBrowser: func(_ context.Context, target string) error {
			openedURL = target
			return nil
		},
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	// Start first registration flow.
	flow, err := mgr.StartFlow(context.Background(), StartFlowOptions{
		Mode:      FlowModeNewAccount,
		Label:     "Work",
		OpenLocal: true,
	})
	if err != nil {
		t.Fatalf("StartFlow: %v", err)
	}
	if flow.RedirectURI == "" || !strings.HasPrefix(flow.RedirectURI, "http://127.0.0.1:") || !strings.HasSuffix(flow.RedirectURI, "/auth/callback") {
		t.Fatalf("unexpected redirect_uri: %s", flow.RedirectURI)
	}
	authParsed, err := url.Parse(openedURL)
	if err != nil {
		t.Fatalf("parse openedURL: %v", err)
	}
	q := authParsed.Query()
	if q.Get("client_id") != DynamicAgentClientID || q.Get("agent_name_hint") != "Botora" {
		t.Fatalf("unexpected initial client registration params: %v", q)
	}
	if !ValidHostID(q.Get("ext_agent_host_id")) {
		t.Fatalf("invalid ext_agent_host_id: %s", q.Get("ext_agent_host_id"))
	}
	state := q.Get("state")
	nonce := q.Get("nonce")
	testNonceStore.Store("oaiapp_ws_1", nonce)

	// Bogus state must return HTTP 400 and keep the pending flow alive.
	badRes, err := http.Get(flow.RedirectURI + "?code=c1&state=wrong-state&client_id=oaiapp_ws_1")
	if err != nil {
		t.Fatalf("bad state GET: %v", err)
	}
	badRes.Body.Close()
	if badRes.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on wrong state, got %d", badRes.StatusCode)
	}
	if snap, ok := mgr.FlowStatus(context.Background(), flow.FlowID); !ok || snap.Status != FlowStatusPending {
		t.Fatalf("expected pending flow after wrong state, got %+v", snap)
	}

	// Valid callback completes flow cleanly.
	cbRes, err := http.Get(flow.RedirectURI + "?code=auth-code-1&state=" + url.QueryEscape(state) + "&client_id=oaiapp_ws_1")
	if err != nil {
		t.Fatalf("valid callback GET: %v", err)
	}
	cbRes.Body.Close()
	if cbRes.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on callback, got %d", cbRes.StatusCode)
	}

	doneFlow, err := mgr.WaitFlow(context.Background(), flow.FlowID)
	if err != nil || doneFlow.Status != FlowStatusCompleted || doneFlow.Account == nil {
		t.Fatalf("WaitFlow failed: %+v err=%v", doneFlow, err)
	}
	if doneFlow.Account.ClientID != "oaiapp_ws_1" || doneFlow.Account.Status != StatusConnected || !doneFlow.Account.PlanUsageEnabled {
		t.Fatalf("unexpected account state: %+v", doneFlow.Account)
	}

	// Second workspace under same email/sub stays separate because issued client_id differs.
	flow2, err := mgr.StartFlow(context.Background(), StartFlowOptions{Mode: FlowModeNewAccount, Label: "Personal"})
	if err != nil {
		t.Fatalf("StartFlow 2: %v", err)
	}
	u2, _ := url.Parse(flow2.AuthorizeURL)
	testNonceStore.Store("oaiapp_ws_2", u2.Query().Get("nonce"))
	cb2, err := http.Get(flow2.RedirectURI + "?code=auth-code-2&state=" + url.QueryEscape(u2.Query().Get("state")) + "&client_id=oaiapp_ws_2")
	if err != nil {
		t.Fatalf("callback 2: %v", err)
	}
	cb2.Body.Close()
	pubState, err := mgr.PublicState(context.Background(), true)
	if err != nil || len(pubState.Accounts) != 2 {
		t.Fatalf("expected 2 separate workspace accounts, got %d (%v)", len(pubState.Accounts), err)
	}

	// Ensure PublicState JSON never leaks tokens.
	pubJSON, _ := json.Marshal(pubState)
	if strings.Contains(string(pubJSON), "access-tok-1") || strings.Contains(string(pubJSON), "refresh-tok-1") {
		t.Fatalf("public state leaked OAuth secrets!")
	}

	// DiscoverModels populates cached models filtering visibility=list.
	modelsRes, acctUpdated, err := mgr.DiscoverModels(context.Background(), doneFlow.Account.ID)
	if err != nil {
		t.Fatalf("DiscoverModels: %v", err)
	}
	if len(modelsRes.Models) != 1 || modelsRes.Models[0].ID != "gpt-5.3-codex" || len(acctUpdated.CachedModels) != 1 {
		t.Fatalf("unexpected discovered models: %+v", modelsRes)
	}
}

func TestManagerConcurrentRefreshRotationAndErrors(t *testing.T) {
	oidc := newFakeOIDC(t)
	store := &memoryVaultStore{}
	now := time.Now().UTC()
	var currentNow atomic.Value
	currentNow.Store(now)

	mgr, err := NewManager(context.Background(), store, Config{
		Issuer:       oidc.server.URL,
		DiscoveryURL: oidc.server.URL + "/.well-known/openid-configuration",
		HTTPClient:   oidc.server.Client(),
		Clock:        func() time.Time { return currentNow.Load().(time.Time) },
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	// Seed an account whose access token is expired and verify 5 concurrent Bots trigger ONLY 1 refresh.
	mgr.mu.Lock()
	mgr.state.HostID, _ = GenerateHostID()
	mgr.state.Accounts = []Account{{
		ID:               "cgo_concurrent",
		ClientID:         "oaiapp_c",
		Issuer:           oidc.server.URL,
		Subject:          "sub-user-1",
		AccessToken:      "stale-tok",
		RefreshToken:     "refresh-tok-0",
		ExpiresAt:        now.Add(-time.Minute),
		GrantedScopes:    strings.Fields(RequestedScopes),
		PlanUsageEnabled: true,
		Status:           StatusConnected,
	}}
	_ = mgr.saveLocked(context.Background())
	mgr.mu.Unlock()

	oidc.mu.Lock()
	oidc.nextAccessToken = "rotated-access-1"
	oidc.nextRefreshToken = "rotated-refresh-1"
	oidc.mu.Unlock()

	var wg sync.WaitGroup
	tokens := make([]string, 6)
	errs := make([]error, 6)
	for i := range 6 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			tokens[idx], errs[idx] = mgr.EnsureAccessToken(context.Background(), "cgo_concurrent")
		}(i)
	}
	wg.Wait()

	for i := range 6 {
		if errs[i] != nil || tokens[i] != "rotated-access-1" {
			t.Fatalf("bot %d got token=%q err=%v", i, tokens[i], errs[i])
		}
	}
	if calls := oidc.refreshCalls.Load(); calls != 1 {
		t.Fatalf("expected exactly 1 single-flight refresh call, got %d", calls)
	}

	// Transient 503 during 401 refresh must NOT wipe the stored refresh_token.
	oidc.mu.Lock()
	oidc.tokenStatus = http.StatusServiceUnavailable
	oidc.tokenErrCode = "server_error"
	oidc.mu.Unlock()
	if _, err := mgr.RefreshOnUnauthorized(context.Background(), "cgo_concurrent", "rotated-access-1"); err == nil {
		t.Fatal("expected error on 503 refresh")
	}
	acct, err := mgr.accountSnapshot(context.Background(), "cgo_concurrent")
	if err != nil || acct.RefreshToken != "rotated-refresh-1" || acct.Status != StatusConnected {
		t.Fatalf("transient 503 must preserve refresh token, got acct=%+v err=%v", acct, err)
	}

	// Terminal invalid_grant MUST clear tokens cleanly and mark reauth_required.
	oidc.mu.Lock()
	oidc.tokenStatus = http.StatusBadRequest
	oidc.tokenErrCode = "invalid_grant"
	oidc.mu.Unlock()
	_, err = mgr.RefreshOnUnauthorized(context.Background(), "cgo_concurrent", "rotated-access-1")
	var oauthErr *Error
	if !errors.As(err, &oauthErr) || !oauthErr.NonRetryable() {
		t.Fatalf("expected non-retryable OAuth error on invalid_grant, got %v", err)
	}
	acct, _ = mgr.accountSnapshot(context.Background(), "cgo_concurrent")
	if acct.EffectiveStatus() != StatusReauthRequired || acct.RefreshToken != "" || acct.AccessToken != "" {
		t.Fatalf("expected cleared tokens and reauth_required status, got %+v", acct)
	}
}

func TestManagerReauthMismatchSignOutAndVMImport(t *testing.T) {
	oidc := newFakeOIDC(t)
	store := &memoryVaultStore{}
	mgr, err := NewManager(context.Background(), store, Config{
		Issuer:                  oidc.server.URL,
		DiscoveryURL:            oidc.server.URL + "/.well-known/openid-configuration",
		HTTPClient:              oidc.server.Client(),
		DesktopBrowserSupported: func() bool { return true },
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	var openedLaunchURL string
	mgr.cfg.OpenBrowser = func(_ context.Context, target string) error {
		openedLaunchURL = target
		return nil
	}

	vmHostID, _ := mgr.EnsureHostID(context.Background())
	mgr.mu.Lock()
	mgr.state.Accounts = []Account{{
		ID:               "cgo_1",
		ClientID:         "oaiapp_1",
		Issuer:           oidc.server.URL,
		Subject:          "sub-original",
		Email:            "user@example.com",
		AccessToken:      "tok1",
		RefreshToken:     "ref1",
		IDToken:          "secret-id-token-hint",
		GrantedScopes:    []string{"openid", "profile"},
		PlanUsageEnabled: false,
		Status:           StatusPlanDisabled,
	}}
	_ = mgr.saveLocked(context.Background())
	mgr.mu.Unlock()

	// Plan-disabled account prompts consent when Mode=FlowModeEnablePlan, omits id_token_hint from JSON.
	flow, err := mgr.StartFlow(context.Background(), StartFlowOptions{
		Mode:      FlowModeEnablePlan,
		AccountID: "cgo_1",
		OpenLocal: true,
	})
	if err != nil {
		t.Fatalf("StartFlow enable plan: %v", err)
	}
	if strings.Contains(flow.AuthorizeURL, "secret-id-token-hint") {
		t.Fatalf("PublicFlow AuthorizeURL leaked id_token_hint!")
	}
	if !strings.Contains(openedLaunchURL, "id_token_hint=secret-id-token-hint") || !strings.Contains(openedLaunchURL, "prompt=consent") {
		t.Fatalf("expected desktop launchURL to contain id_token_hint and prompt=consent, got %s", openedLaunchURL)
	}
	if strings.Contains(openedLaunchURL, "agent_name_hint=") {
		t.Fatalf("reauthorization must omit agent_name_hint, got %s", openedLaunchURL)
	}

	// Returning a different user's subject MUST NOT overwrite original account.
	oidc.mu.Lock()
	oidc.nextSub = "sub-different-person"
	oidc.mu.Unlock()
	u, _ := url.Parse(flow.AuthorizeURL)
	testNonceStore.Store("oaiapp_1", u.Query().Get("nonce"))
	cbRes, err := http.Get(flow.RedirectURI + "?code=c2&state=" + url.QueryEscape(u.Query().Get("state")) + "&client_id=oaiapp_1")
	if err != nil {
		t.Fatalf("callback: %v", err)
	}
	cbRes.Body.Close()
	snap, _ := mgr.WaitFlow(context.Background(), flow.FlowID)
	if snap.Status != FlowStatusFailed || snap.ErrorCode != "identity_mismatch" {
		t.Fatalf("expected identity_mismatch failure, got %+v", snap)
	}
	acct, _ := mgr.accountSnapshot(context.Background(), "cgo_1")
	if acct.RefreshToken != "ref1" || acct.Subject != "sub-original" {
		t.Fatalf("account was unexpectedly modified after mismatch: %+v", acct)
	}

	// Sign-out revokes refresh token and clears id_token_hint.
	pubAfterSignOut, warn := mgr.RevokeAndSignOut(context.Background(), "cgo_1")
	if warn != nil {
		t.Fatalf("RevokeAndSignOut warning: %v", warn)
	}
	if pubAfterSignOut.Status != StatusSignedOut || len(oidc.revokeRequests) != 1 {
		t.Fatalf("expected signed_out + 1 revoke call, got %+v revokes=%d", pubAfterSignOut, len(oidc.revokeRequests))
	}

	// Export + import onto a second VM manager preserves the second VM's existing host_id.
	acctFull := Account{
		ID:               "cgo_export",
		ClientID:         "oaiapp_exp",
		Issuer:           oidc.server.URL,
		Subject:          "sub-exp",
		AccessToken:      "exp-acc",
		RefreshToken:     "exp-ref",
		GrantedScopes:    strings.Fields(RequestedScopes),
		PlanUsageEnabled: true,
		Status:           StatusConnected,
	}
	bundleBytes, _ := json.Marshal(ExportBundle{Version: 1, HostID: vmHostID, Account: acctFull})

	vm2Store := &memoryVaultStore{}
	vm2Mgr, err := NewManager(context.Background(), vm2Store, Config{
		Issuer:       oidc.server.URL,
		DiscoveryURL: oidc.server.URL + "/.well-known/openid-configuration",
	})
	if err != nil {
		t.Fatalf("vm2Mgr: %v", err)
	}
	defer vm2Mgr.Close()
	vm2HostID, _ := vm2Mgr.EnsureHostID(context.Background())
	imported, hostMismatch, err := vm2Mgr.ImportAccount(context.Background(), bundleBytes, false)
	if err != nil || !hostMismatch || imported.ClientID != "oaiapp_exp" {
		t.Fatalf("ImportAccount mismatch=%v imported=%+v err=%v", hostMismatch, imported, err)
	}
	vm2HostAfter, _ := vm2Mgr.EnsureHostID(context.Background())
	if vm2HostAfter != vm2HostID {
		t.Fatalf("target VM ext_agent_host_id must be preserved: before=%s after=%s", vm2HostID, vm2HostAfter)
	}
}

func TestWriteCallbackHTMLCloseButtonAndCSP(t *testing.T) {
	rec := httptest.NewRecorder()
	writeCallbackHTML(rec, i18n.ZhCN, http.StatusOK, true, "ChatGPT 登录成功", "授权已完成，您可以关闭此页面并返回 Botora。")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	body := rec.Body.String()
	if !strings.Contains(body, `id="close-window-btn"`) || !strings.Contains(body, "关闭此页面") || !strings.Contains(body, "window.close()") {
		t.Fatalf("expected close button and close script in callback HTML, got: %s", body)
	}
	csp := rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'nonce-") {
		t.Fatalf("expected script-src nonce in CSP, got %q", csp)
	}
}

type testRoundTripper func(*http.Request) (*http.Response, error)

func (f testRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCancelFlowDuringTokenExchange(t *testing.T) {
	oidc := newFakeOIDC(t)
	started := make(chan struct{})
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	base := oidc.server.Client().Transport
	vault := &memoryVaultStore{}
	mgr, err := NewManager(ctx, vault, Config{
		Issuer:       oidc.server.URL,
		DiscoveryURL: oidc.server.URL + "/.well-known/openid-configuration",
		HTTPClient: &http.Client{Transport: testRoundTripper(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path != "/api/accounts/oauth/token" {
				return base.RoundTrip(r)
			}
			close(started)
			<-r.Context().Done()
			return nil, r.Context().Err()
		})},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Close()
	flow, err := mgr.StartFlow(ctx, StartFlowOptions{})
	if err != nil {
		t.Fatal(err)
	}
	urlForAuth, err := url.Parse(flow.AuthorizeURL)
	if err != nil {
		t.Fatal(err)
	}
	query := url.Values{"state": {urlForAuth.Query().Get("state")}, "code": {"test-code"}, "client_id": {"test-client"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, flow.RedirectURI+"?"+query.Encode(), nil)
	if err != nil {
		t.Fatal(err)
	}
	callbackDone := make(chan error, 1)
	go func() {
		res, cbErr := http.DefaultClient.Do(req)
		if cbErr == nil {
			res.Body.Close()
			if res.StatusCode != http.StatusBadRequest {
				cbErr = errors.New("cancelled callback did not report failure")
			}
		}
		callbackDone <- cbErr
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("callback did not reach token exchange")
	}
	if aborted, ok := mgr.CancelFlow(ctx, flow.FlowID); !ok || aborted.Status != FlowStatusCancelled {
		t.Fatalf("cancel flow: %+v", aborted)
	}
	select {
	case err := <-callbackDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal("token exchange stayed active after cancellation")
	}
	// The commit path must also reject a token response that arrived just before cancellation.
	if _, _, err := mgr.completeAuthorization(ctx, mgr.flows[flow.FlowID], discoveryDoc{}, "test-client", verifiedIdentity{Subject: "test-subject"}, tokenEndpointResponse{AccessToken: "test-token"}); err == nil {
		t.Fatal("cancelled flow saved an OAuth account")
	}
	snapshot, err := mgr.PublicState(ctx, true)
	if err != nil || len(snapshot.Accounts) != 0 {
		t.Fatalf("cancelled flow changed accounts: %+v (%v)", snapshot.Accounts, err)
	}
}

func TestManagerEnsureAccessTokenWrapsProviderErrors(t *testing.T) {
	seedExpired := func(t *testing.T, mgr *Manager, issuer string) {
		t.Helper()
		mgr.mu.Lock()
		mgr.state.HostID, _ = GenerateHostID()
		mgr.state.Accounts = []Account{{
			ID:               "cgo_err",
			ClientID:         "oaiapp_err",
			Issuer:           issuer,
			Subject:          "sub-err-1",
			AccessToken:      "stale-tok",
			RefreshToken:     "refresh-tok-keep",
			ExpiresAt:        time.Now().UTC().Add(-time.Minute),
			GrantedScopes:    strings.Fields(RequestedScopes),
			PlanUsageEnabled: true,
			Status:           StatusConnected,
		}}
		_ = mgr.saveLocked(context.Background())
		mgr.mu.Unlock()
	}

	t.Run("oidc discovery connection failure", func(t *testing.T) {
		closedSrv := httptest.NewServer(http.NotFoundHandler())
		issuer := closedSrv.URL
		closedSrv.Close()

		mgr, err := NewManager(context.Background(), &memoryVaultStore{}, Config{
			Issuer:       issuer,
			DiscoveryURL: issuer + "/.well-known/openid-configuration",
			HTTPClient:   &http.Client{Timeout: time.Second},
		})
		if err != nil {
			t.Fatalf("NewManager: %v", err)
		}
		defer mgr.Close()
		seedExpired(t, mgr, issuer)

		_, err = mgr.EnsureAccessToken(context.Background(), "cgo_err")
		var oauthErr *Error
		if !errors.As(err, &oauthErr) || oauthErr.Code != "oidc_discovery_network" || oauthErr.NonRetryable() {
			t.Fatalf("expected retryable oidc_discovery_network *Error, got %v", err)
		}
		if !errors.Is(err, provider.ErrConnection) || !provider.IsTransient(err) {
			t.Fatalf("expected wrapped transient provider.ErrConnection, got %v", err)
		}
		acct, _ := mgr.accountSnapshot(context.Background(), "cgo_err")
		if acct.RefreshToken != "refresh-tok-keep" {
			t.Fatalf("expected refresh token preserved, got %q", acct.RefreshToken)
		}
	})

	t.Run("oidc discovery http 503", func(t *testing.T) {
		oidc := newFakeOIDC(t)
		srv503 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		defer srv503.Close()

		mgr, err := NewManager(context.Background(), &memoryVaultStore{}, Config{
			Issuer:       oidc.server.URL,
			DiscoveryURL: srv503.URL + "/.well-known/openid-configuration",
			HTTPClient:   srv503.Client(),
		})
		if err != nil {
			t.Fatalf("NewManager: %v", err)
		}
		defer mgr.Close()
		seedExpired(t, mgr, oidc.server.URL)

		_, err = mgr.EnsureAccessToken(context.Background(), "cgo_err")
		var oauthErr *Error
		var httpErr provider.HTTPError
		if !errors.As(err, &oauthErr) || oauthErr.Code != "oidc_discovery_http" || oauthErr.NonRetryable() {
			t.Fatalf("expected oidc_discovery_http *Error, got %v", err)
		}
		if !errors.As(err, &httpErr) || httpErr.Status != http.StatusServiceUnavailable || !provider.IsTransient(err) {
			t.Fatalf("expected transient HTTP 503 error, got %v", err)
		}
	})

	t.Run("token endpoint http 503", func(t *testing.T) {
		oidc := newFakeOIDC(t)
		oidc.mu.Lock()
		oidc.tokenStatus = http.StatusServiceUnavailable
		oidc.tokenErrCode = "server_error"
		oidc.mu.Unlock()

		mgr, err := NewManager(context.Background(), &memoryVaultStore{}, Config{
			Issuer:       oidc.server.URL,
			DiscoveryURL: oidc.server.URL + "/.well-known/openid-configuration",
			HTTPClient:   oidc.server.Client(),
		})
		if err != nil {
			t.Fatalf("NewManager: %v", err)
		}
		defer mgr.Close()
		seedExpired(t, mgr, oidc.server.URL)

		_, err = mgr.EnsureAccessToken(context.Background(), "cgo_err")
		var oauthErr *Error
		var httpErr provider.HTTPError
		if !errors.As(err, &oauthErr) || oauthErr.Code != "token_http" || oauthErr.NonRetryable() {
			t.Fatalf("expected token_http *Error, got %v", err)
		}
		if !errors.As(err, &httpErr) || httpErr.Status != http.StatusServiceUnavailable || !provider.IsTransient(err) {
			t.Fatalf("expected transient HTTP 503 error, got %v", err)
		}
	})

	t.Run("token endpoint timeout", func(t *testing.T) {
		oidc := newFakeOIDC(t)
		baseRT := oidc.server.Client().Transport
		client := &http.Client{
			Transport: testRoundTripper(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == "/api/accounts/oauth/token" {
					return nil, &url.Error{Op: "Post", URL: r.URL.String(), Err: context.DeadlineExceeded}
				}
				return baseRT.RoundTrip(r)
			}),
		}

		mgr, err := NewManager(context.Background(), &memoryVaultStore{}, Config{
			Issuer:       oidc.server.URL,
			DiscoveryURL: oidc.server.URL + "/.well-known/openid-configuration",
			HTTPClient:   client,
		})
		if err != nil {
			t.Fatalf("NewManager: %v", err)
		}
		defer mgr.Close()
		seedExpired(t, mgr, oidc.server.URL)

		_, err = mgr.EnsureAccessToken(context.Background(), "cgo_err")
		var oauthErr *Error
		var timeoutErr provider.RequestTimeoutError
		if !errors.As(err, &oauthErr) || oauthErr.Code != "token_timeout" || oauthErr.NonRetryable() {
			t.Fatalf("expected token_timeout *Error, got %v", err)
		}
		if !errors.As(err, &timeoutErr) || !errors.Is(err, context.DeadlineExceeded) || !provider.IsTransient(err) {
			t.Fatalf("expected wrapped transient RequestTimeoutError, got %v", err)
		}
	})

	t.Run("token endpoint invalid json", func(t *testing.T) {
		oidc := newFakeOIDC(t)
		baseRT := oidc.server.Client().Transport
		badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/accounts/oauth/token" {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte("{invalid-json"))
				return
			}
			http.NotFound(w, r)
		}))
		defer badSrv.Close()

		client := &http.Client{
			Transport: testRoundTripper(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == "/api/accounts/oauth/token" {
					clone := r.Clone(r.Context())
					u, _ := url.Parse(badSrv.URL + "/api/accounts/oauth/token")
					clone.URL = u
					return badSrv.Client().Transport.RoundTrip(clone)
				}
				return baseRT.RoundTrip(r)
			}),
		}

		mgr, err := NewManager(context.Background(), &memoryVaultStore{}, Config{
			Issuer:       oidc.server.URL,
			DiscoveryURL: oidc.server.URL + "/.well-known/openid-configuration",
			HTTPClient:   client,
		})
		if err != nil {
			t.Fatalf("NewManager: %v", err)
		}
		defer mgr.Close()
		seedExpired(t, mgr, oidc.server.URL)

		_, err = mgr.EnsureAccessToken(context.Background(), "cgo_err")
		var oauthErr *Error
		if !errors.As(err, &oauthErr) || oauthErr.Code != "token_invalid_response" {
			t.Fatalf("expected token_invalid_response *Error, got %v", err)
		}
		if !errors.Is(err, provider.ErrInvalidResponse) || provider.IsTransient(err) {
			t.Fatalf("expected non-transient ErrInvalidResponse, got %v", err)
		}
	})
}

func TestManagerKeepAliveRefreshesAndBackoff(t *testing.T) {
	t.Run("runKeepAlivePass respects window earliest_refresh_at status and backoff", func(t *testing.T) {
		oidc := newFakeOIDC(t)
		now := time.Now().UTC()
		var currentNow atomic.Value
		currentNow.Store(now)

		mgr, err := NewManager(context.Background(), &memoryVaultStore{}, Config{
			Issuer:                 oidc.server.URL,
			DiscoveryURL:           oidc.server.URL + "/.well-known/openid-configuration",
			HTTPClient:             oidc.server.Client(),
			Clock:                  func() time.Time { return currentNow.Load().(time.Time) },
			KeepAliveInterval:      time.Minute,
			KeepAliveRefreshBefore: 10 * time.Minute,
		})
		if err != nil {
			t.Fatalf("NewManager: %v", err)
		}
		defer mgr.Close()

		mgr.mu.Lock()
		mgr.state.HostID, _ = GenerateHostID()
		mgr.state.Accounts = []Account{
			{
				ID:               "cgo_fresh",
				ClientID:         "oaiapp_k",
				Issuer:           oidc.server.URL,
				Subject:          "sub-user-1",
				AccessToken:      "fresh-tok",
				RefreshToken:     "fresh-ref",
				SavedAt:          now.Add(-15 * time.Minute),
				ExpiresAt:        now.Add(45 * time.Minute),
				GrantedScopes:    strings.Fields(RequestedScopes),
				PlanUsageEnabled: true,
				Status:           StatusConnected,
			},
			{
				ID:                "cgo_earliest",
				ClientID:          "oaiapp_k",
				Issuer:            oidc.server.URL,
				Subject:           "sub-user-1",
				AccessToken:       "early-tok",
				RefreshToken:      "early-ref",
				SavedAt:           now.Add(-55 * time.Minute),
				ExpiresAt:         now.Add(5 * time.Minute),
				EarliestRefreshAt: now.Add(2 * time.Minute),
				GrantedScopes:     strings.Fields(RequestedScopes),
				PlanUsageEnabled:  true,
				Status:            StatusConnected,
			},
			{
				ID:               "cgo_disabled",
				ClientID:         "oaiapp_k",
				Issuer:           oidc.server.URL,
				Subject:          "sub-user-1",
				AccessToken:      "dis-tok",
				RefreshToken:     "dis-ref",
				ExpiresAt:        now.Add(-time.Minute),
				GrantedScopes:    []string{"openid", "profile"},
				PlanUsageEnabled: false,
				Status:           StatusPlanDisabled,
			},
			{
				ID:               "cgo_due",
				ClientID:         "oaiapp_k",
				Issuer:           oidc.server.URL,
				Subject:          "sub-user-1",
				AccessToken:      "due-tok",
				RefreshToken:     "due-ref-0",
				SavedAt:          now.Add(-55 * time.Minute),
				ExpiresAt:        now.Add(5 * time.Minute),
				GrantedScopes:    strings.Fields(RequestedScopes),
				PlanUsageEnabled: true,
				Status:           StatusConnected,
			},
		}
		_ = mgr.saveLocked(context.Background())
		mgr.mu.Unlock()

		backoffs := make(map[string]keepAliveBackoff)

		// Transient 503 on cgo_due triggers backoff and preserves refresh_token.
		oidc.mu.Lock()
		oidc.tokenStatus = http.StatusServiceUnavailable
		oidc.tokenErrCode = "server_error"
		oidc.mu.Unlock()

		mgr.runKeepAlivePass(context.Background(), backoffs)
		if calls := oidc.refreshCalls.Load(); calls != 1 {
			t.Fatalf("expected 1 refresh call (only cgo_due), got %d", calls)
		}
		if b, ok := backoffs["cgo_due"]; !ok || b.failures != 1 {
			t.Fatalf("expected backoff failures=1 for cgo_due, got %+v", b)
		}

		// Immediate second pass within backoff window must NOT call upstream again even if upstream recovers.
		oidc.mu.Lock()
		oidc.tokenStatus = http.StatusOK
		oidc.tokenErrCode = ""
		oidc.nextAccessToken = "kept-alive-tok"
		oidc.nextRefreshToken = "kept-alive-ref"
		oidc.mu.Unlock()

		currentNow.Store(now.Add(30 * time.Second))
		mgr.runKeepAlivePass(context.Background(), backoffs)
		if calls := oidc.refreshCalls.Load(); calls != 1 {
			t.Fatalf("expected backoff to skip pass at +30s, got %d calls", calls)
		}

		// After backoff elapses (+65s), keep-alive retries and refreshes cgo_due.
		currentNow.Store(now.Add(65 * time.Second))
		mgr.runKeepAlivePass(context.Background(), backoffs)
		if calls := oidc.refreshCalls.Load(); calls != 2 {
			t.Fatalf("expected 2 total refresh calls after backoff elapsed, got %d", calls)
		}
		if _, exists := backoffs["cgo_due"]; exists {
			t.Fatalf("expected backoff cleared after successful refresh")
		}
		dueAcct, err := mgr.accountSnapshot(context.Background(), "cgo_due")
		if err != nil || dueAcct.AccessToken != "kept-alive-tok" || dueAcct.RefreshToken != "kept-alive-ref" {
			t.Fatalf("unexpected cgo_due state after keep-alive refresh: %+v err=%v", dueAcct, err)
		}
		if !dueAcct.ExpiresAt.After(now.Add(50 * time.Minute)) {
			t.Fatalf("expected extended ExpiresAt, got %v", dueAcct.ExpiresAt)
		}
		freshAcct, _ := mgr.accountSnapshot(context.Background(), "cgo_fresh")
		if freshAcct.AccessToken != "fresh-tok" {
			t.Fatalf("fresh account must not be refreshed, got %q", freshAcct.AccessToken)
		}
		earlyAcct, _ := mgr.accountSnapshot(context.Background(), "cgo_earliest")
		if earlyAcct.AccessToken != "early-tok" {
			t.Fatalf("account before EarliestRefreshAt must not be refreshed, got %q", earlyAcct.AccessToken)
		}
	})

	t.Run("StartKeepAlive refreshes immediately in background and stops cleanly on Close", func(t *testing.T) {
		oidc := newFakeOIDC(t)
		now := time.Now().UTC()
		mgr, err := NewManager(context.Background(), &memoryVaultStore{}, Config{
			Issuer:                 oidc.server.URL,
			DiscoveryURL:           oidc.server.URL + "/.well-known/openid-configuration",
			HTTPClient:             oidc.server.Client(),
			Clock:                  func() time.Time { return now },
			KeepAliveInterval:      25 * time.Millisecond,
			KeepAliveRefreshBefore: 10 * time.Minute,
		})
		if err != nil {
			t.Fatalf("NewManager: %v", err)
		}

		mgr.mu.Lock()
		mgr.state.HostID, _ = GenerateHostID()
		mgr.state.Accounts = []Account{{
			ID:               "cgo_bg",
			ClientID:         "oaiapp_bg",
			Issuer:           oidc.server.URL,
			Subject:          "sub-user-1",
			AccessToken:      "stale-bg-tok",
			RefreshToken:     "stale-bg-ref",
			SavedAt:          now.Add(-2 * time.Hour),
			ExpiresAt:        now.Add(-time.Hour),
			GrantedScopes:    strings.Fields(RequestedScopes),
			PlanUsageEnabled: true,
			Status:           StatusConnected,
		}}
		_ = mgr.saveLocked(context.Background())
		mgr.mu.Unlock()

		oidc.mu.Lock()
		oidc.nextAccessToken = "bg-refreshed-tok"
		oidc.nextRefreshToken = "bg-refreshed-ref"
		oidc.mu.Unlock()

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		mgr.StartKeepAlive(ctx)
		mgr.StartKeepAlive(ctx) // idempotent

		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			acct, err := mgr.accountSnapshot(context.Background(), "cgo_bg")
			if err == nil && acct.AccessToken == "bg-refreshed-tok" {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		acct, err := mgr.accountSnapshot(context.Background(), "cgo_bg")
		if err != nil || acct.AccessToken != "bg-refreshed-tok" || acct.RefreshToken != "bg-refreshed-ref" {
			t.Fatalf("expected background keep-alive refresh, got %+v err=%v", acct, err)
		}
		mgr.Close()
		mgr.StartKeepAlive(ctx) // no-op after Close
	})

	t.Run("StartFlow captures server instance safely across immediate cancellation and Close", func(t *testing.T) {
		oidc := newFakeOIDC(t)
		for range 20 {
			mgr, err := NewManager(context.Background(), &memoryVaultStore{}, Config{
				Issuer:        oidc.server.URL,
				DiscoveryURL:  oidc.server.URL + "/.well-known/openid-configuration",
				HTTPClient:    oidc.server.Client(),
				PreferredPort: 0,
			})
			if err != nil {
				t.Fatalf("NewManager: %v", err)
			}
			flow, err := mgr.StartFlow(context.Background(), StartFlowOptions{Mode: FlowModeNewAccount})
			if err != nil {
				t.Fatalf("StartFlow: %v", err)
			}
			_, _ = mgr.CancelFlow(context.Background(), flow.FlowID)
			mgr.Close()
		}
	})
}

func TestManagerManualCallbackCompletion(t *testing.T) {
	oidc := newFakeOIDC(t)
	mgr, err := NewManager(context.Background(), &memoryVaultStore{}, Config{
		Issuer:         oidc.server.URL,
		DiscoveryURL:   oidc.server.URL + "/.well-known/openid-configuration",
		ModelsEndpoint: oidc.server.URL + "/v1/models",
		HTTPClient:     oidc.server.Client(),
		PreferredPort:  0,
	})
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	defer mgr.Close()

	remoteSnap, err := mgr.PublicState(context.Background(), false)
	if err != nil {
		t.Fatalf("PublicState remote: %v", err)
	}
	if remoteSnap.LoopbackRequest || !remoteSnap.CanStartOAuth || remoteSnap.StartBlockReason != "" {
		t.Fatalf("unexpected remote PublicState: %+v", remoteSnap)
	}

	flow, err := mgr.StartFlow(context.Background(), StartFlowOptions{
		Mode:      FlowModeNewAccount,
		Label:     "Remote VPS",
		OpenLocal: false,
	})
	if err != nil {
		t.Fatalf("StartFlow: %v", err)
	}
	if !flow.ManualRequired || flow.BrowserOpened {
		t.Fatalf("expected ManualRequired=true BrowserOpened=false, got %+v", flow)
	}

	u, _ := url.Parse(flow.AuthorizeURL)
	state := u.Query().Get("state")
	nonce := u.Query().Get("nonce")

	// Reject empty, authorize URL, missing state, wrong state, and missing code without killing the pending flow.
	for _, bad := range []struct {
		raw  string
		code string
	}{
		{"", "missing_callback_url"},
		{flow.AuthorizeURL, "authorize_url_pasted"},
		{"http://127.0.0.1:1455/auth/callback?code=c1", "missing_state"},
		{"http://127.0.0.1:1455/auth/callback?code=c1&state=wrong-state&client_id=oaiapp_m1", "state_mismatch"},
		{"http://127.0.0.1:1455/auth/callback?state=" + url.QueryEscape(state), "missing_code"},
		{"https://evil.example/other?code=c1&state=" + url.QueryEscape(state), "invalid_callback_url"},
	} {
		_, err := mgr.CompleteFlowCallback(context.Background(), flow.FlowID, bad.raw)
		var oauthErr *Error
		if !errors.As(err, &oauthErr) || oauthErr.Code != bad.code {
			t.Fatalf("raw=%q: got err=%v, want code=%s", bad.raw, err, bad.code)
		}
		if snap, ok := mgr.FlowStatus(context.Background(), flow.FlowID); !ok || snap.Status != FlowStatusPending {
			t.Fatalf("expected flow to stay pending after %s, got %+v", bad.code, snap)
		}
	}

	// Scheme-less 127.0.0.1 callback URL completes the flow cleanly.
	testNonceStore.Store("oaiapp_manual_1", nonce)
	cbNoScheme := "127.0.0.1:1455/auth/callback?code=code-manual&state=" + url.QueryEscape(state) + "&client_id=oaiapp_manual_1"
	done, err := mgr.CompleteFlowCallback(context.Background(), flow.FlowID, cbNoScheme)
	if err != nil {
		t.Fatalf("CompleteFlowCallback: %v", err)
	}
	if done.Status != FlowStatusCompleted || done.Account == nil || done.Account.ClientID != "oaiapp_manual_1" {
		t.Fatalf("unexpected completed flow: %+v", done)
	}

	// Repeated submission on completed flow is idempotent.
	again, err := mgr.CompleteFlowCallback(context.Background(), flow.FlowID, cbNoScheme)
	if err != nil || again.Status != FlowStatusCompleted {
		t.Fatalf("expected idempotent completed snapshot, got %+v err=%v", again, err)
	}

	// Query-only callback with access_denied transitions pending flow to failed.
	flow2, err := mgr.StartFlow(context.Background(), StartFlowOptions{Mode: FlowModeNewAccount})
	if err != nil {
		t.Fatalf("StartFlow 2: %v", err)
	}
	u2, _ := url.Parse(flow2.AuthorizeURL)
	failed, err := mgr.CompleteFlowCallback(context.Background(), flow2.FlowID, "?error=access_denied&state="+url.QueryEscape(u2.Query().Get("state")))
	if err != nil {
		t.Fatalf("CompleteFlowCallback access_denied: %v", err)
	}
	if failed.Status != FlowStatusFailed || failed.ErrorCode != "access_denied" {
		t.Fatalf("expected failed access_denied snapshot, got %+v", failed)
	}
}
