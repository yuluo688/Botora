package httpapi

import (
	"database/sql"
	"errors"
	"net/http"

	"botora/internal/appsettings"
	"botora/internal/store"
)

func (a *API) websiteLogins(w http.ResponseWriter, r *http.Request, _ authInfo) {
	items, err := a.db.WebsiteLogins(r.Context())
	if err != nil {
		a.websiteLoginError(w, r, err)
		return
	}
	jsonOut(w, http.StatusOK, items)
}

func (a *API) saveWebsiteLogin(w http.ResponseWriter, r *http.Request, _ authInfo) {
	var in struct {
		Name     string  `json:"name"`
		LoginURL string  `json:"login_url"`
		BotID    string  `json:"bot_id"` // Accepted from older clients.
		Username *string `json:"username"`
		Password string  `json:"password"`
		Revision int     `json:"revision"`
	}
	id := r.PathValue("id")
	if decode(w, r, &in) != nil ||
		(r.Method == http.MethodPost && in.Revision != 0) ||
		(r.Method == http.MethodPut && (len(id) != 48 || in.Revision < 1)) {
		a.problem(w, r, 400, "invalid_request", "密码库条目格式无效", nil)
		return
	}
	item, err := a.settings.websiteVault.Save(r.Context(), store.WebsiteLogin{
		ID: id, Name: in.Name, LoginURL: in.LoginURL, Revision: in.Revision,
	}, in.Username, in.Password)
	if err != nil {
		a.websiteLoginError(w, r, err)
		return
	}
	status := http.StatusOK
	if r.Method == http.MethodPost {
		status = http.StatusCreated
	}
	jsonOut(w, status, item)
}

func (a *API) deleteWebsiteLogin(w http.ResponseWriter, r *http.Request, _ authInfo) {
	var in struct {
		Revision int `json:"revision"`
	}
	id := r.PathValue("id")
	if len(id) != 48 || decode(w, r, &in) != nil || in.Revision < 1 {
		a.problem(w, r, 400, "invalid_request", "密码库条目格式无效", nil)
		return
	}
	if err := a.settings.websiteVault.Delete(r.Context(), id, in.Revision); err != nil {
		a.websiteLoginError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) websiteLoginError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, appsettings.ErrWebsiteLoginURL), errors.Is(err, appsettings.ErrWebsiteLoginDetails),
		errors.Is(err, appsettings.ErrWebsiteLoginPasswordRequired):
		a.problem(w, r, 400, "invalid_request", err.Error(), nil)
	case errors.Is(err, store.ErrWebsiteLoginExists):
		a.problem(w, r, 409, "conflict", err.Error(), nil)
	case errors.Is(err, sql.ErrNoRows), errors.Is(err, store.ErrConflict):
		a.problem(w, r, 409, "conflict", "密码库条目已变更，请重新读取", nil)
	default:
		a.problem(w, r, 500, "storage_error", "无法读取或保存密码库，请检查本地存储", nil)
	}
}
