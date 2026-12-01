package httpapi

import (
	"database/sql"
	"errors"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"botora/internal/store"
	"golang.org/x/crypto/bcrypt"
)

func (a *API) login(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != a.origin {
		a.problem(w, r, 403, "forbidden", "请求来源无效", nil)
		return
	}
	var in struct {
		Password string `json:"password"`
	}
	if decode(w, r, &in) != nil || len(in.Password) > passwordMaxBytes || len(in.Password) == 0 {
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
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		a.problem(w, r, 500, "storage_error", "暂时无法验证密码", nil)
		return
	}
	if errors.Is(err, sql.ErrNoRows) || bcrypt.CompareHashAndPassword([]byte(hash), []byte(in.Password)) != nil {
		failed = err == nil
		a.problem(w, r, 401, "invalid_login", "密码错误或尚未设置管理员密码", nil)
		return
	}
	// Password changes and issuance must not race after verifying the hash.
	a.passwordMu.Lock()
	defer a.passwordMu.Unlock()
	current, err := a.db.Password()
	if err != nil || hash != current {
		a.problem(w, r, 401, "invalid_login", "密码错误或尚未设置管理员密码", nil)
		return
	}
	a.issueSession(w, r, 200)
}

func (a *API) loginClientIP(r *http.Request) netip.Addr {
	peer, _ := netip.ParseAddrPort(r.RemoteAddr)
	ip := peer.Addr().Unmap()
	if !ip.IsLoopback() || !strings.HasPrefix(a.origin, "https://") {
		return ip
	}
	switch a.loginIPHeader {
	case "X-Forwarded-For":
		values := r.Header.Values(a.loginIPHeader)
		if len(values) > 0 {
			raw := values[len(values)-1]
			client, _ := netip.ParseAddr(strings.TrimSpace(raw[strings.LastIndexByte(raw, ',')+1:]))
			return client.Unmap()
		}
	case "CF-Connecting-IP":
		if values := r.Header.Values(a.loginIPHeader); len(values) == 1 {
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

func (a *API) issueSession(w http.ResponseWriter, r *http.Request, status int) {
	token, csrf := store.ID(), store.ID()
	const duration = 12 * time.Hour
	if err := a.db.AddSession(digest(token), csrf, time.Now().Add(duration).Unix()); err != nil {
		a.problem(w, r, 500, "storage_error", "暂时无法登录", nil)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: cookie, Value: token, Path: "/", HttpOnly: true, Secure: strings.HasPrefix(a.origin, "https:"), SameSite: http.SameSiteStrictMode, MaxAge: int(duration.Seconds())})
	jsonOut(w, status, a.sessionInfo(csrf))
}

func (a *API) session(w http.ResponseWriter, _ *http.Request, info authInfo) {
	jsonOut(w, 200, a.sessionInfo(info.csrf))
}

func (a *API) sessionInfo(csrf string) map[string]any {
	return map[string]any{
		"csrf":                csrf,
		"settings":            a.settings != nil,
		"password_minimum":    passwordMinimum,
		"chat":                a.tasks.ChatEnabled(),
		"chat_open":           a.tasks.ChatOpenEnabled(),
		"x_account_id":        a.tasks.XAccount(),
		"github_login":        a.tasks.ProfilesEnabled(),
		"workspace_patches":   a.tasks.WorkspaceEnabled(),
		"desktop_editor":      a.tasks.DesktopEnabled(),
		"browser_login_url":   a.tasks.BrowserLoginURL(),
		"token_usage_enabled": a.tasks.TokenUsageEnabled(),
	}
}

func (a *API) logout(w http.ResponseWriter, r *http.Request, info authInfo) {
	if err := a.db.DeleteSession(info.owner); err != nil {
		a.problem(w, r, 500, "storage_error", "注销失败，请重试", nil)
		return
	}
	if a.tasks != nil {
		a.tasks.RevokeOwner(info.owner)
	}
	http.SetCookie(w, &http.Cookie{Name: cookie, Path: "/", HttpOnly: true, Secure: strings.HasPrefix(a.origin, "https:"), SameSite: http.SameSiteStrictMode, MaxAge: -1})
	w.WriteHeader(204)
}
