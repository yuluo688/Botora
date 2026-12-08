package httpapi

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"botora/internal/appsettings"
	"botora/internal/chatgptoauth"
	"botora/internal/provider"
	"botora/internal/tasks"
	"botora/internal/teststore"
)

type httpOAuthFakeUpstream struct {
	server        *httptest.Server
	key           *rsa.PrivateKey
	mu            sync.Mutex
	seenAuth      []string
	capturedBody  map[string]any
	nonces        sync.Map
	responsesCall atomic.Int32
}

func newHTTPOAuthFakeUpstream(t *testing.T) *httpOAuthFakeUpstream {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa key: %v", err)
	}
	u := &httpOAuthFakeUpstream{key: priv}
	u.server = httptest.NewServer(http.HandlerFunc(u.serveHTTP))
	t.Cleanup(u.server.Close)
	return u
}

func (u *httpOAuthFakeUpstream) serveHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/.well-known/openid-configuration":
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                u.server.URL,
			"authorization_endpoint":                u.server.URL + "/api/accounts/authorize",
			"token_endpoint":                        u.server.URL + "/api/accounts/oauth/token",
			"revocation_endpoint":                   u.server.URL + "/api/accounts/oauth/revoke",
			"jwks_uri":                              u.server.URL + "/.well-known/jwks.json",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	case "/.well-known/jwks.json":
		eBytes := big.NewInt(int64(u.key.E)).Bytes()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"keys": []map[string]any{{
				"kty": "RSA",
				"use": "sig",
				"alg": "RS256",
				"kid": "k1",
				"n":   base64.RawURLEncoding.EncodeToString(u.key.N.Bytes()),
				"e":   base64.RawURLEncoding.EncodeToString(eBytes),
			}},
		})
	case "/api/accounts/oauth/token":
		_ = r.ParseForm()
		clientID := r.PostForm.Get("client_id")
		nonce := ""
		if v, ok := u.nonces.Load(clientID); ok {
			nonce, _ = v.(string)
		}
		now := time.Now()
		hdr, _ := json.Marshal(map[string]string{"alg": "RS256", "kid": "k1"})
		claims, _ := json.Marshal(map[string]any{
			"iss":   u.server.URL,
			"aud":   clientID,
			"sub":   "sub-http-1",
			"email": "pro@example.com",
			"nonce": nonce,
			"iat":   now.Unix(),
			"nbf":   now.Unix(),
			"exp":   now.Add(time.Hour).Unix(),
		})
		signingInput := base64.RawURLEncoding.EncodeToString(hdr) + "." + base64.RawURLEncoding.EncodeToString(claims)
		sum := sha256.Sum256([]byte(signingInput))
		sig, _ := rsa.SignPKCS1v15(rand.Reader, u.key, crypto.SHA256, sum[:])
		idTok := signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)

		access := "access-http-1"
		if r.PostForm.Get("grant_type") == "refresh_token" {
			access = "access-http-refreshed"
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  access,
			"refresh_token": "refresh-http-1",
			"id_token":      idTok,
			"token_type":    "Bearer",
			"expires_in":    3600,
			"scope":         chatgptoauth.RequestedScopes,
		})
	case "/api/accounts/oauth/revoke":
		w.WriteHeader(http.StatusOK)
	case "/v1/models":
		_, _ = w.Write([]byte(`{"models":[{"slug":"gpt-5.3-codex","display_name":"GPT-5.3 Codex","visibility":"list"},{"slug":"hidden","visibility":"hide"}]}`))
	case "/v1/responses":
		u.mu.Lock()
		u.seenAuth = append(u.seenAuth, r.Header.Get("Authorization"))
		if r.Header.Get("Authorization") == "Bearer access-http-1" && u.responsesCall.Add(1) == 1 {
			u.mu.Unlock()
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"code":"invalid_token"}}`))
			return
		}
		_ = json.NewDecoder(r.Body).Decode(&u.capturedBody)
		u.mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = fmt.Fprint(w, "event: response.output_text.delta\ndata: {\"delta\":\"来自ChatGPT套餐回复\"}\n\n")
		_, _ = fmt.Fprint(w, "event: response.completed\ndata: {\"response\":{\"status\":\"completed\",\"output\":[{\"type\":\"message\",\"role\":\"assistant\",\"content\":[{\"type\":\"output_text\",\"text\":\"来自ChatGPT套餐回复\"}]}]}}\n\n")
	default:
		http.NotFound(w, r)
	}
}

func TestChatGPTOAuthEndpointsLoopbackAndChatFlow(t *testing.T) {
	upstream := newHTTPOAuthFakeUpstream(t)
	dir := t.TempDir()
	db, err := teststore.OpenWithBot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	const origin = "http://127.0.0.1:8796"
	settings, opt, err := NewApplicationSettings(db, dir, origin, appsettings.Settings{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer settings.Close()

	// Replace manager with test-endpoint manager using the real encrypted ChatGPTOAuthStore.
	settings.chatgptOAuth.Close()
	var openBrowserCalls atomic.Int32
	settings.chatgptOAuth, err = chatgptoauth.NewManager(context.Background(), settings.vault.ChatGPTOAuthStore(), chatgptoauth.Config{
		Issuer:                  upstream.server.URL,
		DiscoveryURL:            upstream.server.URL + "/.well-known/openid-configuration",
		ModelsEndpoint:          upstream.server.URL + "/v1/models",
		HTTPClient:              upstream.server.Client(),
		PreferredPort:           0,
		DesktopBrowserSupported: func() bool { return true },
		OpenBrowser: func(context.Context, string) error {
			openBrowserCalls.Add(1)
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	settings.allowLoopbackOAuthEndpoint = true

	svc := tasks.New(t.Context(), db, nil, opt)
	defer svc.Close()
	h := NewApplication(db, svc, origin, "", settings, ApplicationOptions{
		AllowedOrigins: []string{"https://remote.example"},
	})

	// Setup password & session.
	w := webCall(h, "POST", origin, "/api/setup", `{"password":"Web1!Old","confirm_password":"Web1!Old"}`, nil, "")
	if w.Code != 201 {
		t.Fatalf("setup failed: %d %s", w.Code, w.Body.String())
	}
	session := w.Result().Cookies()[0]
	var setupResp struct{ CSRF string }
	_ = json.Unmarshal(w.Body.Bytes(), &setupResp)

	// Remote non-loopback origin can inspect state and start manual OAuth without opening host browser.
	remoteStateRes := webCall(h, "GET", "https://remote.example", "/api/settings/chatgpt-oauth", "", session, setupResp.CSRF)
	if remoteStateRes.Code != http.StatusOK {
		t.Fatalf("remote state failed: %d %s", remoteStateRes.Code, remoteStateRes.Body.String())
	}
	var remoteState chatgptoauth.PublicState
	_ = json.Unmarshal(remoteStateRes.Body.Bytes(), &remoteState)
	if remoteState.LoopbackRequest || !remoteState.CanStartOAuth || remoteState.StartBlockReason != "" {
		t.Fatalf("unexpected remote PublicState: %+v", remoteState)
	}

	// Ack welcome modal on loopback.
	ackRes := webCall(h, "POST", origin, "/api/settings/chatgpt-oauth/welcome-ack", `{}`, session, setupResp.CSRF)
	if ackRes.Code != 200 || !strings.Contains(ackRes.Body.String(), `"welcome_acked":true`) {
		t.Fatalf("welcome-ack failed: %d %s", ackRes.Code, ackRes.Body.String())
	}

	remoteStartRes := webCall(h, "POST", "https://remote.example", "/api/settings/chatgpt-oauth/flows", `{"mode":"new_account","label":"Remote Pro"}`, session, setupResp.CSRF)
	if remoteStartRes.Code != http.StatusOK {
		t.Fatalf("remote start flow failed: %d %s", remoteStartRes.Code, remoteStartRes.Body.String())
	}
	if openBrowserCalls.Load() != 0 {
		t.Fatalf("remote start must not launch host desktop browser, got %d calls", openBrowserCalls.Load())
	}
	var remoteFlow chatgptoauth.PublicFlow
	_ = json.Unmarshal(remoteStartRes.Body.Bytes(), &remoteFlow)
	if !remoteFlow.ManualRequired || remoteFlow.BrowserOpened {
		t.Fatalf("expected ManualRequired=true BrowserOpened=false on remote start, got %+v", remoteFlow)
	}
	ru, _ := url.Parse(remoteFlow.AuthorizeURL)
	upstream.nonces.Store("oaiapp_remote_1", ru.Query().Get("nonce"))

	// Invalid/mismatched state callback submission returns 400 and leaves flow pending.
	badCBBody, _ := json.Marshal(map[string]string{"callback_url": "http://127.0.0.1:1455/auth/callback?code=c_bad&state=wrong"})
	badCBRes := webCall(h, "POST", "https://remote.example", "/api/settings/chatgpt-oauth/flows/"+remoteFlow.FlowID+"/callback", string(badCBBody), session, setupResp.CSRF)
	if badCBRes.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 on state mismatch callback submit, got %d %s", badCBRes.Code, badCBRes.Body.String())
	}

	// Unknown flow returns 404.
	notFoundCB := webCall(h, "POST", "https://remote.example", "/api/settings/chatgpt-oauth/flows/flow_missing/callback", string(badCBBody), session, setupResp.CSRF)
	if notFoundCB.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown flow callback submit, got %d %s", notFoundCB.Code, notFoundCB.Body.String())
	}

	// Valid manual callback URL completes the remote OAuth flow cleanly without leaking tokens.
	goodCBURL := remoteFlow.RedirectURI + "?code=code-remote&state=" + url.QueryEscape(ru.Query().Get("state")) + "&client_id=oaiapp_remote_1"
	goodCBBody, _ := json.Marshal(map[string]string{"callback_url": goodCBURL})
	goodCBRes := webCall(h, "POST", "https://remote.example", "/api/settings/chatgpt-oauth/flows/"+remoteFlow.FlowID+"/callback", string(goodCBBody), session, setupResp.CSRF)
	if goodCBRes.Code != http.StatusOK || strings.Contains(goodCBRes.Body.String(), "access-http-1") || strings.Contains(goodCBRes.Body.String(), "refresh-http-1") {
		t.Fatalf("remote callback submit failed or leaked secrets: %d %s", goodCBRes.Code, goodCBRes.Body.String())
	}
	var doneRemoteFlow chatgptoauth.PublicFlow
	_ = json.Unmarshal(goodCBRes.Body.Bytes(), &doneRemoteFlow)
	if doneRemoteFlow.Status != chatgptoauth.FlowStatusCompleted || doneRemoteFlow.Account == nil {
		t.Fatalf("expected completed remote flow with account, got %+v", doneRemoteFlow)
	}

	// Start OAuth flow on loopback.
	startRes := webCall(h, "POST", origin, "/api/settings/chatgpt-oauth/flows", `{"mode":"new_account","label":"My Pro"}`, session, setupResp.CSRF)
	if startRes.Code != 200 {
		t.Fatalf("start flow failed: %d %s", startRes.Code, startRes.Body.String())
	}
	if openBrowserCalls.Load() != 1 {
		t.Fatalf("expected loopback start to open host browser once, got %d", openBrowserCalls.Load())
	}
	var flow chatgptoauth.PublicFlow
	_ = json.Unmarshal(startRes.Body.Bytes(), &flow)
	u, _ := url.Parse(flow.AuthorizeURL)
	upstream.nonces.Store("oaiapp_http_1", u.Query().Get("nonce"))

	cbResp, err := http.Get(flow.RedirectURI + "?code=code1&state=" + url.QueryEscape(u.Query().Get("state")) + "&client_id=oaiapp_http_1")
	if err != nil {
		t.Fatalf("callback GET: %v", err)
	}
	cbResp.Body.Close()

	// Flow completes with connected account and zero exposed tokens.
	statusRes := webCall(h, "GET", origin, "/api/settings/chatgpt-oauth/flows/"+flow.FlowID, "", session, setupResp.CSRF)
	if statusRes.Code != 200 || strings.Contains(statusRes.Body.String(), "access-http-1") || strings.Contains(statusRes.Body.String(), "refresh-http-1") {
		t.Fatalf("flow status invalid or leaked secrets: %d %s", statusRes.Code, statusRes.Body.String())
	}
	var doneFlow chatgptoauth.PublicFlow
	_ = json.Unmarshal(statusRes.Body.Bytes(), &doneFlow)
	if doneFlow.Status != chatgptoauth.FlowStatusCompleted || doneFlow.Account == nil {
		t.Fatalf("expected completed flow with account, got %+v", doneFlow)
	}
	accountID := doneFlow.Account.ID

	// Discover models dynamically.
	discRes := webCall(h, "POST", origin, "/api/settings/chatgpt-oauth/accounts/"+accountID+"/models", `{}`, session, setupResp.CSRF)
	if discRes.Code != 200 || !strings.Contains(discRes.Body.String(), "gpt-5.3-codex") {
		t.Fatalf("discover models failed: %d %s", discRes.Code, discRes.Body.String())
	}

	// Unofficial external endpoint must be rejected when not loopback-test.
	settings.allowLoopbackOAuthEndpoint = false
	badSavePayload, _ := json.Marshal(appsettings.Settings{
		Revision: 0,
		Providers: []appsettings.ModelProvider{{
			ID:             "p_bad",
			Name:           "Bad ChatGPT",
			AuthType:       provider.AuthTypeChatGPTOAuth,
			OAuthAccountID: accountID,
			Protocol:       "responses",
			Endpoint:       "https://evil.example/v1/responses",
			Models:         []appsettings.ProviderModel{{ID: "gpt-5.3-codex", DisplayName: "GPT-5.3 Codex"}},
		}},
	})
	badSaveRes := webCall(h, "PUT", origin, "/api/settings", string(badSavePayload), session, setupResp.CSRF)
	if badSaveRes.Code != 400 {
		t.Fatalf("expected 400 rejecting unofficial endpoint, got %d %s", badSaveRes.Code, badSaveRes.Body.String())
	}

	// Save valid provider pointing at upstream test Responses endpoint & bind bot b1 to it.
	settings.allowLoopbackOAuthEndpoint = true
	savePayload, _ := json.Marshal(appsettings.Settings{
		Revision: 0,
		Providers: []appsettings.ModelProvider{{
			ID:             "chatgpt_pro",
			Name:           "ChatGPT Pro",
			AuthType:       provider.AuthTypeChatGPTOAuth,
			OAuthAccountID: accountID,
			Protocol:       "responses",
			Endpoint:       upstream.server.URL + "/v1/responses",
			Models:         []appsettings.ProviderModel{{ID: "gpt-5.3-codex", DisplayName: "GPT-5.3 Codex"}},
		}},
	})
	saveRes := webCall(h, "PUT", origin, "/api/settings", string(savePayload), session, setupResp.CSRF)
	if saveRes.Code != 200 {
		t.Fatalf("save settings failed: %d %s", saveRes.Code, saveRes.Body.String())
	}
	if strings.Contains(saveRes.Body.String(), "access-http") || strings.Contains(saveRes.Body.String(), "refresh-http") {
		t.Fatalf("GET/PUT /settings leaked OAuth tokens!")
	}

	// Cannot delete in-use account.
	delConflict := webCall(h, "DELETE", origin, "/api/settings/chatgpt-oauth/accounts/"+accountID, "", session, setupResp.CSRF)
	if delConflict.Code != http.StatusConflict {
		t.Fatalf("expected 409 account_in_use when deleting bound account, got %d %s", delConflict.Code, delConflict.Body.String())
	}

	// Bind Bot b1 independently to ChatGPT OAuth model and send a message.
	bindRes := webCall(h, "PATCH", origin, "/api/bots/b1/ui", `{"model_provider_id":"chatgpt_pro","model_id":"gpt-5.3-codex"}`, session, setupResp.CSRF)
	if bindRes.Code != 200 {
		t.Fatalf("bind bot model failed: %d %s", bindRes.Code, bindRes.Body.String())
	}

	msgRes := webCall(h, "POST", origin, "/api/bots/b1/messages", `{"text":"你好","client_request_id":"req-cgo-1"}`, session, setupResp.CSRF)
	if msgRes.Code != 200 && msgRes.Code != 201 && msgRes.Code != 202 {
		t.Fatalf("submit message failed: %d %s", msgRes.Code, msgRes.Body.String())
	}
	var taskOut struct{ ID string }
	_ = json.Unmarshal(msgRes.Body.Bytes(), &taskOut)

	deadline := time.Now().Add(5 * time.Second)
	var finalStatus string
	for time.Now().Before(deadline) {
		taskRes := webCall(h, "GET", origin, "/api/tasks/"+taskOut.ID, "", session, setupResp.CSRF)
		var tr struct {
			State  string `json:"state"`
			Status string `json:"status"`
			Reply  string `json:"reply"`
		}
		_ = json.Unmarshal(taskRes.Body.Bytes(), &tr)
		s := tr.State
		if s == "" {
			s = tr.Status
		}
		if s == "succeeded" || s == "failed" {
			finalStatus = s
			if tr.Reply != "来自ChatGPT套餐回复" && s == "succeeded" {
				t.Fatalf("unexpected reply: %q", tr.Reply)
			}
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	if finalStatus != "succeeded" {
		t.Fatalf("expected task succeeded via ChatGPT OAuth Responses + 401 refresh, got state=%q", finalStatus)
	}
	upstream.mu.Lock()
	_, hasMaxOut := upstream.capturedBody["max_output_tokens"]
	instructions, _ := upstream.capturedBody["instructions"].(string)
	upstream.mu.Unlock()
	if hasMaxOut || instructions == "" {
		t.Fatalf("expected instructions set and max_output_tokens omitted, got hasMaxOut=%v instructions=%q", hasMaxOut, instructions)
	}

	// Logout clears tokens and marks signed_out.
	logoutRes := webCall(h, "POST", origin, "/api/settings/chatgpt-oauth/accounts/"+accountID+"/logout", `{}`, session, setupResp.CSRF)
	if logoutRes.Code != 200 || !strings.Contains(logoutRes.Body.String(), `"status":"signed_out"`) {
		t.Fatalf("logout failed: %d %s", logoutRes.Code, logoutRes.Body.String())
	}
}

func TestChatGPTOAuthHTTPStatusMapping(t *testing.T) {
	api := &API{}
	for _, tc := range []struct {
		name       string
		err        error
		wantStatus int
	}{
		{name: "account not found", err: &chatgptoauth.Error{Code: "account_not_found"}, wantStatus: http.StatusNotFound},
		{name: "invalid grant", err: &chatgptoauth.Error{Code: "invalid_grant", Err: provider.HTTPError{Status: http.StatusBadRequest}}, wantStatus: http.StatusBadRequest},
		{name: "oidc network", err: &chatgptoauth.Error{Code: "oidc_discovery_network", Err: provider.ErrConnection}, wantStatus: http.StatusBadGateway},
		{name: "token timeout", err: &chatgptoauth.Error{Code: "token_timeout", Err: provider.RequestTimeoutError{Stage: provider.StageSendRequest}}, wantStatus: http.StatusGatewayTimeout},
		{name: "jwks read error", err: &chatgptoauth.Error{Code: "jwks_read", Err: provider.ErrReadResponse}, wantStatus: http.StatusBadGateway},
		{name: "token invalid json", err: &chatgptoauth.Error{Code: "token_invalid_response", Err: provider.ErrInvalidResponse}, wantStatus: http.StatusBadGateway},
		{name: "token http 429", err: &chatgptoauth.Error{Code: "token_http", Err: provider.HTTPError{Status: http.StatusTooManyRequests}}, wantStatus: http.StatusTooManyRequests},
		{name: "token http 503", err: &chatgptoauth.Error{Code: "token_http", Err: provider.HTTPError{Status: http.StatusServiceUnavailable}}, wantStatus: http.StatusBadGateway},
		{name: "plain deadline exceeded", err: context.DeadlineExceeded, wantStatus: http.StatusGatewayTimeout},
		{name: "plain invalid response", err: errors.New("other"), wantStatus: http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/settings/chatgpt-oauth/flows", nil)
			rec := httptest.NewRecorder()
			api.writeChatGPTOAuthError(rec, req, "oauth_failed", tc.err)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body=%s)", rec.Code, tc.wantStatus, rec.Body.String())
			}
		})
	}
}
