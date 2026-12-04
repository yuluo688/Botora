package httpapi

import (
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"botora/internal/i18n"
	"botora/internal/limits"
	"botora/internal/platform"
	"botora/internal/store"
	"botora/internal/tasks"
	"botora/internal/workspace"
)

func digest(value string) string { h := sha256.Sum256([]byte(value)); return hex.EncodeToString(h[:]) }

func jsonOut(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (a *API) limits() limits.Limits {
	if a != nil && a.db != nil {
		return a.db.Limits()
	}
	return limits.Default()
}

func (a *API) decode(w http.ResponseWriter, r *http.Request, dst any) error {
	return decodeLimit(w, r, dst, a.limits().StandardJSONMaxBytes)
}

func decodeLimit(w http.ResponseWriter, r *http.Request, dst any, limit int64) error {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		return err
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New("expected exactly one object")
	}
	return nil
}

func (a *API) problem(w http.ResponseWriter, r *http.Request, status int, code, message string, extra map[string]any) {
	if extra == nil {
		extra = map[string]any{}
	}
	extra["code"] = code
	extra["message"] = i18n.Localize(i18n.FromRequest(r), message)
	extra["request_id"] = store.ID()
	jsonOut(w, status, extra)
}

type authInfo struct{ owner, csrf, token string }
type authenticated func(http.ResponseWriter, *http.Request, authInfo)

func (a *API) auth(next authenticated) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookieName(r.Host, a.isHTTPSRequest(r)))
		if err != nil || len(c.Value) != 48 {
			a.problem(w, r, 401, "unauthorized", "请先登录", nil)
			return
		}
		id := digest(c.Value)
		csrf, err := a.db.Session(id)
		if errors.Is(err, sql.ErrNoRows) {
			a.problem(w, r, 401, "unauthorized", "会话已失效，请重新登录", nil)
			return
		}
		if err != nil {
			a.problem(w, r, 500, "storage_error", "暂时无法验证会话", nil)
			return
		}
		if r.Method != http.MethodGet && (!a.isAllowedRequestOrigin(r) || subtle.ConstantTimeCompare([]byte(csrf), []byte(r.Header.Get("X-CSRF-Token"))) != 1) {
			a.problem(w, r, 403, "forbidden", "请求来源或防伪令牌无效", nil)
			return
		}
		next(w, r, authInfo{owner: id, csrf: csrf, token: c.Value})
	}
}

func (a *API) fail(w http.ResponseWriter, r *http.Request, err error, id string) {
	var busy tasks.Busy
	switch {
	case errors.Is(err, sql.ErrNoRows):
		a.problem(w, r, 404, "not_found", "任务不存在", nil)
	case errors.As(err, &busy):
		a.problem(w, r, 409, "busy", err.Error(), map[string]any{"bot_id": busy.BotID})
	case errors.Is(err, store.ErrUpdateInProgress):
		a.problem(w, r, http.StatusServiceUnavailable, "update_in_progress", err.Error(), nil)
	case errors.Is(err, tasks.ErrBrowserCapacity):
		a.problem(w, r, 409, "capacity", err.Error(), nil)
	case errors.Is(err, store.ErrTooLarge), errors.Is(err, workspace.ErrTooLarge):
		a.problem(w, r, http.StatusRequestEntityTooLarge, "file_too_large", err.Error(), nil)
	case errors.Is(err, platform.ErrInsufficientDisk):
		a.problem(w, r, http.StatusInsufficientStorage, "insufficient_storage", err.Error(), nil)
	case errors.Is(err, store.ErrConflict), errors.Is(err, tasks.ErrControl):
		var extra map[string]any
		if id != "" {
			if t, lookupErr := a.db.Task(id); lookupErr == nil {
				extra = map[string]any{"task": t}
			}
		}
		a.problem(w, r, 409, "conflict", err.Error(), extra)
	case errors.Is(err, tasks.ErrWorkspaceUnavailable):
		a.problem(w, r, 409, "workspace_unavailable", err.Error(), nil)
	default:
		a.problem(w, r, 500, "internal_error", "操作失败，请查看状态后重试", nil)
	}
}
