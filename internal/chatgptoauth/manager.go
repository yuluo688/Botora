package chatgptoauth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"botora/internal/i18n"
	"botora/internal/platform"
	"botora/internal/provider"
)

const (
	flowTTL                     = 10 * time.Minute
	accessTokenRefreshWindow    = 60 * time.Second
	oauthHTTPTimeout            = 20 * time.Second
	discoveryDefaultTTL         = time.Hour
	jwksDefaultTTL              = time.Hour
	keepAliveDefaultInterval    = 5 * time.Minute
	keepAliveDefaultRefreshLead = 10 * time.Minute
	keepAliveMaxBackoff         = 30 * time.Minute
	maxOAuthResponseBytes       = 2 << 20
)

type discoveryDoc struct {
	Issuer                           string   `json:"issuer"`
	AuthorizationEndpoint            string   `json:"authorization_endpoint"`
	TokenEndpoint                    string   `json:"token_endpoint"`
	RevocationEndpoint               string   `json:"revocation_endpoint"`
	JWKSUri                          string   `json:"jwks_uri"`
	IDTokenSigningAlgValuesSupported []string `json:"id_token_signing_alg_values_supported"`
}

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

// Manager handles ChatGPT OAuth registrations, loopback PKCE login flows,
// JWKS validation, serialized multi-Bot token refresh, revocation, and model discovery.
type Manager struct {
	baseCtx context.Context
	store   VaultStore
	cfg     Config
	client  *http.Client

	mu        sync.Mutex
	loaded    bool
	state     vaultPayload
	refreshMu map[string]*sync.Mutex
	flows     map[string]*oauthFlow
	latestID  string
	closed    bool
	flowStart sync.Mutex

	discoveryMu    sync.Mutex
	discoveryCache *discoveryDoc
	discoveryUntil time.Time

	jwksMu    sync.Mutex
	jwksByKid map[string]*rsa.PublicKey
	jwksAll   []*rsa.PublicKey
	jwksUntil time.Time

	keepAliveMu     sync.Mutex
	keepAliveClosed bool
	keepAliveCancel context.CancelFunc
	keepAliveWG     sync.WaitGroup
}

// NewManager initializes a ChatGPT OAuth Manager backed by encrypted store.
func NewManager(baseCtx context.Context, store VaultStore, cfg Config) (*Manager, error) {
	if baseCtx == nil {
		baseCtx = context.Background()
	}
	if store == nil {
		return nil, errors.New("缺少 ChatGPT OAuth 凭据存储")
	}
	if strings.TrimSpace(cfg.Issuer) == "" {
		cfg.Issuer = DefaultIssuer
	}
	if strings.TrimSpace(cfg.DiscoveryURL) == "" {
		cfg.DiscoveryURL = DefaultDiscoveryURL
	}
	if strings.TrimSpace(cfg.ModelsEndpoint) == "" {
		cfg.ModelsEndpoint = provider.OpenAIModelsEndpoint
	}
	if strings.TrimSpace(cfg.AgentNameHint) == "" {
		cfg.AgentNameHint = DefaultAgentNameHint
	}
	if cfg.PreferredPort < 0 {
		cfg.PreferredPort = 0
	}
	if cfg.PreferredPort == 0 {
		cfg.PreferredPort = DefaultCallbackPort
	}
	if cfg.Clock == nil {
		cfg.Clock = time.Now
	}
	if cfg.KeepAliveInterval <= 0 {
		cfg.KeepAliveInterval = keepAliveDefaultInterval
	}
	if cfg.KeepAliveRefreshBefore <= 0 {
		cfg.KeepAliveRefreshBefore = keepAliveDefaultRefreshLead
	}
	if cfg.OpenBrowser == nil {
		cfg.OpenBrowser = platform.OpenBrowser
	}
	if cfg.DesktopBrowserSupported == nil {
		cfg.DesktopBrowserSupported = platform.DesktopBrowserSupported
	}
	client := cfg.HTTPClient
	if client == nil {
		client = provider.NewProxyHTTPClient(oauthHTTPTimeout, false)
	}
	m := &Manager{
		baseCtx:   baseCtx,
		store:     store,
		cfg:       cfg,
		client:    client,
		refreshMu: make(map[string]*sync.Mutex),
		flows:     make(map[string]*oauthFlow),
	}
	if err := m.ensureLoaded(); err != nil {
		return nil, err
	}
	return m, nil
}

// Close shuts down background keep-alive workers and active loopback OAuth callback servers cleanly.
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	flows := make([]*oauthFlow, 0, len(m.flows))
	for _, f := range m.flows {
		f.cancel("cancelled", "服务已停止，ChatGPT 登录授权已取消")
		flows = append(flows, f)
	}
	m.mu.Unlock()

	m.keepAliveMu.Lock()
	m.keepAliveClosed = true
	cancel := m.keepAliveCancel
	m.keepAliveCancel = nil
	m.keepAliveMu.Unlock()
	if cancel != nil {
		cancel()
	}
	for _, f := range flows {
		f.closeListener()
	}
	m.keepAliveWG.Wait()
}

// StartKeepAlive starts a single background worker that proactively refreshes
// connected ChatGPT OAuth accounts before their access tokens expire.
func (m *Manager) StartKeepAlive(ctx context.Context) {
	if m == nil {
		return
	}
	if ctx == nil {
		ctx = m.baseCtx
	}
	m.keepAliveMu.Lock()
	defer m.keepAliveMu.Unlock()
	if m.keepAliveClosed || m.keepAliveCancel != nil {
		return
	}
	loopCtx, cancel := context.WithCancel(ctx)
	m.keepAliveCancel = cancel
	m.keepAliveWG.Add(1)
	go m.keepAliveLoop(loopCtx)
}

type keepAliveBackoff struct {
	savedAt  time.Time
	failures int
	retryAt  time.Time
}

func (m *Manager) keepAliveLoop(ctx context.Context) {
	defer m.keepAliveWG.Done()
	backoffs := make(map[string]keepAliveBackoff)
	m.runKeepAlivePass(ctx, backoffs)

	ticker := time.NewTicker(m.cfg.KeepAliveInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.runKeepAlivePass(ctx, backoffs)
		}
	}
}

func (m *Manager) runKeepAlivePass(ctx context.Context, backoffs map[string]keepAliveBackoff) {
	if ctx.Err() != nil {
		return
	}
	accounts, err := m.accountSnapshots(ctx)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			slog.Warn("读取 ChatGPT OAuth 账号状态以执行后台保活失败")
		}
		return
	}
	active := make(map[string]struct{}, len(accounts))
	for _, acct := range accounts {
		active[acct.ID] = struct{}{}
	}
	for id := range backoffs {
		if _, ok := active[id]; !ok {
			delete(backoffs, id)
		}
	}

	now := m.cfg.Clock().UTC()
	for _, acct := range accounts {
		if ctx.Err() != nil {
			return
		}
		if b, ok := backoffs[acct.ID]; ok {
			if !acct.SavedAt.Equal(b.savedAt) {
				delete(backoffs, acct.ID)
			} else if now.Before(b.retryAt) {
				continue
			}
		}
		if !keepAliveNeedsRefresh(acct, now, m.cfg.KeepAliveRefreshBefore) {
			continue
		}
		attempted, refreshErr := m.refreshForKeepAlive(ctx, acct.ID)
		if !attempted {
			delete(backoffs, acct.ID)
			continue
		}
		if refreshErr == nil {
			delete(backoffs, acct.ID)
			slog.Info("ChatGPT OAuth 令牌后台保活刷新成功", "account_id", acct.ID)
			continue
		}
		if errors.Is(refreshErr, context.Canceled) {
			return
		}
		var oauthErr *Error
		code := ""
		nonRetryable := false
		if errors.As(refreshErr, &oauthErr) {
			code = oauthErr.Code
			nonRetryable = oauthErr.NonRetryable()
		}
		if nonRetryable {
			delete(backoffs, acct.ID)
			slog.Warn("ChatGPT OAuth 后台保活失败，需要重新登录授权", "account_id", acct.ID, "code", code)
			continue
		}
		b := backoffs[acct.ID]
		b.savedAt = acct.SavedAt
		b.failures++
		delay := keepAliveRetryDelay(m.cfg.KeepAliveInterval, b.failures)
		b.retryAt = m.cfg.Clock().UTC().Add(delay)
		backoffs[acct.ID] = b
		slog.Warn("ChatGPT OAuth 后台保活刷新失败，将在稍后重试", "account_id", acct.ID, "code", code, "retry_in", delay)
	}
}

func (m *Manager) refreshForKeepAlive(ctx context.Context, accountID string) (bool, error) {
	refMu := m.refreshMutexFor(accountID)
	refMu.Lock()
	defer refMu.Unlock()

	if ctx.Err() != nil {
		return false, nil
	}
	latest, err := m.accountSnapshot(ctx, accountID)
	if err != nil {
		return false, nil
	}
	if !keepAliveNeedsRefresh(latest, m.cfg.Clock().UTC(), m.cfg.KeepAliveRefreshBefore) {
		return false, nil
	}
	_, refreshErr := m.refreshAccountLockedByRefreshMu(latest)
	return true, refreshErr
}

func keepAliveNeedsRefresh(acct Account, now time.Time, refreshBefore time.Duration) bool {
	if acct.EffectiveStatus() != StatusConnected {
		return false
	}
	if strings.TrimSpace(acct.RefreshToken) == "" {
		return false
	}
	if acct.AccessToken == "" {
		return true
	}
	if acct.ExpiresAt.IsZero() {
		return false
	}
	if now.Add(refreshBefore).Before(acct.ExpiresAt) {
		return false
	}
	if now.Before(acct.ExpiresAt) && !acct.EarliestRefreshAt.IsZero() && now.Before(acct.EarliestRefreshAt) {
		return false
	}
	return true
}

func keepAliveRetryDelay(baseInterval time.Duration, failures int) time.Duration {
	if baseInterval <= 0 {
		baseInterval = keepAliveDefaultInterval
	}
	shift := max(0, min(failures-1, 3))
	delay := baseInterval << shift
	if keepAliveMaxBackoff > baseInterval && delay > keepAliveMaxBackoff {
		return keepAliveMaxBackoff
	}
	return delay
}

// EnsureHostID guarantees a persistent ext_agent_host_id exists and returns it.
func (m *Manager) EnsureHostID(ctx context.Context) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.loadLocked(ctx); err != nil {
		return "", err
	}
	if err := m.ensureHostIDLocked(ctx); err != nil {
		return "", err
	}
	return m.state.HostID, nil
}

func (m *Manager) ensureLoaded() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.loadLocked(m.baseCtx)
}

func (m *Manager) loadLocked(ctx context.Context) error {
	if m.loaded {
		return nil
	}
	raw, err := m.store.LoadRaw(ctx)
	if err != nil {
		return err
	}
	if len(raw) > 0 {
		var payload vaultPayload
		if err := json.Unmarshal(raw, &payload); err != nil {
			return errors.New("ChatGPT OAuth 凭据存储格式无效")
		}
		m.state = payload
	}
	m.loaded = true
	return nil
}

func (m *Manager) ensureHostIDLocked(ctx context.Context) error {
	if ValidHostID(m.state.HostID) {
		return nil
	}
	hostID, err := GenerateHostID()
	if err != nil {
		return err
	}
	m.state.HostID = hostID
	return m.saveLocked(ctx)
}

func (m *Manager) saveLocked(ctx context.Context) error {
	raw, err := json.Marshal(m.state)
	if err != nil {
		return err
	}
	defer clear(raw)
	if err := m.store.SaveRaw(ctx, raw); err != nil {
		m.loaded = false
		m.state = vaultPayload{}
		return err
	}
	return nil
}

func (m *Manager) refreshMutexFor(accountID string) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	mu, ok := m.refreshMu[accountID]
	if !ok {
		mu = &sync.Mutex{}
		m.refreshMu[accountID] = mu
	}
	return mu
}

// PublicState returns safe account/flow status without any tokens or sensitive URLs.
func (m *Manager) PublicState(ctx context.Context, loopbackRequest bool) (PublicState, error) {
	return m.publicState(ctx, loopbackRequest, true)
}

// PublicSnapshot returns safe account/flow status without initializing a persistent HostID if none exists yet.
func (m *Manager) PublicSnapshot(ctx context.Context, loopbackRequest bool) (PublicState, error) {
	return m.publicState(ctx, loopbackRequest, false)
}

func (m *Manager) publicState(ctx context.Context, loopbackRequest, ensureHost bool) (PublicState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.loadLocked(ctx); err != nil {
		return PublicState{}, err
	}
	if ensureHost {
		if err := m.ensureHostIDLocked(ctx); err != nil {
			return PublicState{}, err
		}
	}
	desktop := m.cfg.DesktopBrowserSupported()
	accounts := make([]PublicAccount, 0, len(m.state.Accounts))
	for _, a := range m.state.Accounts {
		accounts = append(accounts, a.Public())
	}
	out := PublicState{
		HostID:                  m.state.HostID,
		WelcomeAcked:            m.state.WelcomeAcked,
		UsageManageURL:          UsageManageURL,
		DesktopBrowserSupported: desktop,
		LoopbackRequest:         loopbackRequest,
		CanStartOAuth:           loopbackRequest,
		Accounts:                accounts,
	}
	if !loopbackRequest {
		out.StartBlockReason = "OpenAI ChatGPT OAuth 要求回环地址回调（http://127.0.0.1:<port>/auth/callback）。当前通过远程地址访问，请在运行 Botora 的本机浏览器中完成登录授权；已连接的账号可直接在当前设备切换和使用。"
	}
	if m.latestID != "" {
		if f, ok := m.flows[m.latestID]; ok {
			pf := f.publicSnapshot(m.cfg.Clock())
			out.ActiveFlow = &pf
		}
	}
	return out, nil
}

// AckWelcome records that the user acknowledged the first-time ChatGPT plan notice.
func (m *Manager) AckWelcome(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.loadLocked(ctx); err != nil {
		return err
	}
	if m.state.WelcomeAcked {
		return nil
	}
	m.state.WelcomeAcked = true
	return m.saveLocked(ctx)
}

// Account returns a safe public view of one account.
func (m *Manager) Account(ctx context.Context, id string) (PublicAccount, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.loadLocked(ctx); err != nil {
		return PublicAccount{}, false, err
	}
	for _, a := range m.state.Accounts {
		if a.ID == id {
			return a.Public(), true, nil
		}
	}
	return PublicAccount{}, false, nil
}

// CachedModels returns previously synced visibility=list models for accountID.
func (m *Manager) CachedModels(ctx context.Context, id string) ([]provider.ModelSummary, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.loadLocked(ctx); err != nil {
		return nil, err
	}
	for _, a := range m.state.Accounts {
		if a.ID == id {
			return toProviderModelSummaries(a.CachedModels), nil
		}
	}
	return nil, nil
}

// RenameAccount updates the user-visible display label of a saved registration.
func (m *Manager) RenameAccount(ctx context.Context, id, label string) (PublicAccount, error) {
	label = strings.TrimSpace(label)
	if label == "" {
		return PublicAccount{}, errors.New("账号显示名称不能为空")
	}
	if len([]rune(label)) > 64 {
		return PublicAccount{}, errors.New("账号显示名称不能超过 64 个字符")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.loadLocked(ctx); err != nil {
		return PublicAccount{}, err
	}
	for i := range m.state.Accounts {
		if m.state.Accounts[i].ID == id {
			m.state.Accounts[i].Label = label
			if err := m.saveLocked(ctx); err != nil {
				return PublicAccount{}, err
			}
			return m.state.Accounts[i].Public(), nil
		}
	}
	return PublicAccount{}, &Error{Code: "account_not_found", Message: "未找到指定的 ChatGPT 账号"}
}

// TokenSourceFor returns a provider.TokenSource bound to accountID.
func (m *Manager) TokenSourceFor(accountID string) provider.TokenSource {
	return &accountTokenSource{manager: m, accountID: strings.TrimSpace(accountID)}
}

type accountTokenSource struct {
	manager   *Manager
	accountID string
}

func (s *accountTokenSource) Token(ctx context.Context) (string, error) {
	return s.manager.EnsureAccessToken(ctx, s.accountID)
}

func (s *accountTokenSource) RefreshOnUnauthorized(ctx context.Context, failedToken string) (string, error) {
	return s.manager.RefreshOnUnauthorized(ctx, s.accountID, failedToken)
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

	fail := func(httpStatus int, code, msg string) {
		flow.mu.Lock()
		if flow.status == FlowStatusPending {
			flow.status = FlowStatusFailed
			flow.errorCode = code
			flow.errorMessage = msg
			closeDoneLocked(flow)
		} else {
			msg = flow.errorMessage
		}
		flow.mu.Unlock()
		writeCallbackHTML(w, loc, httpStatus, false, "ChatGPT 授权未完成", msg)
	}

	if oauthErr := strings.TrimSpace(q.Get("error")); oauthErr != "" {
		if oauthErr == "access_denied" {
			fail(http.StatusOK, oauthErr, "授权已被取消或未授予权限。")
			return
		}
		fail(http.StatusBadRequest, oauthErr, "OpenAI 返回授权错误，请在 Botora 中重试。")
		return
	}

	code := strings.TrimSpace(q.Get("code"))
	if code == "" {
		fail(http.StatusBadRequest, "missing_code", "回调缺少授权码（code），请重新授权。")
		return
	}

	cbClientID := strings.TrimSpace(q.Get("client_id"))
	effectiveClientID := flow.clientID
	if flow.mode == FlowModeNewAccount {
		if cbClientID == "" || cbClientID == DynamicAgentClientID {
			fail(http.StatusBadRequest, "missing_client_id", "注册回调未返回有效的新客户端 ID，无法完成登记。")
			return
		}
		effectiveClientID = cbClientID
	} else if cbClientID != "" && cbClientID != flow.clientID {
		fail(http.StatusBadRequest, "client_id_mismatch", "回调返回的客户端 ID 与原账号不一致，已拒绝覆盖原注册。")
		return
	}

	tokResp, errCode, err := m.exchangeAuthorizationCode(reqCtx, doc.TokenEndpoint, effectiveClientID, code, flow.codeVerifier, flow.redirectURI)
	if err != nil {
		msg := "换取访问令牌失败，请重新发起授权。"
		if errCode == "invalid_grant" {
			msg = "授权码已失效或已使用（invalid_grant），请重新发起授权。"
		}
		fail(http.StatusBadRequest, errCode, msg)
		return
	}
	if strings.TrimSpace(tokResp.IDToken) == "" {
		fail(http.StatusBadRequest, "missing_id_token", "令牌响应缺少 ID Token，无法验证账号身份。")
		return
	}

	id, err := m.verifyIDToken(reqCtx, doc, tokResp.IDToken, effectiveClientID, flow.nonce, true)
	if err != nil {
		fail(http.StatusBadRequest, "invalid_id_token", "ID Token 校验失败："+err.Error())
		return
	}

	acctPub, saveErrCode, saveErr := m.completeAuthorization(reqCtx, flow, doc, effectiveClientID, id, tokResp)
	if saveErr != nil {
		fail(http.StatusBadRequest, saveErrCode, saveErr.Error())
		return
	}

	if !acctPub.PlanUsageEnabled {
		writeCallbackHTML(w, loc, http.StatusOK, true, "身份已登录，但未启用 ChatGPT 套餐额度", "已保存账号登录状态，但未授予 chatgpt.tokens.use.direct 权限。请返回 Botora 点击“启用套餐额度”。")
		return
	}
	writeCallbackHTML(w, loc, http.StatusOK, true, "ChatGPT 登录成功", "授权已完成且套餐权限已验证，您可以关闭此页面并返回 Botora。")
}

func (m *Manager) completeAuthorization(ctx context.Context, flow *oauthFlow, doc discoveryDoc, clientID string, id verifiedIdentity, tok tokenEndpointResponse) (PublicAccount, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	flow.mu.Lock()
	defer flow.mu.Unlock()
	if m.closed || flow.status != FlowStatusPending {
		return PublicAccount{}, "cancelled", errors.New("授权流程已结束")
	}
	if !m.cfg.Clock().Before(flow.expiresAt) {
		return PublicAccount{}, "flow_expired", errors.New("授权等待已超时，请重新发起 ChatGPT 登录")
	}
	acct, code, err := m.saveAuthorizedAccountLocked(ctx, flow, doc, clientID, id, tok)
	if err == nil {
		flow.status = FlowStatusCompleted
		flow.accountID = acct.ID
		flow.account = &acct
		closeDoneLocked(flow)
	}
	return acct, code, err
}

func (m *Manager) saveAuthorizedAccountLocked(ctx context.Context, flow *oauthFlow, doc discoveryDoc, clientID string, id verifiedIdentity, tok tokenEndpointResponse) (PublicAccount, string, error) {
	if err := m.loadLocked(ctx); err != nil {
		return PublicAccount{}, "storage_error", err
	}

	now := m.cfg.Clock().UTC()
	scopes := normalizeScopes(tok.Scope)
	planEnabled := slices.Contains(scopes, PlanUsageScope)
	status := StatusConnected
	if !planEnabled {
		status = StatusPlanDisabled
	}

	var expiresAt time.Time
	if tok.ExpiresIn > 0 {
		expiresAt = now.Add(time.Duration(tok.ExpiresIn) * time.Second)
	}
	earliestAt := parseEarliestRefresh(tok.EarliestRefreshAt)
	tokenType := strings.TrimSpace(tok.TokenType)
	if tokenType == "" {
		tokenType = "Bearer"
	}

	if flow.mode == FlowModeNewAccount {
		// If the same (client_id, subject) already exists, update cleanly instead of duplicating.
		idx := -1
		for i := range m.state.Accounts {
			if m.state.Accounts[i].ClientID == clientID && m.state.Accounts[i].Subject == id.Subject {
				idx = i
				break
			}
		}
		if idx >= 0 {
			a := &m.state.Accounts[idx]
			a.Issuer = doc.Issuer
			a.Email = nonEmpty(id.Email, a.Email)
			a.Name = nonEmpty(id.Name, a.Name)
			if flow.label != "" {
				a.Label = flow.label
			}
			a.AccessToken = tok.AccessToken
			a.RefreshToken = tok.RefreshToken
			a.IDToken = tok.IDToken
			a.TokenType = tokenType
			a.ExpiresIn = tok.ExpiresIn
			a.SavedAt = now
			a.ExpiresAt = expiresAt
			a.EarliestRefreshAt = earliestAt
			a.GrantedScopes = scopes
			a.PlanUsageEnabled = planEnabled
			a.Status = status
			a.LastErrorCode = ""
			a.LastErrorMessage = ""
			if err := m.saveLocked(ctx); err != nil {
				return PublicAccount{}, "storage_error", err
			}
			return a.Public(), "", nil
		}

		newID, err := randomHexID("cgo_", 8)
		if err != nil {
			return PublicAccount{}, "id_error", err
		}
		label := nonEmpty(flow.label, id.Email, id.Name, "ChatGPT")
		acct := Account{
			ID:                newID,
			Label:             label,
			Issuer:            doc.Issuer,
			Subject:           id.Subject,
			Email:             id.Email,
			Name:              id.Name,
			ClientID:          clientID,
			AccessToken:       tok.AccessToken,
			RefreshToken:      tok.RefreshToken,
			IDToken:           tok.IDToken,
			TokenType:         tokenType,
			ExpiresIn:         tok.ExpiresIn,
			SavedAt:           now,
			ExpiresAt:         expiresAt,
			EarliestRefreshAt: earliestAt,
			GrantedScopes:     scopes,
			PlanUsageEnabled:  planEnabled,
			Status:            status,
		}
		m.state.Accounts = append(m.state.Accounts, acct)
		if err := m.saveLocked(ctx); err != nil {
			return PublicAccount{}, "storage_error", err
		}
		return acct.Public(), "", nil
	}

	idx := -1
	for i := range m.state.Accounts {
		if m.state.Accounts[i].ID == flow.accountID {
			idx = i
			break
		}
	}
	if idx < 0 {
		return PublicAccount{}, "account_not_found", errors.New("原 ChatGPT 账号已不存在")
	}
	a := &m.state.Accounts[idx]
	if a.Subject != "" && id.Subject != a.Subject {
		return PublicAccount{}, "identity_mismatch", errors.New("重新授权登录的 ChatGPT 账号与原绑定账号不一致，已保留原有凭据。")
	}
	a.Issuer = doc.Issuer
	a.Subject = id.Subject
	a.Email = nonEmpty(id.Email, a.Email)
	a.Name = nonEmpty(id.Name, a.Name)
	a.AccessToken = tok.AccessToken
	if tok.RefreshToken != "" {
		a.RefreshToken = tok.RefreshToken
	}
	a.IDToken = tok.IDToken
	a.TokenType = tokenType
	a.ExpiresIn = tok.ExpiresIn
	a.SavedAt = now
	a.ExpiresAt = expiresAt
	a.EarliestRefreshAt = earliestAt
	a.GrantedScopes = scopes
	a.PlanUsageEnabled = planEnabled
	a.Status = status
	a.LastErrorCode = ""
	a.LastErrorMessage = ""
	if err := m.saveLocked(ctx); err != nil {
		return PublicAccount{}, "storage_error", err
	}
	return a.Public(), "", nil
}

// EnsureAccessToken returns a valid non-expiring Bearer token for accountID,
// serializing concurrent refresh requests across Bots.
func (m *Manager) EnsureAccessToken(ctx context.Context, accountID string) (string, error) {
	acct, err := m.accountSnapshot(ctx, accountID)
	if err != nil {
		return "", err
	}
	if err := validateAccountUsable(acct); err != nil {
		return "", err
	}
	now := m.cfg.Clock().UTC()
	if acct.AccessToken != "" && now.Add(accessTokenRefreshWindow).Before(acct.ExpiresAt) {
		return acct.AccessToken, nil
	}
	if acct.AccessToken != "" && now.Before(acct.ExpiresAt) && !acct.EarliestRefreshAt.IsZero() && now.Before(acct.EarliestRefreshAt) {
		return acct.AccessToken, nil
	}

	refMu := m.refreshMutexFor(accountID)
	refMu.Lock()
	defer refMu.Unlock()

	// Double-check after acquiring per-account lock in case another Bot just refreshed.
	acct, err = m.accountSnapshot(ctx, accountID)
	if err != nil {
		return "", err
	}
	if err := validateAccountUsable(acct); err != nil {
		return "", err
	}
	now = m.cfg.Clock().UTC()
	if acct.AccessToken != "" && now.Add(accessTokenRefreshWindow).Before(acct.ExpiresAt) {
		return acct.AccessToken, nil
	}
	return m.refreshAccountLockedByRefreshMu(acct)
}

// RefreshOnUnauthorized handles HTTP 401 by performing at most one serialized
// token refresh for accountID when failedToken matches the latest stored token.
func (m *Manager) RefreshOnUnauthorized(ctx context.Context, accountID, failedToken string) (string, error) {
	refMu := m.refreshMutexFor(accountID)
	refMu.Lock()
	defer refMu.Unlock()

	acct, err := m.accountSnapshot(ctx, accountID)
	if err != nil {
		return "", err
	}
	if err := validateAccountUsable(acct); err != nil {
		return "", err
	}
	if acct.AccessToken != "" && failedToken != "" && acct.AccessToken != failedToken {
		return acct.AccessToken, nil
	}
	return m.refreshAccountLockedByRefreshMu(acct)
}

func (m *Manager) refreshAccountLockedByRefreshMu(acct Account) (string, error) {
	if strings.TrimSpace(acct.RefreshToken) == "" {
		m.markReauthRequired(acct.ID, "missing_refresh_token", "缺少刷新令牌，请重新授权 ChatGPT 账号", false)
		return "", &Error{Code: "reauth_required", Message: "ChatGPT 授权已过期，请重新登录授权"}
	}

	// Shield rotating refresh_token exchanges from per-request/Bot task cancellation
	// so the replacement refresh_token is never lost mid-flight.
	refreshCtx, cancel := context.WithTimeout(context.WithoutCancel(m.baseCtx), oauthHTTPTimeout)
	defer cancel()

	doc, err := m.discover(refreshCtx)
	if err != nil {
		return "", err
	}
	tok, oauthErrCode, err := m.exchangeRefreshToken(refreshCtx, doc.TokenEndpoint, acct.ClientID, acct.RefreshToken)
	if err != nil {
		if isTerminalRefreshError(oauthErrCode) {
			clearClient := oauthErrCode == "invalid_client"
			m.markReauthRequired(acct.ID, oauthErrCode, "ChatGPT 授权已失效或被撤销，请重新授权登录", clearClient)
			return "", &Error{Code: oauthErrCode, Message: "ChatGPT 授权已失效（" + oauthErrCode + "），请重新登录授权", Err: err}
		}
		return "", err
	}

	if tok.IDToken != "" {
		id, verifyErr := m.verifyIDToken(refreshCtx, doc, tok.IDToken, acct.ClientID, "", false)
		if verifyErr != nil {
			return "", verifyErr
		}
		if acct.Subject != "" && id.Subject != acct.Subject {
			m.markReauthRequired(acct.ID, "identity_mismatch", "刷新后的账号身份不匹配，请重新授权", false)
			return "", &Error{Code: "identity_mismatch", Message: "刷新后的 ChatGPT 账号身份不匹配，请重新授权"}
		}
	}

	now := m.cfg.Clock().UTC()
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.loadLocked(refreshCtx); err != nil {
		return "", err
	}
	for i := range m.state.Accounts {
		a := &m.state.Accounts[i]
		if a.ID != acct.ID {
			continue
		}
		a.AccessToken = tok.AccessToken
		if tok.RefreshToken != "" {
			a.RefreshToken = tok.RefreshToken
		}
		if tok.IDToken != "" {
			a.IDToken = tok.IDToken
		}
		if tok.TokenType != "" {
			a.TokenType = tok.TokenType
		}
		a.ExpiresIn = tok.ExpiresIn
		a.SavedAt = now
		if tok.ExpiresIn > 0 {
			a.ExpiresAt = now.Add(time.Duration(tok.ExpiresIn) * time.Second)
		}
		a.EarliestRefreshAt = parseEarliestRefresh(tok.EarliestRefreshAt)
		if tok.Scope != "" {
			a.GrantedScopes = normalizeScopes(tok.Scope)
			a.PlanUsageEnabled = slices.Contains(a.GrantedScopes, PlanUsageScope)
		}
		if a.PlanUsageEnabled {
			a.Status = StatusConnected
		} else {
			a.Status = StatusPlanDisabled
		}
		a.LastErrorCode = ""
		a.LastErrorMessage = ""
		if err := m.saveLocked(refreshCtx); err != nil {
			return "", err
		}
		if !a.PlanUsageEnabled {
			return "", &Error{Code: "plan_disabled", Message: "ChatGPT 套餐使用权限已关闭，请在账号设置中重新启用"}
		}
		return a.AccessToken, nil
	}
	return "", &Error{Code: "account_not_found", Message: "ChatGPT 账号已被移除"}
}

func (m *Manager) markReauthRequired(accountID, code, msg string, clearHint bool) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(m.baseCtx), 5*time.Second)
	defer cancel()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.loadLocked(ctx) != nil {
		return
	}
	for i := range m.state.Accounts {
		a := &m.state.Accounts[i]
		if a.ID != accountID {
			continue
		}
		a.AccessToken = ""
		a.RefreshToken = ""
		if clearHint {
			a.IDToken = ""
		}
		a.Status = StatusReauthRequired
		a.LastErrorCode = code
		a.LastErrorMessage = msg
		_ = m.saveLocked(ctx)
		return
	}
}

func validateAccountUsable(a Account) error {
	switch a.EffectiveStatus() {
	case StatusSignedOut:
		return &Error{Code: "signed_out", Message: "该 ChatGPT 账号已退出登录，请先重新登录"}
	case StatusPlanDisabled:
		return &Error{Code: "plan_disabled", Message: "当前账号未启用 ChatGPT 套餐调用权限，请点击“启用套餐额度”授权"}
	case StatusReauthRequired:
		return &Error{Code: "reauth_required", Message: "ChatGPT 授权已失效，请重新登录授权"}
	default:
		return nil
	}
}

func (m *Manager) accountSnapshot(ctx context.Context, accountID string) (Account, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.loadLocked(ctx); err != nil {
		return Account{}, err
	}
	for _, a := range m.state.Accounts {
		if a.ID == accountID {
			return a, nil
		}
	}
	return Account{}, &Error{Code: "account_not_found", Message: "未配置或已移除对应的 ChatGPT 授权账号"}
}

func (m *Manager) accountSnapshots(ctx context.Context) ([]Account, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.loadLocked(ctx); err != nil {
		return nil, err
	}
	return slices.Clone(m.state.Accounts), nil
}

// DiscoverModels queries GET /v1/models using accountID's OAuth credentials,
// filters visibility=list in server order, and updates the cached model list.
func (m *Manager) DiscoverModels(ctx context.Context, accountID string) (provider.ChatGPTModelsResult, PublicAccount, error) {
	res, err := provider.ProbeChatGPTModelsWithSource(ctx, m.TokenSourceFor(accountID), m.cfg.ModelsEndpoint)
	if err != nil {
		return provider.ChatGPTModelsResult{}, PublicAccount{}, err
	}

	now := m.cfg.Clock().UTC()
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.loadLocked(ctx); err != nil {
		return provider.ChatGPTModelsResult{}, PublicAccount{}, err
	}
	for i := range m.state.Accounts {
		if m.state.Accounts[i].ID == accountID {
			m.state.Accounts[i].CachedModels = fromProviderModelSummaries(res.Models)
			m.state.Accounts[i].ModelsSyncedAt = now
			if err := m.saveLocked(ctx); err != nil {
				return provider.ChatGPTModelsResult{}, PublicAccount{}, err
			}
			return res, m.state.Accounts[i].Public(), nil
		}
	}
	return res, PublicAccount{}, &Error{Code: "account_not_found", Message: "未找到指定的 ChatGPT 账号"}
}

// RevokeAndSignOut revokes tokens best-effort at OpenAI and clears local session tokens
// (including id_token so id_token_hint is omitted on future sign-ins), while retaining
// the registration record (client_id, subject, email) for easy re-login.
func (m *Manager) RevokeAndSignOut(ctx context.Context, accountID string) (PublicAccount, error) {
	refMu := m.refreshMutexFor(accountID)
	refMu.Lock()
	defer refMu.Unlock()

	acct, err := m.accountSnapshot(ctx, accountID)
	if err != nil {
		return PublicAccount{}, err
	}

	var revokeWarning error
	if doc, discErr := m.discover(ctx); discErr == nil && doc.RevocationEndpoint != "" {
		if acct.RefreshToken != "" {
			if err := m.revokeToken(ctx, doc.RevocationEndpoint, acct.ClientID, acct.RefreshToken, "refresh_token"); err != nil {
				revokeWarning = err
			}
		} else if acct.AccessToken != "" {
			if err := m.revokeToken(ctx, doc.RevocationEndpoint, acct.ClientID, acct.AccessToken, "access_token"); err != nil {
				revokeWarning = err
			}
		}
	} else if discErr != nil {
		revokeWarning = discErr
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.loadLocked(ctx); err != nil {
		return PublicAccount{}, err
	}
	for i := range m.state.Accounts {
		if m.state.Accounts[i].ID == accountID {
			a := &m.state.Accounts[i]
			a.AccessToken = ""
			a.RefreshToken = ""
			a.IDToken = ""
			a.ExpiresIn = 0
			a.ExpiresAt = time.Time{}
			a.EarliestRefreshAt = time.Time{}
			a.Status = StatusSignedOut
			a.LastErrorCode = ""
			a.LastErrorMessage = ""
			if err := m.saveLocked(ctx); err != nil {
				return PublicAccount{}, err
			}
			return a.Public(), revokeWarning
		}
	}
	return PublicAccount{}, &Error{Code: "account_not_found", Message: "未找到指定的 ChatGPT 账号"}
}

// RemoveAccount revokes tokens best-effort and removes the registration permanently.
func (m *Manager) RemoveAccount(ctx context.Context, accountID string) error {
	refMu := m.refreshMutexFor(accountID)
	refMu.Lock()
	defer refMu.Unlock()

	acct, err := m.accountSnapshot(ctx, accountID)
	if err != nil {
		return err
	}
	if doc, discErr := m.discover(ctx); discErr == nil && doc.RevocationEndpoint != "" && acct.RefreshToken != "" {
		_ = m.revokeToken(ctx, doc.RevocationEndpoint, acct.ClientID, acct.RefreshToken, "refresh_token")
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.loadLocked(ctx); err != nil {
		return err
	}
	filtered := make([]Account, 0, len(m.state.Accounts))
	found := false
	for _, a := range m.state.Accounts {
		if a.ID == accountID {
			found = true
			continue
		}
		filtered = append(filtered, a)
	}
	if !found {
		return &Error{Code: "account_not_found", Message: "未找到指定的 ChatGPT 账号"}
	}
	m.state.Accounts = filtered
	return m.saveLocked(ctx)
}

// ExportBundle defines the CLI transfer format for headless VM deployments.
type ExportBundle struct {
	Version int     `json:"version"`
	HostID  string  `json:"ext_agent_host_id"`
	Account Account `json:"account"`
}

// ExportAccount serializes one account registration+tokens for explicit CLI VM transfer.
func (m *Manager) ExportAccount(ctx context.Context, accountID string) ([]byte, error) {
	acct, err := m.accountSnapshot(ctx, accountID)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	hostID := m.state.HostID
	m.mu.Unlock()
	return json.MarshalIndent(ExportBundle{
		Version: 1,
		HostID:  hostID,
		Account: acct,
	}, "", "  ")
}

// ImportAccount imports an ExportBundle on a target VM while preserving the VM's
// existing ext_agent_host_id by default per OpenAI self-hosted VM guidance.
func (m *Manager) ImportAccount(ctx context.Context, raw []byte, adoptBundleHostID bool) (PublicAccount, bool, error) {
	var bundle ExportBundle
	if err := json.Unmarshal(raw, &bundle); err != nil {
		return PublicAccount{}, false, errors.New("导入的凭据文件 JSON 格式无效")
	}
	if bundle.Version != 1 || strings.TrimSpace(bundle.Account.ClientID) == "" || strings.TrimSpace(bundle.Account.Subject) == "" {
		return PublicAccount{}, false, errors.New("导入的凭据文件缺少必需字段")
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.loadLocked(ctx); err != nil {
		return PublicAccount{}, false, err
	}
	hostIDMismatch := false
	if adoptBundleHostID && ValidHostID(bundle.HostID) {
		m.state.HostID = bundle.HostID
	} else {
		if err := m.ensureHostIDLocked(ctx); err != nil {
			return PublicAccount{}, false, err
		}
		if bundle.HostID != "" && bundle.HostID != m.state.HostID {
			hostIDMismatch = true
		}
	}

	acct := bundle.Account
	if acct.ID == "" {
		id, err := randomHexID("cgo_", 8)
		if err != nil {
			return PublicAccount{}, hostIDMismatch, err
		}
		acct.ID = id
	}
	acct.PlanUsageEnabled = slices.Contains(acct.GrantedScopes, PlanUsageScope)
	acct.Status = acct.EffectiveStatus()

	replaced := false
	for i := range m.state.Accounts {
		if m.state.Accounts[i].ClientID == acct.ClientID && m.state.Accounts[i].Subject == acct.Subject {
			acct.ID = m.state.Accounts[i].ID
			m.state.Accounts[i] = acct
			replaced = true
			break
		}
		if m.state.Accounts[i].ID == acct.ID {
			newID, err := randomHexID("cgo_", 8)
			if err != nil {
				return PublicAccount{}, hostIDMismatch, err
			}
			acct.ID = newID
		}
	}
	if !replaced {
		m.state.Accounts = append(m.state.Accounts, acct)
	}
	if err := m.saveLocked(ctx); err != nil {
		return PublicAccount{}, hostIDMismatch, err
	}
	return acct.Public(), hostIDMismatch, nil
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

func isTerminalRefreshError(code string) bool {
	switch strings.TrimSpace(code) {
	case "invalid_grant", "invalid_refresh_token", "token_expired",
		"refresh_token_expired", "refresh_token_invalidated",
		"refresh_token_reused", "invalid_client":
		return true
	default:
		return false
	}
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

func randomHexID(prefix string, numBytes int) (string, error) {
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(b), nil
}

func pkceChallengeS256(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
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

func cloneURLValues(v url.Values) url.Values {
	out := make(url.Values, len(v))
	for k, vals := range v {
		out[k] = slices.Clone(vals)
	}
	return out
}

func nonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
