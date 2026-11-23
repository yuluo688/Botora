package httpapi

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"bothub/internal/store"
	"golang.org/x/crypto/bcrypt"
)

func (a *API) login(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != a.origin {
		a.problem(w, r, 403, "forbidden", "请求来源无效", nil)
		return
	}
	var in struct {
		Password    string `json:"password"`
		NewPassword string `json:"new_password"`
		Confirm     string `json:"confirm_password"`
	}
	if decode(w, r, &in) != nil || len(in.Password) > 72 || len(in.Password) == 0 {
		a.problem(w, r, 400, "invalid_request", "请输入有效密码", nil)
		return
	}
	a.loginMu.Lock()
	if time.Now().Before(a.nextLogin) {
		a.loginMu.Unlock()
		w.Header().Set("Retry-After", "2")
		a.problem(w, r, 429, "rate_limit", "请稍后再尝试登录", nil)
		return
	}
	a.nextLogin = time.Now().Add(2 * time.Second)
	a.loginMu.Unlock()
	a.passwordMu.Lock()
	defer a.passwordMu.Unlock()
	hash, err := a.db.Password()
	if err != nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte(in.Password)) != nil {
		a.problem(w, r, 401, "invalid_login", "密码错误或尚未设置管理员密码", nil)
		return
	}
	if minimum := PasswordMinimum(a.origin); len([]rune(in.Password)) < minimum {
		if in.NewPassword == "" {
			a.problem(w, r, 403, "password_upgrade_required", fmt.Sprintf("HTTPS 访问需要至少 %d 个字符的密码，请在此网页更新", minimum), nil)
			return
		}
		if !a.replacePassword(w, r, in.NewPassword, in.Confirm) {
			return
		}
	}
	a.issueSession(w, r, 200)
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
		"csrf":              csrf,
		"settings":          a.settings != nil,
		"password_minimum":  PasswordMinimum(a.origin),
		"chat":              a.tasks.ChatEnabled(),
		"chat_open":         a.tasks.ChatOpenEnabled(),
		"x_account_id":      a.tasks.XAccount(),
		"github_login":      a.tasks.ProfilesEnabled(),
		"workspace_patches": a.tasks.WorkspaceEnabled(),
		"desktop_editor":    a.tasks.DesktopEnabled(),
		"browser_login_url": a.tasks.BrowserLoginURL(),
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
