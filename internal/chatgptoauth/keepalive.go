package chatgptoauth

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"time"
)

const (
	keepAliveDefaultInterval    = 5 * time.Minute
	keepAliveDefaultRefreshLead = 10 * time.Minute
	keepAliveMaxBackoff         = 30 * time.Minute
)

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
