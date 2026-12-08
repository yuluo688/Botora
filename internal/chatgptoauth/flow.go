package chatgptoauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"botora/internal/i18n"
)

const flowTTL = 10 * time.Minute

type oauthFlow struct {
	id             string
	mode           string
	accountID      string
	label          string
	locale         i18n.Locale
	clientID       string
	hostID         string
	redirectURI    string
	authorizeURL   string
	launchURL      string
	browserOpened  bool
	manualRequired bool
	state          string
	nonce          string
	codeVerifier   string
	promptConsent  bool
	status         string
	errorCode      string
	errorMessage   string
	account        *PublicAccount
	expiresAt      time.Time
	listener       net.Listener
	server         *http.Server
	expiryTimer    *time.Timer
	callbackCancel context.CancelFunc
	mu             sync.Mutex
	completedOnce  bool
	done           chan struct{}
}

// StartFlow initiates an official OAuth 2.0 + PKCE dynamic client registration or
// returning-account reauthorization flow on a local 127.0.0.1/auth/callback server.
func (m *Manager) StartFlow(ctx context.Context, opts StartFlowOptions) (PublicFlow, error) {
	mode := strings.TrimSpace(opts.Mode)
	if mode == "" {
		mode = FlowModeNewAccount
	}
	switch mode {
	case FlowModeNewAccount, FlowModeReauthorize, FlowModeEnablePlan:
	default:
		return PublicFlow{}, errors.New("不支持的 ChatGPT OAuth 授权模式")
	}

	doc, err := m.discover(ctx)
	if err != nil {
		return PublicFlow{}, err
	}

	m.flowStart.Lock()
	defer m.flowStart.Unlock()
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return PublicFlow{}, context.Canceled
	}
	if err := m.loadLocked(ctx); err != nil {
		m.mu.Unlock()
		return PublicFlow{}, err
	}
	if err := m.ensureHostIDLocked(ctx); err != nil {
		m.mu.Unlock()
		return PublicFlow{}, err
	}
	hostID := m.state.HostID

	var existing *Account
	if mode == FlowModeReauthorize || mode == FlowModeEnablePlan {
		for i := range m.state.Accounts {
			if m.state.Accounts[i].ID == opts.AccountID {
				cp := m.state.Accounts[i]
				existing = &cp
				break
			}
		}
		if existing == nil || strings.TrimSpace(existing.ClientID) == "" || existing.ClientID == DynamicAgentClientID {
			m.mu.Unlock()
			return PublicFlow{}, &Error{Code: "account_not_found", Message: "未找到可重新授权的 ChatGPT 账号注册记录"}
		}
	}

	// Close any previous still-pending flow so preferred loopback port 1455 is freed.
	var stale []*oauthFlow
	for _, f := range m.flows {
		if f.cancel("superseded", "已启动新的授权流程") {
			stale = append(stale, f)
		}
	}
	m.mu.Unlock()
	for _, f := range stale {
		f.closeListener()
	}

	ln, port, err := listenLoopbackCallback(m.cfg.PreferredPort)
	if err != nil {
		return PublicFlow{}, fmt.Errorf("无法启动本机 OAuth 回调监听: %w", err)
	}
	redirectURI := fmt.Sprintf("http://127.0.0.1:%d/auth/callback", port)

	state, err := randomURLToken(32)
	if err != nil {
		_ = ln.Close()
		return PublicFlow{}, err
	}
	nonce, err := randomURLToken(32)
	if err != nil {
		_ = ln.Close()
		return PublicFlow{}, err
	}
	verifier, err := randomURLToken(48)
	if err != nil {
		_ = ln.Close()
		return PublicFlow{}, err
	}
	flowID, err := randomHexID("flow_", 8)
	if err != nil {
		_ = ln.Close()
		return PublicFlow{}, err
	}
	challenge := pkceChallengeS256(verifier)

	params := url.Values{}
	params.Set("response_type", "code")
	params.Set("redirect_uri", redirectURI)
	params.Set("scope", RequestedScopes)
	params.Set("resource", DefaultResource)
	params.Set("state", state)
	params.Set("nonce", nonce)
	params.Set("code_challenge_method", "S256")
	params.Set("code_challenge", challenge)
	params.Set("ext_agent_host_id", hostID)

	clientID := DynamicAgentClientID
	accountID := ""
	label := strings.TrimSpace(opts.Label)
	if mode == FlowModeNewAccount {
		params.Set("client_id", DynamicAgentClientID)
		params.Set("agent_name_hint", m.cfg.AgentNameHint)
	} else {
		clientID = existing.ClientID
		accountID = existing.ID
		params.Set("client_id", clientID)
		if existing.Email != "" {
			params.Set("login_hint", existing.Email)
		}
		if mode == FlowModeEnablePlan {
			params.Set("prompt", "consent")
		}
	}

	// Never embed id_token_hint in manualURL returned to the frontend or logs.
	manualAuthURL := doc.AuthorizationEndpoint + "?" + params.Encode()
	launchURL := manualAuthURL
	if existing != nil && existing.IDToken != "" && existing.Status != StatusSignedOut {
		launchParams := cloneURLValues(params)
		launchParams.Set("id_token_hint", existing.IDToken)
		launchURL = doc.AuthorizationEndpoint + "?" + launchParams.Encode()
	}

	now := m.cfg.Clock()
	flowLoc := opts.Locale
	if flowLoc == "" {
		flowLoc = i18n.FromContext(ctx)
	}
	flow := &oauthFlow{
		id:            flowID,
		mode:          mode,
		accountID:     accountID,
		label:         label,
		locale:        flowLoc,
		clientID:      clientID,
		hostID:        hostID,
		redirectURI:   redirectURI,
		authorizeURL:  manualAuthURL,
		launchURL:     launchURL,
		state:         state,
		nonce:         nonce,
		codeVerifier:  verifier,
		promptConsent: mode == FlowModeEnablePlan,
		status:        FlowStatusPending,
		expiresAt:     now.Add(flowTTL),
		listener:      ln,
		done:          make(chan struct{}),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/auth/callback", func(w http.ResponseWriter, r *http.Request) {
		m.handleCallback(flow, doc, w, r)
	})
	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	flow.server = srv

	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		_ = ln.Close()
		return PublicFlow{}, context.Canceled
	}
	// Prune older completed/expired flows to keep memory tiny.
	for id, old := range m.flows {
		if id != flowID && !old.isPending(now) && len(m.flows) > 8 {
			delete(m.flows, id)
		}
	}
	flow.mu.Lock()
	flow.expiryTimer = time.AfterFunc(flowTTL, func() {
		flow.mu.Lock()
		expired := flow.status == FlowStatusPending
		if expired {
			flow.status = FlowStatusExpired
			flow.errorCode = "flow_expired"
			flow.errorMessage = "授权等待已超时，请重新发起 ChatGPT 登录"
			closeDoneLocked(flow)
		}
		flow.mu.Unlock()
		if expired {
			flow.closeListener()
		}
	})
	flow.mu.Unlock()
	m.flows[flowID] = flow
	m.latestID = flowID
	m.mu.Unlock()
	go func() { _ = srv.Serve(ln) }()

	if opts.OpenLocal && m.cfg.DesktopBrowserSupported() {
		if err := m.cfg.OpenBrowser(ctx, flow.launchURL); err == nil {
			flow.mu.Lock()
			flow.browserOpened = true
			flow.mu.Unlock()
		} else {
			flow.mu.Lock()
			flow.manualRequired = true
			flow.mu.Unlock()
		}
	} else {
		flow.mu.Lock()
		flow.manualRequired = true
		flow.mu.Unlock()
	}

	return flow.publicSnapshot(now), nil
}

// FlowStatus returns current state of flowID.
func (m *Manager) FlowStatus(_ context.Context, flowID string) (PublicFlow, bool) {
	m.mu.Lock()
	f, ok := m.flows[flowID]
	m.mu.Unlock()
	if !ok {
		return PublicFlow{}, false
	}
	return f.publicSnapshot(m.cfg.Clock()), true
}

// WaitFlow blocks until flow finishes, ctx cancels, or flow expires. Intended for CLI/tests.
func (m *Manager) WaitFlow(ctx context.Context, flowID string) (PublicFlow, error) {
	m.mu.Lock()
	f, ok := m.flows[flowID]
	m.mu.Unlock()
	if !ok {
		return PublicFlow{}, errors.New("未找到指定的 OAuth 授权流程")
	}
	select {
	case <-f.done:
		return f.publicSnapshot(m.cfg.Clock()), nil
	case <-ctx.Done():
		return f.publicSnapshot(m.cfg.Clock()), ctx.Err()
	}
}

// CancelFlow aborts a pending OAuth flow and stops its loopback callback listener.
func (m *Manager) CancelFlow(_ context.Context, flowID string) (PublicFlow, bool) {
	m.mu.Lock()
	f, ok := m.flows[flowID]
	m.mu.Unlock()
	if !ok {
		return PublicFlow{}, false
	}
	f.cancel("cancelled", "已取消 ChatGPT 登录授权")
	f.closeListener()
	return f.publicSnapshot(m.cfg.Clock()), true
}

// CompleteFlowCallback completes a pending OAuth flow using a callback URL (or query string)
// manually pasted from a remote browser after OpenAI redirected to 127.0.0.1/auth/callback.
func (m *Manager) CompleteFlowCallback(ctx context.Context, flowID, rawCallback string) (PublicFlow, error) {
	q, err := parseManualCallbackQuery(rawCallback)
	if err != nil {
		return PublicFlow{}, err
	}

	m.mu.Lock()
	flow, ok := m.flows[flowID]
	m.mu.Unlock()
	if !ok {
		return PublicFlow{}, &Error{Code: "flow_not_found", Message: "授权流程不存在或已结束"}
	}

	gotState := strings.TrimSpace(q.Get("state"))
	flow.mu.Lock()
	if gotState == "" {
		flow.mu.Unlock()
		return PublicFlow{}, &Error{Code: "missing_state", Message: "回调链接缺少 state 参数，请复制浏览器跳转后的完整回调地址"}
	}
	if subtle.ConstantTimeCompare([]byte(gotState), []byte(flow.state)) != 1 {
		flow.mu.Unlock()
		return PublicFlow{}, &Error{Code: "state_mismatch", Message: "回调链接中的授权状态（state）与当前登录流程不匹配，请确认复制的是本次跳转后的完整地址。"}
	}
	now := m.cfg.Clock()
	if flow.completedOnce || flow.status != FlowStatusPending {
		snap := flow.publicSnapshotLocked(now)
		flow.mu.Unlock()
		if snap.Status == FlowStatusCompleted || (flow.completedOnce && snap.Status == FlowStatusPending) {
			return snap, nil
		}
		if snap.Status == FlowStatusExpired {
			return PublicFlow{}, &Error{Code: "flow_expired", Message: "授权等待已超时，请重新发起 ChatGPT 登录"}
		}
		return PublicFlow{}, &Error{Code: "flow_ended", Message: "授权流程不存在或已结束"}
	}
	if !now.Before(flow.expiresAt) {
		flow.status = FlowStatusExpired
		flow.errorCode = "flow_expired"
		flow.errorMessage = "授权等待已超时，请重新发起 ChatGPT 登录"
		closeDoneLocked(flow)
		flow.mu.Unlock()
		go flow.closeListener()
		return PublicFlow{}, &Error{Code: "flow_expired", Message: "授权等待已超时，请重新发起 ChatGPT 登录"}
	}
	if strings.TrimSpace(q.Get("error")) == "" && strings.TrimSpace(q.Get("code")) == "" {
		flow.mu.Unlock()
		return PublicFlow{}, &Error{Code: "missing_code", Message: "回调链接缺少授权码（code），请复制浏览器跳转后的完整回调地址"}
	}
	flow.mu.Unlock()

	base := m.baseCtx
	if ctx != nil {
		base = ctx
	}
	doc, err := m.discover(base)
	if err != nil {
		return PublicFlow{}, err
	}

	flow.mu.Lock()
	if flow.completedOnce || flow.status != FlowStatusPending {
		snap := flow.publicSnapshotLocked(m.cfg.Clock())
		flow.mu.Unlock()
		if snap.Status == FlowStatusCompleted || (flow.completedOnce && snap.Status == FlowStatusPending) {
			return snap, nil
		}
		if snap.Status == FlowStatusExpired {
			return PublicFlow{}, &Error{Code: "flow_expired", Message: "授权等待已超时，请重新发起 ChatGPT 登录"}
		}
		return PublicFlow{}, &Error{Code: "flow_ended", Message: "授权流程不存在或已结束"}
	}
	flow.completedOnce = true
	reqCtx, cancel := context.WithTimeout(base, oauthHTTPTimeout)
	flow.callbackCancel = cancel
	flow.mu.Unlock()
	defer cancel()
	defer func() {
		go flow.closeListener()
	}()

	_, _, errCode, errMsg := m.finishCallbackExchange(reqCtx, flow, doc, q)
	if errCode != "" {
		flow.failPending(errCode, errMsg)
	}
	return flow.publicSnapshot(m.cfg.Clock()), nil
}

func (m *Manager) handleCallback(flow *oauthFlow, doc discoveryDoc, w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet || r.URL.Path != "/auth/callback" {
		http.NotFound(w, r)
		return
	}
	q := r.URL.Query()
	gotState := q.Get("state")

	loc := flow.locale
	if loc == "" {
		loc = i18n.FromRequest(r)
	}
	flow.mu.Lock()
	if subtle.ConstantTimeCompare([]byte(gotState), []byte(flow.state)) != 1 {
		flow.mu.Unlock()
		writeCallbackHTML(w, loc, http.StatusBadRequest, false, "授权状态校验失败（state mismatch）", "请在 Botora 中重新发起登录。")
		return
	}
	if flow.completedOnce || flow.status != FlowStatusPending {
		snap := flow.publicSnapshotLocked(m.cfg.Clock())
		flow.mu.Unlock()
		if snap.Status == FlowStatusCompleted {
			writeCallbackHTML(w, loc, http.StatusOK, true, "ChatGPT 登录成功", "授权已完成，您可以关闭此页面并返回 Botora。")
		} else {
			writeCallbackHTML(w, loc, http.StatusBadRequest, false, "授权流程已结束", snap.ErrorMessage)
		}
		return
	}
	flow.completedOnce = true
	reqCtx, cancel := context.WithTimeout(m.baseCtx, oauthHTTPTimeout)
	flow.callbackCancel = cancel
	flow.mu.Unlock()
	defer cancel()

	defer func() {
		go flow.closeListener()
	}()

	acctPub, httpStatus, errCode, errMsg := m.finishCallbackExchange(reqCtx, flow, doc, q)
	if errCode != "" {
		msg := flow.failPending(errCode, errMsg)
		writeCallbackHTML(w, loc, httpStatus, false, "ChatGPT 授权未完成", msg)
		return
	}

	if !acctPub.PlanUsageEnabled {
		writeCallbackHTML(w, loc, http.StatusOK, true, "身份已登录，但未启用 ChatGPT 套餐额度", "已保存账号登录状态，但未授予 chatgpt.tokens.use.direct 权限。请返回 Botora 点击“启用套餐额度”。")
		return
	}
	writeCallbackHTML(w, loc, http.StatusOK, true, "ChatGPT 登录成功", "授权已完成且套餐权限已验证，您可以关闭此页面并返回 Botora。")
}

func (m *Manager) finishCallbackExchange(reqCtx context.Context, flow *oauthFlow, doc discoveryDoc, q url.Values) (PublicAccount, int, string, string) {
	if oauthErr := strings.TrimSpace(q.Get("error")); oauthErr != "" {
		if oauthErr == "access_denied" {
			return PublicAccount{}, http.StatusOK, oauthErr, "授权已被取消或未授予权限。"
		}
		return PublicAccount{}, http.StatusBadRequest, oauthErr, "OpenAI 返回授权错误，请在 Botora 中重试。"
	}

	code := strings.TrimSpace(q.Get("code"))
	if code == "" {
		return PublicAccount{}, http.StatusBadRequest, "missing_code", "回调缺少授权码（code），请重新授权。"
	}

	cbClientID := strings.TrimSpace(q.Get("client_id"))
	effectiveClientID := flow.clientID
	if flow.mode == FlowModeNewAccount {
		if cbClientID == "" || cbClientID == DynamicAgentClientID {
			return PublicAccount{}, http.StatusBadRequest, "missing_client_id", "注册回调未返回有效的新客户端 ID，无法完成登记。"
		}
		effectiveClientID = cbClientID
	} else if cbClientID != "" && cbClientID != flow.clientID {
		return PublicAccount{}, http.StatusBadRequest, "client_id_mismatch", "回调返回的客户端 ID 与原账号不一致，已拒绝覆盖原注册。"
	}

	tokResp, errCode, err := m.exchangeAuthorizationCode(reqCtx, doc.TokenEndpoint, effectiveClientID, code, flow.codeVerifier, flow.redirectURI)
	if err != nil {
		msg := "换取访问令牌失败，请重新发起授权。"
		if errCode == "invalid_grant" {
			msg = "授权码已失效或已使用（invalid_grant），请重新发起授权。"
		}
		return PublicAccount{}, http.StatusBadRequest, errCode, msg
	}
	if strings.TrimSpace(tokResp.IDToken) == "" {
		return PublicAccount{}, http.StatusBadRequest, "missing_id_token", "令牌响应缺少 ID Token，无法验证账号身份。"
	}

	id, err := m.verifyIDToken(reqCtx, doc, tokResp.IDToken, effectiveClientID, flow.nonce, true)
	if err != nil {
		return PublicAccount{}, http.StatusBadRequest, "invalid_id_token", "ID Token 校验失败：" + err.Error()
	}

	acctPub, saveErrCode, saveErr := m.completeAuthorization(reqCtx, flow, doc, effectiveClientID, id, tokResp)
	if saveErr != nil {
		return PublicAccount{}, http.StatusBadRequest, saveErrCode, saveErr.Error()
	}
	return acctPub, http.StatusOK, "", ""
}

func (f *oauthFlow) failPending(code, msg string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.status == FlowStatusPending {
		f.status = FlowStatusFailed
		f.errorCode = code
		f.errorMessage = msg
		closeDoneLocked(f)
		return msg
	}
	return f.errorMessage
}

func parseManualCallbackQuery(raw string) (url.Values, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, &Error{Code: "missing_callback_url", Message: "请粘贴授权完成后浏览器地址栏中的回调链接"}
	}
	candidate := trimmed
	if !strings.Contains(candidate, "://") {
		lower := strings.ToLower(candidate)
		if strings.HasPrefix(lower, "127.0.0.1") || strings.HasPrefix(lower, "localhost") || strings.HasPrefix(lower, "[::1]") {
			candidate = "http://" + candidate
		}
	}
	if strings.Contains(candidate, "://") {
		parsed, err := url.Parse(candidate)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
			return nil, &Error{Code: "invalid_callback_url", Message: "回调链接格式无效，请粘贴完整的 http://127.0.0.1:.../auth/callback?... 链接"}
		}
		q := parsed.Query()
		if parsed.Path == "/api/accounts/authorize" || q.Get("code_challenge") != "" || q.Get("response_type") == "code" {
			return nil, &Error{Code: "authorize_url_pasted", Message: "这是登录授权页链接，不是回调地址。请在浏览器完成登录后，复制跳转后地址栏中的回调链接。"}
		}
		if parsed.Path != "" && parsed.Path != "/auth/callback" {
			return nil, &Error{Code: "invalid_callback_url", Message: "回调链接路径应为 /auth/callback，请复制浏览器跳转后的完整地址"}
		}
		return q, nil
	}
	if idx := strings.IndexByte(candidate, '?'); idx >= 0 {
		pathPart := candidate[:idx]
		if pathPart != "" && pathPart != "/auth/callback" && pathPart != "auth/callback" {
			return nil, &Error{Code: "invalid_callback_url", Message: "回调链接路径应为 /auth/callback，请复制浏览器跳转后的完整地址"}
		}
		candidate = candidate[idx+1:]
	}
	if idx := strings.IndexByte(candidate, '#'); idx >= 0 {
		candidate = candidate[:idx]
	}
	q, err := url.ParseQuery(candidate)
	if err != nil {
		return nil, &Error{Code: "invalid_callback_url", Message: "回调链接格式无效，请粘贴完整的 http://127.0.0.1:.../auth/callback?... 链接"}
	}
	if q.Get("code_challenge") != "" || q.Get("response_type") == "code" {
		return nil, &Error{Code: "authorize_url_pasted", Message: "这是登录授权页链接，不是回调地址。请在浏览器完成登录后，复制跳转后地址栏中的回调链接。"}
	}
	return q, nil
}

func listenLoopbackCallback(preferredPort int) (net.Listener, int, error) {
	if preferredPort > 0 {
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", preferredPort))
		if err == nil {
			return ln, ln.Addr().(*net.TCPAddr).Port, nil
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, 0, err
	}
	return ln, ln.Addr().(*net.TCPAddr).Port, nil
}

func (f *oauthFlow) closeListener() {
	f.mu.Lock()
	srv := f.server
	ln := f.listener
	f.server = nil
	f.listener = nil
	f.mu.Unlock()
	if srv != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = srv.Shutdown(ctx)
		cancel()
	}
	if ln != nil {
		_ = ln.Close()
	}
}

func (f *oauthFlow) cancel(code, message string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.status != FlowStatusPending {
		return false
	}
	f.status, f.errorCode, f.errorMessage = FlowStatusCancelled, code, message
	closeDoneLocked(f)
	return true
}

func closeDoneLocked(f *oauthFlow) {
	if f.callbackCancel != nil {
		f.callbackCancel()
		f.callbackCancel = nil
	}
	if f.expiryTimer != nil {
		f.expiryTimer.Stop()
		f.expiryTimer = nil
	}
	select {
	case <-f.done:
	default:
		close(f.done)
	}
}

func (f *oauthFlow) isPending(now time.Time) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status == FlowStatusPending && now.Before(f.expiresAt)
}

func (f *oauthFlow) publicSnapshot(now time.Time) PublicFlow {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.publicSnapshotLocked(now)
}

func (f *oauthFlow) publicSnapshotLocked(now time.Time) PublicFlow {
	status := f.status
	errCode := f.errorCode
	errMsg := f.errorMessage
	if status == FlowStatusPending && !now.Before(f.expiresAt) {
		status = FlowStatusExpired
		errCode = "flow_expired"
		errMsg = "授权等待已超时，请重新发起 ChatGPT 登录"
	}
	var acct *PublicAccount
	if f.account != nil {
		cp := *f.account
		acct = &cp
	}
	return PublicFlow{
		FlowID:         f.id,
		Mode:           f.mode,
		AccountID:      f.accountID,
		RedirectURI:    f.redirectURI,
		AuthorizeURL:   f.authorizeURL,
		BrowserOpened:  f.browserOpened,
		ManualRequired: f.manualRequired,
		Status:         status,
		ErrorCode:      errCode,
		ErrorMessage:   errMsg,
		Account:        acct,
		ExpiresAt:      f.expiresAt.UTC().Format(time.RFC3339),
	}
}

func writeCallbackHTML(w http.ResponseWriter, loc i18n.Locale, statusCode int, ok bool, title, body string) {
	if loc == "" {
		loc = i18n.ZhCN
	}
	title = i18n.Localize(loc, title)
	body = i18n.Localize(loc, body)
	closeLabel := i18n.Tr(loc, "关闭此页面")
	closeHint := i18n.Tr(loc, "若浏览器未自动关闭标签页，请按 Ctrl+W 或手动关闭并返回 Botora。")
	nonce, _ := randomURLToken(16)
	csp := "default-src 'none'; style-src 'unsafe-inline'"
	if nonce != "" {
		csp += "; script-src 'nonce-" + nonce + "'"
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", csp)
	w.WriteHeader(statusCode)
	badgeColor := "#536B93"
	badgeText := i18n.Tr(loc, "授权完成")
	if !ok {
		badgeColor = "#C94A4A"
		badgeText = i18n.Tr(loc, "授权未完成")
	}
	_, _ = fmt.Fprintf(w, `<!doctype html>
<html lang="%s">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="referrer" content="no-referrer">
<title>%s - Botora</title>
<style>
:root{color-scheme:light dark;--bg:#F4F8F7;--card:#FFFFFF;--border:#DFE5E3;--ink:#1F2735;--muted:#505B6E;--btn:#536B93;--btn-ink:#FFFFFF;--btn-hover:#43597D;--shadow:0 12px 32px rgba(24,39,75,.06);}
@media (prefers-color-scheme:dark){:root{--bg:#131614;--card:#191D19;--border:#343E35;--ink:#F2F4ED;--muted:#BBC4B9;--btn:#D0FDA2;--btn-ink:#182315;--btn-hover:#DDFFBC;--shadow:0 18px 48px rgba(0,0,0,.42);}}
body{margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;background:var(--bg);color:var(--ink);font-family:-apple-system,BlinkMacSystemFont,"Segoe UI",Roboto,sans-serif;padding:24px;box-sizing:border-box;}
.card{max-width:440px;width:100%%;background:var(--card);border:1px solid var(--border);border-radius:18px;padding:28px;box-shadow:var(--shadow);}
.badge{display:inline-block;padding:4px 10px;border-radius:999px;font-size:12px;font-weight:600;color:#fff;background:%s;margin-bottom:14px;}
h1{margin:0 0 10px;font-size:20px;line-height:1.35;}
p{margin:0;font-size:14px;line-height:1.6;color:var(--muted);}
.actions{margin-top:20px;display:flex;flex-direction:column;align-items:flex-start;gap:10px;}
.close-btn{appearance:none;border:0;border-radius:10px;padding:10px 18px;font:600 14px/1.2 inherit;color:var(--btn-ink);background:var(--btn);cursor:pointer;transition:background-color .15s ease;}
.close-btn:hover{background:var(--btn-hover);}
.close-hint{font-size:12px;color:var(--muted);}
</style>
</head>
<body>
<main class="card">
<span class="badge">%s</span>
<h1>%s</h1>
<p>%s</p>
<div class="actions">
<button type="button" id="close-window-btn" class="close-btn">%s</button>
<p id="close-fallback" class="close-hint" hidden>%s</p>
</div>
</main>
<script nonce="%s">
(function(){
  var btn=document.getElementById('close-window-btn');
  var hint=document.getElementById('close-fallback');
  if(!btn)return;
  btn.addEventListener('click',function(){
    window.close();
    setTimeout(function(){if(!window.closed&&hint)hint.hidden=false;},120);
  });
})();
</script>
</body>
</html>`,
		html.EscapeString(string(loc)),
		html.EscapeString(title),
		badgeColor,
		html.EscapeString(badgeText),
		html.EscapeString(title),
		html.EscapeString(body),
		html.EscapeString(closeLabel),
		html.EscapeString(closeHint),
		html.EscapeString(nonce),
	)
}

func randomURLToken(numBytes int) (string, error) {
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func pkceChallengeS256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func cloneURLValues(v url.Values) url.Values {
	out := make(url.Values, len(v))
	for k, vals := range v {
		out[k] = slices.Clone(vals)
	}
	return out
}
