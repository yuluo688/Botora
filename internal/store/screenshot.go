package store

import (
	"bytes"
	"database/sql"
	"errors"
	"image/jpeg"
	"net/url"
	"os"
	"strings"
)

type ScreenshotInfo struct {
	URL       string `json:"url"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	Workspace bool   `json:"workspace,omitempty"`
	Host      bool   `json:"host,omitempty"`
}

type PublicScreenshot struct {
	ScreenshotInfo
	JPEG []byte
}

func (s *Store) savePublicScreenshot(tx *sql.Tx, task string, shot PublicScreenshot) (string, error) {
	var valid bool
	switch {
	case shot.Workspace:
		u, err := url.Parse(shot.URL)
		valid = err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.User == nil && u.RawQuery == "" && u.Fragment == "" && u.Hostname() != "" && len(shot.URL) <= 8192
	case shot.Host:
		valid = strings.HasPrefix(shot.URL, "host://") && len(shot.URL) <= 256
	}
	maxBytes := s.limits.ScreenshotMaxBytes
	if !valid || len(shot.JPEG) == 0 || int64(len(shot.JPEG)) > maxBytes {
		return "", ErrConflict
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(shot.JPEG))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 32767 || cfg.Height > 32767 || int64(cfg.Width)*int64(cfg.Height) > 100_000_000 {
		return "", ErrConflict
	}
	key, err := s.writeMediaBytes(shot.JPEG, maxBytes)
	if err != nil {
		return "", err
	}
	if _, err = tx.Exec(`INSERT INTO public_screenshots(task_id,source_url,size_bytes,storage_key,width,height) VALUES(?,?,?,?,?,?)`,
		task, shot.URL, len(shot.JPEG), key, cfg.Width, cfg.Height); err != nil {
		return key, err
	}
	if shot.Workspace {
		err = event(tx, task, "workspace_screenshot", "已保存本任务持久浏览器页面截图，可能包含登录状态")
	} else if shot.Host {
		err = event(tx, task, "host_screenshot", "已保存本任务宿主机桌面截图")
	}
	return key, err
}

func (s *Store) ScreenshotInfo(task string) (*ScreenshotInfo, error) {
	var info ScreenshotInfo
	err := s.db.QueryRow(`SELECT source_url,width,height,EXISTS(SELECT 1 FROM task_events WHERE task_id=public_screenshots.task_id AND type='workspace_screenshot'),EXISTS(SELECT 1 FROM task_events WHERE task_id=public_screenshots.task_id AND type='host_screenshot') FROM public_screenshots WHERE task_id=?`, task).Scan(&info.URL, &info.Width, &info.Height, &info.Workspace, &info.Host)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &info, err
}

// OpenScreenshot opens the stored JPEG screenshot for streaming.
func (s *Store) OpenScreenshot(bot, task string) (*os.File, int64, error) {
	var key string
	var size int64
	err := s.db.QueryRow(`SELECT p.storage_key,p.size_bytes FROM public_screenshots p JOIN tasks t ON t.id=p.task_id
 WHERE t.bot_id=? AND t.id=? AND t.state IN ('succeeded','failed')`, bot, task).Scan(&key, &size)
	if err != nil {
		return nil, 0, err
	}
	f, err := s.openMedia(key)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, 0, sql.ErrNoRows
		}
		return nil, 0, err
	}
	return f, size, nil
}

func (s *Store) ScreenshotJPEG(bot, task string) ([]byte, error) {
	var key string
	err := s.db.QueryRow(`SELECT p.storage_key FROM public_screenshots p JOIN tasks t ON t.id=p.task_id
 WHERE t.bot_id=? AND t.id=? AND t.state IN ('succeeded','failed')`, bot, task).Scan(&key)
	if err != nil {
		return nil, err
	}
	data, err := s.readMediaBounded(key, s.limits.ScreenshotMaxBytes)
	if errors.Is(err, os.ErrNotExist) {
		return nil, sql.ErrNoRows
	}
	return data, err
}
