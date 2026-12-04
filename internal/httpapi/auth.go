package httpapi

import (
	"database/sql"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"botora/internal/store"
	"botora/internal/tailscale"
	"golang.org/x/crypto/bcrypt"
)

func (a *API) login(w http.ResponseWriter, r *http.Request) {
	if !a.isAllowedRequestOrigin(r) {
		a.problem(w, r, 403, "forbidden", "请求来源无效", nil)
		return
	}
	var in struct {
		Password string `json:"password"`
	}
	if a.decode(w, r, &in) != nil || len(in.Password) > passwordMaxBytes || len(in.Password) == 0 {
		a.problem(w, r, 400, "invalid_request", "请输入有效密码", nil)
		return
	}
	ip := a.loginClientIP(r)
	if !a.beginLogin(ip) {
		w.Header().Set("Retry-After", "2")
		a.problem(w, r, 429, "rate_limit", "请稍后再尝试登录", nil)
		return
	}
	failed := false
	defer func() { a.endLogin(ip, failed) }()
	hash, err := a.db.Password()
	if errors.Is(err, sql.ErrNoRows) {
		a.problem(w, r, 409, "setup_required", "尚未设置管理员密码，请先完成首次初始化", nil)
		return
	}
	if err != nil {
		a.problem(w, r, 500, "storage_error", "暂时无法验证密码", nil)
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(in.Password)) != nil {
		failed = true
		a.problem(w, r, 401, "invalid_login", "密码错误", nil)
		return
	}
	// Password changes and issuance must not race after verifying the hash.
	a.passwordMu.Lock()
	defer a.passwordMu.Unlock()
	current, err := a.db.Password()
	if errors.Is(err, sql.ErrNoRows) {
		a.problem(w, r, 409, "setup_required", "尚未设置管理员密码，请先完成首次初始化", nil)
		return
	}
	if err != nil {
		a.problem(w, r, 500, "storage_error", "暂时无法验证密码", nil)
		return
	}
	if hash != current {
		failed = true
		a.problem(w, r, 401, "invalid_login", "密码错误", nil)
		return
	}
	a.issueSession(w, r, 200)
}

func (a *API) loginClientIP(r *http.Request) netip.Addr {
	peer, _ := netip.ParseAddrPort(r.RemoteAddr)
	ip := peer.Addr().Unmap()
	if !ip.IsLoopback() || (!strings.HasPrefix(a.origin, "https://") && !a.isHTTPSRequest(r)) {
		return ip
	}
	header := a.loginIPHeader
	if header == "" && a.hasClientServe() && r.Header.Get("X-Forwarded-For") != "" {
		header = "X-Forwarded-For"
	}
	switch header {
	case "X-Forwarded-For":
		values := r.Header.Values(header)
		if len(values) > 0 {
			raw := values[len(values)-1]
			client, _ := netip.ParseAddr(strings.TrimSpace(raw[strings.LastIndexByte(raw, ',')+1:]))
			return client.Unmap()
		}
	case "CF-Connecting-IP":
		if values := r.Header.Values(header); len(values) == 1 {
			client, _ := netip.ParseAddr(strings.TrimSpace(values[0]))
			return client.Unmap()
		}
	}
	// A shared proxy address does not identify an individual client.
	return netip.Addr{}
}

func (a *API) beginLogin(ip netip.Addr) bool {
	a.loginMu.Lock()
	defer a.loginMu.Unlock()
	now := time.Now()
	for key, until := range a.loginAttempts {
		if !until.IsZero() && !now.Before(until) {
			delete(a.loginAttempts, key)
		}
	}
	if _, exists := a.loginAttempts[ip]; exists {
		return false
	}
	select {
	case a.loginSlots <- struct{}{}:
		if ip.IsValid() {
			a.loginAttempts[ip] = time.Time{}
		}
		return true
	default:
		return false
	}
}

func (a *API) endLogin(ip netip.Addr, failed bool) {
	a.loginMu.Lock()
	defer a.loginMu.Unlock()
	<-a.loginSlots
	if failed && ip.IsValid() {
		a.loginAttempts[ip] = time.Now().Add(2 * time.Second)
	} else {
		delete(a.loginAttempts, ip)
	}
}

const sessionDuration = 30 * 24 * time.Hour

func sessionCookieName(host string, secure bool) string {
	if name, _, err := net.SplitHostPort(host); err == nil {
		host = name
	}
	// Browsers share cookies across ports and won't overwrite a Secure cookie from HTTP.
	if !secure && tailscale.IsTailscaleDomain(host) {
		return "botora_session_tailnet_http"
	}
	return cookie
}

func (a *API) setSessionCookie(w http.ResponseWriter, r *http.Request, token string, maxAgeSeconds int) {
	secure := a.isHTTPSRequest(r)
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName(r.Host, secure),
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteStrictMode,
		MaxAge:   maxAgeSeconds,
	})
}

func (a *API) issueSession(w http.ResponseWriter, r *http.Request, status int) {
	token, csrf := store.ID(), store.ID()
	if err := a.db.AddSession(digest(token), csrf, time.Now().Add(sessionDuration).Unix()); err != nil {
		a.problem(w, r, 500, "storage_error", "暂时无法登录", nil)
		return
	}
	a.setSessionCookie(w, r, token, int(sessionDuration.Seconds()))
	jsonOut(w, status, a.sessionInfo(csrf))
}

func (a *API) session(w http.ResponseWriter, r *http.Request, info authInfo) {
	if err := a.db.ExtendSession(info.owner, time.Now().Add(sessionDuration).Unix()); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			a.problem(w, r, 401, "unauthorized", "会话已失效，请重新登录", nil)
		} else {
			a.problem(w, r, 500, "storage_error", "暂时无法续期会话", nil)
		}
		return
	}
	a.setSessionCookie(w, r, info.token, int(sessionDuration.Seconds()))
	jsonOut(w, 200, a.sessionInfo(info.csrf))
}

func (a *API) sessionInfo(csrf string) map[string]any {
	return map[string]any{
		"csrf":                csrf,
		"settings":            a.settings != nil,
		"password_minimum":    passwordMinimum,
		"chat":                a.tasks.ChatEnabled(),
		"chat_open":           a.tasks.ChatOpenEnabled(),
		"token_usage_enabled": a.tasks.TokenUsageEnabled(),
		"limits":              a.limits(),
	}
}

func (a *API) getLimits(w http.ResponseWriter, _ *http.Request, _ authInfo) {
	jsonOut(w, 200, a.limits())
}

func (a *API) logout(w http.ResponseWriter, r *http.Request, info authInfo) {
	if err := a.db.DeleteSession(info.owner); err != nil {
		a.problem(w, r, 500, "storage_error", "注销失败，请重试", nil)
		return
	}
	if a.tasks != nil {
		a.tasks.RevokeOwner(info.owner)
	}
	a.setSessionCookie(w, r, "", -1)
	w.WriteHeader(204)
}
