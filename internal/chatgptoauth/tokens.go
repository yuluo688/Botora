package chatgptoauth

import (
	"context"
	"slices"
	"strings"
	"sync"
	"time"

	"botora/internal/provider"
)

const accessTokenRefreshWindow = 60 * time.Second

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
