package httpapi

import (
	"errors"
	"net/http"

	"botora/internal/appsettings"
	"botora/internal/buildinfo"
	"botora/internal/i18n"
	"botora/internal/store"
	"botora/internal/updater"
)

func (a *API) systemUpdateStatus(w http.ResponseWriter, r *http.Request, _ authInfo) {
	loc := i18n.FromRequest(r)
	if a.updater == nil {
		env := updater.DetectEnvironment("", buildinfo.Version, false)
		prefs := (appsettings.Settings{}).UpdatePrefs()
		if a.settings != nil {
			prefs = a.settings.UpdatePreferences()
		}
		jsonOut(w, http.StatusOK, localizeUpdateStatus(loc, updater.Status{
			CurrentVersion: buildinfo.Version,
			Commit:         buildinfo.Commit,
			SchemaVersion:  store.SchemaVersion(),
			InstallKind:    env.Kind,
			CanSelfUpdate:  false,
			CanSelfRestart: false,
			EnvReason:      env.Reason,
			State:          updater.StateIdle,
			Preferences:    prefs,
		}))
		return
	}
	jsonOut(w, http.StatusOK, localizeUpdateStatus(loc, a.updater.Status()))
}

func (a *API) systemUpdateCheck(w http.ResponseWriter, r *http.Request, _ authInfo) {
	if a.updater == nil {
		a.problem(w, r, http.StatusServiceUnavailable, "updater_unavailable", "当前运行实例未启用系统更新服务", nil)
		return
	}
	loc := i18n.FromRequest(r)
	status, err := a.updater.CheckNow(r.Context())
	if err != nil {
		a.problem(w, r, http.StatusBadGateway, "update_check_failed", err.Error(), map[string]any{"status": localizeUpdateStatus(loc, status)})
		return
	}
	jsonOut(w, http.StatusOK, localizeUpdateStatus(loc, status))
}

func (a *API) systemUpdateDownload(w http.ResponseWriter, r *http.Request, _ authInfo) {
	if a.updater == nil {
		a.problem(w, r, http.StatusServiceUnavailable, "updater_unavailable", "当前运行实例未启用系统更新服务", nil)
		return
	}
	loc := i18n.FromRequest(r)
	status, err := a.updater.DownloadNow(r.Context())
	if err != nil {
		code := http.StatusBadGateway
		problemCode := "update_download_failed"
		if errors.Is(err, updater.ErrSchemaMismatch) {
			code = http.StatusConflict
			problemCode = "schema_mismatch"
		}
		a.problem(w, r, code, problemCode, err.Error(), map[string]any{"status": localizeUpdateStatus(loc, status)})
		return
	}
	jsonOut(w, http.StatusOK, localizeUpdateStatus(loc, status))
}

func (a *API) systemUpdateApply(w http.ResponseWriter, r *http.Request, _ authInfo) {
	if a.updater == nil {
		a.problem(w, r, http.StatusServiceUnavailable, "updater_unavailable", "当前运行实例未启用系统更新服务", nil)
		return
	}
	var req updater.ApplyRequest
	if r.ContentLength != 0 {
		if a.decode(w, r, &req) != nil {
			a.problem(w, r, http.StatusBadRequest, "invalid_request", "更新执行参数格式无效", nil)
			return
		}
	}
	loc := i18n.FromRequest(r)
	status, err := a.updater.Apply(req)
	if err != nil {
		localizedStatus := localizeUpdateStatus(loc, status)
		switch {
		case errors.Is(err, updater.ErrApplyBlocked):
			a.problem(w, r, http.StatusConflict, "update_blocked", err.Error(), map[string]any{"status": localizedStatus})
		case errors.Is(err, updater.ErrSchemaMismatch):
			a.problem(w, r, http.StatusConflict, "schema_mismatch", err.Error(), map[string]any{"status": localizedStatus})
		default:
			a.problem(w, r, http.StatusBadRequest, "update_apply_failed", err.Error(), map[string]any{"status": localizedStatus})
		}
		return
	}
	httpStatus := http.StatusAccepted
	if status.WaitIdlePending {
		httpStatus = http.StatusOK
	}
	jsonOut(w, httpStatus, localizeUpdateStatus(loc, status))
}

func (a *API) systemUpdateCancelWait(w http.ResponseWriter, r *http.Request, _ authInfo) {
	if a.updater == nil {
		a.problem(w, r, http.StatusServiceUnavailable, "updater_unavailable", "当前运行实例未启用系统更新服务", nil)
		return
	}
	jsonOut(w, http.StatusOK, localizeUpdateStatus(i18n.FromRequest(r), a.updater.CancelWaitIdle()))
}
