package chatgptoauth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"botora/internal/provider"
)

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

func randomHexID(prefix string, numBytes int) (string, error) {
	b := make([]byte, numBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(b), nil
}

func nonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}
