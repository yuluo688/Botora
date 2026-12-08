package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"botora/internal/chatgptoauth"
	"botora/internal/i18n"
	"botora/internal/provider"
)

func (a *API) isOAuthLoopbackAccess(r *http.Request) bool {
	if r == nil {
		return false
	}
	origin := a.requestOrigin(r)
	return loopbackOrigin(origin) && unproxiedLoopback(r)
}

func (a *API) chatgptOAuthState(w http.ResponseWriter, r *http.Request, _ authInfo) {
	if a.settings == nil || a.settings.chatgptOAuth == nil {
		a.problem(w, r, 404, "not_found", "未启用 ChatGPT OAuth", nil)
		return
	}
	st, err := a.settings.chatgptOAuth.PublicState(r.Context(), a.isOAuthLoopbackAccess(r))
	if err != nil {
		a.problem(w, r, 500, "chatgpt_oauth_error", "无法读取 ChatGPT OAuth 状态", nil)
		return
	}
	jsonOut(w, 200, localizeChatGPTOAuthState(i18n.FromRequest(r), &st))
}

func (a *API) chatgptOAuthWelcomeAck(w http.ResponseWriter, r *http.Request, _ authInfo) {
	if a.settings == nil || a.settings.chatgptOAuth == nil {
		a.problem(w, r, 404, "not_found", "未启用 ChatGPT OAuth", nil)
		return
	}
	if err := a.settings.chatgptOAuth.AckWelcome(r.Context()); err != nil {
		a.problem(w, r, 500, "storage_error", "无法保存 ChatGPT 首次提示确认状态", nil)
		return
	}
	st, err := a.settings.chatgptOAuth.PublicState(r.Context(), a.isOAuthLoopbackAccess(r))
	if err != nil {
		a.problem(w, r, 500, "chatgpt_oauth_error", "无法读取 ChatGPT OAuth 状态", nil)
		return
	}
	jsonOut(w, 200, localizeChatGPTOAuthState(i18n.FromRequest(r), &st))
}

func (a *API) chatgptOAuthStartFlow(w http.ResponseWriter, r *http.Request, _ authInfo) {
	if a.settings == nil || a.settings.chatgptOAuth == nil {
		a.problem(w, r, 404, "not_found", "未启用 ChatGPT OAuth", nil)
		return
	}
	var in struct {
		Mode      string `json:"mode"`
		AccountID string `json:"account_id"`
		Label     string `json:"label"`
	}
	if a.decode(w, r, &in) != nil {
		a.problem(w, r, 400, "invalid_request", "OAuth 授权请求参数格式无效", nil)
		return
	}
	flow, err := a.settings.chatgptOAuth.StartFlow(r.Context(), chatgptoauth.StartFlowOptions{
		Mode:      strings.TrimSpace(in.Mode),
		AccountID: strings.TrimSpace(in.AccountID),
		Label:     strings.TrimSpace(in.Label),
		Locale:    i18n.FromRequest(r),
		OpenLocal: a.isOAuthLoopbackAccess(r),
	})
	if err != nil {
		a.writeChatGPTOAuthError(w, r, "oauth_start_failed", err)
		return
	}
	jsonOut(w, 200, localizeChatGPTOAuthFlow(i18n.FromRequest(r), flow))
}

func (a *API) chatgptOAuthCompleteFlowCallback(w http.ResponseWriter, r *http.Request, _ authInfo) {
	if a.settings == nil || a.settings.chatgptOAuth == nil {
		a.problem(w, r, 404, "not_found", "未启用 ChatGPT OAuth", nil)
		return
	}
	var in struct {
		CallbackURL string `json:"callback_url"`
	}
	if a.decode(w, r, &in) != nil {
		a.problem(w, r, 400, "invalid_request", "OAuth 回调请求参数格式无效", nil)
		return
	}
	flowID := strings.TrimSpace(r.PathValue("id"))
	flow, err := a.settings.chatgptOAuth.CompleteFlowCallback(r.Context(), flowID, in.CallbackURL)
	if err != nil {
		a.writeChatGPTOAuthError(w, r, "oauth_callback_failed", err)
		return
	}
	jsonOut(w, 200, localizeChatGPTOAuthFlow(i18n.FromRequest(r), flow))
}

func (a *API) chatgptOAuthFlowStatus(w http.ResponseWriter, r *http.Request, _ authInfo) {
	if a.settings == nil || a.settings.chatgptOAuth == nil {
		a.problem(w, r, 404, "not_found", "未启用 ChatGPT OAuth", nil)
		return
	}
	flowID := strings.TrimSpace(r.PathValue("id"))
	flow, ok := a.settings.chatgptOAuth.FlowStatus(r.Context(), flowID)
	if !ok {
		a.problem(w, r, 404, "flow_not_found", "授权流程不存在或已清理", nil)
		return
	}
	jsonOut(w, 200, localizeChatGPTOAuthFlow(i18n.FromRequest(r), flow))
}

func (a *API) chatgptOAuthCancelFlow(w http.ResponseWriter, r *http.Request, _ authInfo) {
	if a.settings == nil || a.settings.chatgptOAuth == nil {
		a.problem(w, r, 404, "not_found", "未启用 ChatGPT OAuth", nil)
		return
	}
	flowID := strings.TrimSpace(r.PathValue("id"))
	flow, ok := a.settings.chatgptOAuth.CancelFlow(r.Context(), flowID)
	if !ok {
		a.problem(w, r, 404, "flow_not_found", "授权流程不存在或已结束", nil)
		return
	}
	jsonOut(w, 200, localizeChatGPTOAuthFlow(i18n.FromRequest(r), flow))
}

func (a *API) chatgptOAuthDiscoverModels(w http.ResponseWriter, r *http.Request, _ authInfo) {
	if a.settings == nil || a.settings.chatgptOAuth == nil {
		a.problem(w, r, 404, "not_found", "未启用 ChatGPT OAuth", nil)
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	res, acct, err := a.settings.chatgptOAuth.DiscoverModels(r.Context(), accountID)
	if err != nil {
		a.writeChatGPTOAuthError(w, r, "model_discovery_failed", err)
		return
	}
	jsonOut(w, 200, map[string]any{
		"ok":         true,
		"account":    localizeChatGPTOAuthAccount(i18n.FromRequest(r), acct),
		"models":     res.Models,
		"latency_ms": res.LatencyMS,
	})
}

func (a *API) chatgptOAuthRenameAccount(w http.ResponseWriter, r *http.Request, _ authInfo) {
	if a.settings == nil || a.settings.chatgptOAuth == nil {
		a.problem(w, r, 404, "not_found", "未启用 ChatGPT OAuth", nil)
		return
	}
	var in struct {
		Label string `json:"label"`
	}
	if a.decode(w, r, &in) != nil {
		a.problem(w, r, 400, "invalid_request", "账号名称格式无效", nil)
		return
	}
	acct, err := a.settings.chatgptOAuth.RenameAccount(r.Context(), strings.TrimSpace(r.PathValue("id")), in.Label)
	if err != nil {
		a.writeChatGPTOAuthError(w, r, "rename_failed", err)
		return
	}
	jsonOut(w, 200, map[string]any{"ok": true, "account": localizeChatGPTOAuthAccount(i18n.FromRequest(r), acct)})
}

func (a *API) chatgptOAuthLogoutAccount(w http.ResponseWriter, r *http.Request, _ authInfo) {
	if a.settings == nil || a.settings.chatgptOAuth == nil {
		a.problem(w, r, 404, "not_found", "未启用 ChatGPT OAuth", nil)
		return
	}
	acct, warnErr := a.settings.chatgptOAuth.RevokeAndSignOut(r.Context(), strings.TrimSpace(r.PathValue("id")))
	if acct.ID == "" && warnErr != nil {
		a.writeChatGPTOAuthError(w, r, "logout_failed", warnErr)
		return
	}
	warning := ""
	if warnErr != nil {
		warning = i18n.Tr(i18n.FromRequest(r), "已清除本地 ChatGPT 登录凭据，但远端撤销请求未成功，如需彻底取消授权可前往 ChatGPT 账户安全页处理。")
	}
	jsonOut(w, 200, map[string]any{"ok": true, "account": localizeChatGPTOAuthAccount(i18n.FromRequest(r), acct), "warning": warning})
}

func (a *API) chatgptOAuthRemoveAccount(w http.ResponseWriter, r *http.Request, _ authInfo) {
	if a.settings == nil || a.settings.chatgptOAuth == nil {
		a.problem(w, r, 404, "not_found", "未启用 ChatGPT OAuth", nil)
		return
	}
	accountID := strings.TrimSpace(r.PathValue("id"))
	a.settings.mu.Lock()
	for _, p := range a.settings.current.Providers {
		if p.AuthType == provider.AuthTypeChatGPTOAuth && p.OAuthAccountID == accountID {
			a.settings.mu.Unlock()
			a.problem(w, r, 409, "account_in_use", "该 ChatGPT 账号正被模型提供商“"+p.Name+"”绑定使用，请先解除绑定或删除对应提供商后再移除账号。", nil)
			return
		}
	}
	a.settings.mu.Unlock()

	if err := a.settings.chatgptOAuth.RemoveAccount(r.Context(), accountID); err != nil {
		a.writeChatGPTOAuthError(w, r, "remove_failed", err)
		return
	}
	jsonOut(w, 200, map[string]any{"ok": true})
}

func (a *API) writeChatGPTOAuthError(w http.ResponseWriter, r *http.Request, defaultCode string, err error) {
	var oauthErr *chatgptoauth.Error
	if errors.As(err, &oauthErr) {
		code := oauthErr.Code
		if code == "" {
			code = defaultCode
		}
		a.problem(w, r, chatGPTOAuthHTTPStatus(code, oauthErr), code, oauthErr.Error(), nil)
		return
	}
	var httpErr provider.HTTPError
	if errors.As(err, &httpErr) {
		code := httpErr.Code
		if code == "" {
			code = defaultCode
		}
		switch httpErr.Code {
		case "subscription_sharing_user_not_eligible", "subscription_sharing_user_unavailable":
			a.problem(w, r, 403, code, "当前 ChatGPT 账号或工作区暂不符合订阅额度共享条件（"+httpErr.Code+"）。", nil)
			return
		case "subscription_sharing_usage_limit_exceeded":
			a.problem(w, r, 429, code, "ChatGPT 订阅套餐额度已达上限，请前往 chatgpt.com/settings/usage 查看用量。", nil)
			return
		case "chatpass_v2_scope_not_authorized", "chatpass_v2_invalid_authorization_context", "subscription_sharing_invalid_user":
			a.problem(w, r, 403, code, "ChatGPT 授权权限不足或已失效，请重新授权。", nil)
			return
		}
		switch httpErr.Status {
		case http.StatusUnauthorized:
			a.problem(w, r, 401, code, "ChatGPT 访问令牌已失效（HTTP 401），请重新登录授权。", nil)
		case http.StatusForbidden:
			a.problem(w, r, 403, code, "当前 ChatGPT 账号无权访问订阅模型接口（HTTP 403）。", nil)
		case http.StatusTooManyRequests:
			a.problem(w, r, 429, code, "ChatGPT 请求过于频繁或超出限额（HTTP 429），请稍后再试。", nil)
		default:
			a.problem(w, r, 502, code, httpErr.Error(), nil)
		}
		return
	}
	if errors.Is(err, context.DeadlineExceeded) {
		a.problem(w, r, http.StatusGatewayTimeout, "timeout", "连接 OpenAI 服务超时，请检查网络或代理设置后重试。", nil)
		return
	}
	if errors.Is(err, provider.ErrConnection) {
		a.problem(w, r, 502, "connection_error", "无法连接 OpenAI 服务，请检查网络或代理设置。", nil)
		return
	}
	if errors.Is(err, provider.ErrReadResponse) || errors.Is(err, provider.ErrInvalidResponse) {
		a.problem(w, r, 502, "bad_gateway", "OpenAI 服务响应异常，请稍后重试。", nil)
		return
	}
	a.problem(w, r, 400, defaultCode, err.Error(), nil)
}

func chatGPTOAuthHTTPStatus(code string, err error) int {
	if code == "account_not_found" || code == "flow_not_found" {
		return http.StatusNotFound
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return http.StatusGatewayTimeout
	}
	var httpErr provider.HTTPError
	if errors.As(err, &httpErr) {
		switch {
		case httpErr.Status == http.StatusTooManyRequests:
			return http.StatusTooManyRequests
		case httpErr.Status == http.StatusRequestTimeout:
			return http.StatusGatewayTimeout
		case httpErr.Status >= 500:
			return http.StatusBadGateway
		}
		if oauthErr, ok := err.(*chatgptoauth.Error); !ok || !oauthErr.NonRetryable() {
			if httpErr.Status != http.StatusBadRequest && httpErr.Status > 0 {
				return http.StatusBadGateway
			}
		}
	}
	if errors.Is(err, provider.ErrConnection) || errors.Is(err, provider.ErrReadResponse) || errors.Is(err, provider.ErrInvalidResponse) {
		return http.StatusBadGateway
	}
	return http.StatusBadRequest
}
