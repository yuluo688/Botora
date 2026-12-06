package chatgptoauth

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"botora/internal/i18n"
	"botora/internal/provider"
)

const (
	DefaultIssuer        = "https://auth.openai.com"
	DefaultAuthorizeURL  = "https://auth.openai.com/api/accounts/authorize"
	DefaultTokenURL      = "https://auth.openai.com/api/accounts/oauth/token"
	DefaultRevokeURL     = "https://auth.openai.com/api/accounts/oauth/revoke"
	DefaultJWKSURL       = "https://auth.openai.com/.well-known/jwks.json"
	DefaultDiscoveryURL  = "https://auth.openai.com/.well-known/openid-configuration"
	DefaultResource      = "https://api.openai.com/v1"
	DefaultAgentNameHint = "Botora"
	DynamicAgentClientID = "dynamic_agent_client"
	DefaultCallbackPort  = 1455
	PlanUsageScope       = "chatgpt.tokens.use.direct"
	RequestedScopes      = "openid profile email offline_access resource.invoke chatgpt.tokens.use.direct"
	StatusConnected      = "connected"
	StatusReauthRequired = "reauth_required"
	StatusPlanDisabled   = "plan_disabled"
	StatusSignedOut      = "signed_out"
	FlowModeNewAccount   = "new_account"
	FlowModeReauthorize  = "reauthorize"
	FlowModeEnablePlan   = "enable_plan"
	FlowStatusPending    = "pending"
	FlowStatusCompleted  = "completed"
	FlowStatusFailed     = "failed"
	FlowStatusCancelled  = "cancelled"
	FlowStatusExpired    = "expired"
	UsageManageURL       = "https://chatgpt.com/settings/usage"
)

// VaultStore persists opaque encrypted ChatGPT OAuth vault payloads.
type VaultStore interface {
	LoadRaw(ctx context.Context) ([]byte, error)
	SaveRaw(ctx context.Context, raw []byte) error
}

// Config configures a chatgptoauth.Manager. Optional URLs default to official
// OpenAI OIDC discovery / API endpoints when empty.
type Config struct {
	Issuer                 string
	DiscoveryURL           string
	ModelsEndpoint         string
	AgentNameHint          string
	PreferredPort           int
	HTTPClient              *http.Client
	OpenBrowser             func(context.Context, string) error
	DesktopBrowserSupported func() bool
	Clock                   func() time.Time
	KeepAliveInterval      time.Duration
	KeepAliveRefreshBefore time.Duration
}

// CachedModel mirrors a server-returned visibility=list model entry.
type CachedModel struct {
	ID          string `json:"id"`
	DisplayName string `json:"display_name,omitempty"`
}

// Account stores one ChatGPT OAuth dynamic client registration and encrypted tokens.
// Secret fields carry json:"-" on PublicAccount; this struct is sealed inside VaultStore.
type Account struct {
	ID                string        `json:"id"`
	Label             string        `json:"label,omitempty"`
	Issuer            string        `json:"issuer"`
	Subject           string        `json:"subject"`
	Email             string        `json:"email,omitempty"`
	Name              string        `json:"name,omitempty"`
	ClientID          string        `json:"client_id"`
	AccessToken       string        `json:"access_token,omitempty"`
	RefreshToken      string        `json:"refresh_token,omitempty"`
	IDToken           string        `json:"id_token,omitempty"`
	TokenType         string        `json:"token_type,omitempty"`
	ExpiresIn         int64         `json:"expires_in,omitempty"`
	SavedAt           time.Time     `json:"saved_at,omitempty"`
	ExpiresAt         time.Time     `json:"expires_at,omitempty"`
	EarliestRefreshAt time.Time     `json:"earliest_refresh_at,omitempty"`
	GrantedScopes     []string      `json:"granted_scopes,omitempty"`
	PlanUsageEnabled  bool          `json:"plan_usage_enabled"`
	Status            string        `json:"status"`
	LastErrorCode     string        `json:"last_error_code,omitempty"`
	LastErrorMessage  string        `json:"last_error_message,omitempty"`
	CachedModels      []CachedModel `json:"cached_models,omitempty"`
	ModelsSyncedAt    time.Time     `json:"models_synced_at,omitempty"`
}

type vaultPayload struct {
	HostID       string    `json:"ext_agent_host_id"`
	WelcomeAcked bool      `json:"welcome_acked"`
	Accounts     []Account `json:"accounts,omitempty"`
}

// PublicAccount is the safe frontend/API projection of Account. It never exposes tokens.
type PublicAccount struct {
	ID               string        `json:"id"`
	Label            string        `json:"label,omitempty"`
	Issuer           string        `json:"issuer"`
	Subject          string        `json:"subject"`
	Email            string        `json:"email,omitempty"`
	Name             string        `json:"name,omitempty"`
	ClientID         string        `json:"client_id"`
	HasRefreshToken  bool          `json:"has_refresh_token"`
	PlanUsageEnabled bool          `json:"plan_usage_enabled"`
	Status           string        `json:"status"`
	ExpiresAt        string        `json:"expires_at,omitempty"`
	SavedAt          string        `json:"saved_at,omitempty"`
	GrantedScopes    []string      `json:"granted_scopes,omitempty"`
	LastErrorCode    string        `json:"last_error_code,omitempty"`
	LastErrorMessage string        `json:"last_error_message,omitempty"`
	CachedModels     []CachedModel `json:"cached_models,omitempty"`
	ModelsSyncedAt   string        `json:"models_synced_at,omitempty"`
}

// PublicFlow is the safe status projection of an active/recent OAuth attempt.
// AuthorizeURL never includes id_token_hint.
type PublicFlow struct {
	FlowID         string         `json:"flow_id"`
	Mode           string         `json:"mode"`
	AccountID      string         `json:"account_id,omitempty"`
	RedirectURI    string         `json:"redirect_uri"`
	AuthorizeURL   string         `json:"authorize_url,omitempty"`
	BrowserOpened  bool           `json:"browser_opened"`
	ManualRequired bool           `json:"manual_required"`
	Status         string         `json:"status"`
	ErrorCode      string         `json:"error_code,omitempty"`
	ErrorMessage   string         `json:"error_message,omitempty"`
	Account        *PublicAccount `json:"account,omitempty"`
	ExpiresAt      string         `json:"expires_at"`
}

// PublicState summarizes ChatGPT OAuth connections and runtime environment constraints.
type PublicState struct {
	HostID                  string          `json:"ext_agent_host_id"`
	WelcomeAcked            bool            `json:"welcome_acked"`
	UsageManageURL          string          `json:"usage_manage_url"`
	DesktopBrowserSupported bool            `json:"desktop_browser_supported"`
	LoopbackRequest         bool            `json:"loopback_request"`
	CanStartOAuth           bool            `json:"can_start_oauth"`
	StartBlockReason        string          `json:"start_block_reason,omitempty"`
	Accounts                []PublicAccount `json:"accounts"`
	ActiveFlow              *PublicFlow     `json:"active_flow,omitempty"`
}

// StartFlowOptions parameterizes StartFlow.
type StartFlowOptions struct {
	Mode      string
	AccountID string
	Label     string
	Locale    i18n.Locale
	OpenLocal bool
}

// Error is a structured non-sensitive ChatGPT OAuth failure.
type Error struct {
	Code    string
	Message string
	Err     error
}

func (e *Error) Error() string {
	if e.Message != "" {
		return e.Message
	}
	if e.Err != nil {
		return e.Err.Error()
	}
	return "ChatGPT OAuth 授权失败"
}

func (e *Error) Unwrap() error { return e.Err }

// NonRetryable prevents model resilient retries/fallback on terminal OAuth failures.
func (e *Error) NonRetryable() bool {
	switch e.Code {
	case "reauth_required", "plan_disabled", "signed_out", "account_not_found",
		"invalid_grant", "invalid_refresh_token", "token_expired",
		"refresh_token_expired", "refresh_token_invalidated", "refresh_token_reused",
		"invalid_client", "identity_mismatch":
		return true
	default:
		return false
	}
}

func (a Account) Public() PublicAccount {
	out := PublicAccount{
		ID:               a.ID,
		Label:            a.Label,
		Issuer:           a.Issuer,
		Subject:          a.Subject,
		Email:            a.Email,
		Name:             a.Name,
		ClientID:         a.ClientID,
		HasRefreshToken:  a.RefreshToken != "",
		PlanUsageEnabled: a.PlanUsageEnabled,
		Status:           a.EffectiveStatus(),
		GrantedScopes:    slices.Clone(a.GrantedScopes),
		LastErrorCode:    a.LastErrorCode,
		LastErrorMessage: a.LastErrorMessage,
		CachedModels:     slices.Clone(a.CachedModels),
	}
	if !a.ExpiresAt.IsZero() {
		out.ExpiresAt = a.ExpiresAt.UTC().Format(time.RFC3339)
	}
	if !a.SavedAt.IsZero() {
		out.SavedAt = a.SavedAt.UTC().Format(time.RFC3339)
	}
	if !a.ModelsSyncedAt.IsZero() {
		out.ModelsSyncedAt = a.ModelsSyncedAt.UTC().Format(time.RFC3339)
	}
	return out
}

// EffectiveStatus returns a consistent status reflecting plan scope & token presence.
func (a Account) EffectiveStatus() string {
	switch a.Status {
	case StatusSignedOut, StatusReauthRequired:
		return a.Status
	}
	if !a.PlanUsageEnabled {
		return StatusPlanDisabled
	}
	if a.AccessToken == "" && a.RefreshToken == "" {
		return StatusReauthRequired
	}
	return StatusConnected
}

func toProviderModelSummaries(models []CachedModel) []provider.ModelSummary {
	out := make([]provider.ModelSummary, 0, len(models))
	for _, m := range models {
		out = append(out, provider.ModelSummary{ID: m.ID, DisplayName: m.DisplayName})
	}
	return out
}

func fromProviderModelSummaries(models []provider.ModelSummary) []CachedModel {
	out := make([]CachedModel, 0, len(models))
	for _, m := range models {
		id := strings.TrimSpace(m.ID)
		if id == "" {
			continue
		}
		name := strings.TrimSpace(m.DisplayName)
		if name == "" {
			name = id
		}
		out = append(out, CachedModel{ID: id, DisplayName: name})
	}
	return out
}
