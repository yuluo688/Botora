package httpapi

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"botora/internal/appsettings"
	"botora/internal/systemlog"
)

var (
	errAutoStartUnavailable = errors.New("当前运行方式不支持管理开机启动")
	errAutoStartUpdate      = errors.New("无法更新开机启动设置")
)

// SetAutoStart applies the saved preference before serving requests.
func (s *ApplicationSettings) SetAutoStart(apply func(bool) error) error {
	s.autoStart = apply
	return apply(s.current.AutoStartEnabled())
}

func (s *ApplicationSettings) SystemLog() *systemlog.File { return s.systemLog }

func (s *ApplicationSettings) saveWithSystemPreferences(next, old appsettings.Settings) error {
	autoStartChanged := next.AutoStartEnabled() != old.AutoStartEnabled()
	if autoStartChanged {
		if s.autoStart == nil {
			return errAutoStartUnavailable
		}
		if err := s.autoStart(next.AutoStartEnabled()); err != nil {
			return fmt.Errorf("%w: %w", errAutoStartUpdate, err)
		}
	}
	save := func() error {
		return s.vault.Save(next, next.XAccount != old.XAccount || next.XToken != old.XToken)
	}
	var err error
	if next.SystemLogEnabled() != old.SystemLogEnabled() {
		err = s.systemLog.Configure(next.SystemLogEnabled(), save)
	} else {
		err = save()
	}
	if err != nil && autoStartChanged {
		if rollbackErr := s.autoStart(old.AutoStartEnabled()); rollbackErr != nil {
			slog.Warn("无法恢复开机启动设置", "error", rollbackErr)
		}
	}
	return err
}

func (a *API) downloadSystemLog(w http.ResponseWriter, r *http.Request, _ authInfo) {
	data, err := a.settings.systemLog.Snapshot()
	switch {
	case errors.Is(err, systemlog.ErrDisabled):
		a.problem(w, r, 403, "system_log_disabled", systemlog.ErrDisabled.Error(), nil)
	case err != nil:
		a.problem(w, r, 500, "system_log_error", "无法读取系统日志", nil)
	default:
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="botora.log"`)
		_, _ = w.Write(data)
	}
}
