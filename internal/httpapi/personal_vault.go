package httpapi

import (
	"database/sql"
	"errors"
	"net/http"

	"botora/internal/appsettings"
	"botora/internal/store"
)

func (a *API) personalVaultEntries(w http.ResponseWriter, r *http.Request, _ authInfo) {
	entries, err := a.settings.vault.PersonalVaultEntries(r.Context())
	if err != nil {
		a.personalVaultError(w, r, err)
		return
	}
	jsonOut(w, http.StatusOK, entries)
}

func (a *API) personalVaultEntry(w http.ResponseWriter, r *http.Request, _ authInfo) {
	id := r.PathValue("id")
	if len(id) != 48 {
		a.personalVaultError(w, r, sql.ErrNoRows)
		return
	}
	entry, err := a.settings.vault.PersonalVaultEntry(r.Context(), id)
	if err != nil {
		a.personalVaultError(w, r, err)
		return
	}
	jsonOut(w, http.StatusOK, entry)
}

func (a *API) savePersonalVaultEntry(w http.ResponseWriter, r *http.Request, _ authInfo) {
	var in struct {
		Name     string                           `json:"name"`
		Fields   []appsettings.PersonalVaultField `json:"fields"`
		Revision int                              `json:"revision"`
	}
	id := r.PathValue("id")
	if decodeLimit(w, r, &in, 256<<10) != nil ||
		(r.Method == http.MethodPost && in.Revision != 0) ||
		(r.Method == http.MethodPut && (len(id) != 48 || in.Revision < 1)) {
		a.problem(w, r, 400, "invalid_request", "个人资料格式无效", nil)
		return
	}
	entry, err := a.settings.vault.SavePersonalVaultEntry(r.Context(), appsettings.PersonalVaultEntry{
		PersonalVaultSummary: appsettings.PersonalVaultSummary{ID: id, Name: in.Name, Revision: in.Revision},
		Fields:               in.Fields,
	})
	if err != nil {
		a.personalVaultError(w, r, err)
		return
	}
	status := http.StatusOK
	if r.Method == http.MethodPost {
		status = http.StatusCreated
	}
	jsonOut(w, status, entry)
}

func (a *API) deletePersonalVaultEntry(w http.ResponseWriter, r *http.Request, _ authInfo) {
	var in struct {
		Revision int `json:"revision"`
	}
	id := r.PathValue("id")
	if len(id) != 48 || decode(w, r, &in) != nil || in.Revision < 1 {
		a.problem(w, r, 400, "invalid_request", "个人资料格式无效", nil)
		return
	}
	if err := a.db.DeletePersonalVaultEntry(r.Context(), id, in.Revision); err != nil {
		a.personalVaultError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) personalVaultError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, appsettings.ErrPersonalVaultDetails):
		a.problem(w, r, 400, "invalid_request", err.Error(), nil)
	case errors.Is(err, sql.ErrNoRows):
		a.problem(w, r, 404, "not_found", "个人资料不存在", nil)
	case errors.Is(err, store.ErrConflict):
		a.problem(w, r, 409, "conflict", "个人资料已变更，请返回列表后重新打开", nil)
	default:
		a.problem(w, r, 500, "storage_error", "无法读取或保存个人资料，请检查本地存储", nil)
	}
}
