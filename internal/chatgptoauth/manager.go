package chatgptoauth

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"botora/internal/platform"
	"botora/internal/provider"
)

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
