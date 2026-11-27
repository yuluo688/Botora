package httpapi

import (
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"botora/internal/store"
	"botora/internal/tasks"
	"golang.org/x/crypto/bcrypt"
)

func PasswordMinimum(origin string) int {
	// HTTP origins are restricted by config to a loopback listener.
	if strings.HasPrefix(origin, "http://") {
		return 8
	}
	return 14
}

func HashPassword(password, origin string) (string, error) {
	minimum := PasswordMinimum(origin)
	if len([]rune(password)) < minimum || len(password) > 72 {
		return "", fmt.Errorf("密码至少 %d 个字符，且不超过 72 字节", minimum)
	}
	b, err := bcrypt.GenerateFromPassword([]byte(password), 12)
	return string(b), err
}

func digest(value string) string { h := sha256.Sum256([]byte(value)); return hex.EncodeToString(h[:]) }

func jsonOut(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func decode(w http.ResponseWriter, r *http.Request, dst any) error {
	return decodeLimit(w, r, dst, 16<<10)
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

func (a *API) problem(w http.ResponseWriter, _ *http.Request, status int, code, message string, extra map[string]any) {
	if extra == nil {
		extra = map[string]any{}
	}
	extra["code"] = code
	extra["message"] = message
	extra["request_id"] = store.ID()
	jsonOut(w, status, extra)
}

type authInfo struct{ owner, csrf string }
type authenticated func(http.ResponseWriter, *http.Request, authInfo)

func (a *API) auth(next authenticated) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(cookie)
		if err != nil || len(c.Value) != 48 {
			a.problem(w, r, 401, "unauthorized", "请先登录", nil)
			return
		}
		id := digest(c.Value)
		csrf, err := a.db.Session(id)
		if err != nil {
			a.problem(w, r, 401, "unauthorized", "会话已失效，请重新登录", nil)
			return
		}
		if r.Method != http.MethodGet && (r.Header.Get("Origin") != a.origin || subtle.ConstantTimeCompare([]byte(csrf), []byte(r.Header.Get("X-CSRF-Token"))) != 1) {
			a.problem(w, r, 403, "forbidden", "请求来源或防伪令牌无效", nil)
			return
		}
		next(w, r, authInfo{id, csrf})
	}
}

func (a *API) fail(w http.ResponseWriter, r *http.Request, err error, id string) {
	var busy tasks.Busy
	switch {
	case errors.Is(err, sql.ErrNoRows):
		a.problem(w, r, 404, "not_found", "任务不存在", nil)
	case errors.As(err, &busy):
		a.problem(w, r, 409, "busy", err.Error(), map[string]any{"bot_id": busy.BotID})
	case errors.Is(err, store.ErrQueueFull), errors.Is(err, store.ErrRoutineLimit), errors.Is(err, tasks.ErrBrowserCapacity):
		a.problem(w, r, 409, "capacity", err.Error(), nil)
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
