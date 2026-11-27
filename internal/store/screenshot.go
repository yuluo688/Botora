package store

import (
	"bytes"
	"database/sql"
	"errors"
	"image/jpeg"
	"net/url"
	"strings"

	"botora/internal/sites"
)

type ScreenshotInfo struct {
	URL       string `json:"url"`
	Reopened  bool   `json:"reopened,omitempty"`
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	Workspace bool   `json:"workspace,omitempty"`
	Host      bool   `json:"host,omitempty"`
}

type PublicScreenshot struct {
	ScreenshotInfo
	JPEG []byte
}

func savePublicScreenshot(tx *sql.Tx, task string, shot PublicScreenshot) error {
	site, ok := sites.PublicWeb(shot.URL)
	valid := ok && site.URL == shot.URL && !sites.IsAccessPage("", shot.URL)
	if shot.Workspace {
		u, err := url.Parse(shot.URL)
		valid = err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.User == nil && u.RawQuery == "" && u.Fragment == "" && u.Hostname() != "" && len(shot.URL) <= 8192
	} else if shot.Host {
		valid = strings.HasPrefix(shot.URL, "host://") && len(shot.URL) <= 256
	}
	limit := 384 << 10
	if shot.Workspace || shot.Host {
		limit = 8 << 20
	}
	if !valid || len(shot.JPEG) == 0 || len(shot.JPEG) > limit {
		return ErrConflict
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(shot.JPEG))
	if err != nil || cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 32767 || cfg.Height > 32767 || int64(cfg.Width)*int64(cfg.Height) > 100_000_000 || (!shot.Workspace && !shot.Host && (cfg.Width != 1440 || cfg.Height != 810)) {
		return ErrConflict
	}
	_, err = tx.Exec(`INSERT INTO public_screenshots(task_id,source_url,reopened,jpeg,width,height) VALUES(?,?,?,?,?,?)`, task, shot.URL, shot.Reopened, shot.JPEG, cfg.Width, cfg.Height)
	if err == nil && shot.Workspace {
		err = event(tx, task, "workspace_screenshot", "已保存本任务持久浏览器页面截图，可能包含登录状态")
	} else if err == nil && shot.Host {
		err = event(tx, task, "host_screenshot", "已保存本任务宿主机桌面截图")
	}
	return err
}

func (s *Store) ScreenshotInfo(task string) (*ScreenshotInfo, error) {
	var info ScreenshotInfo
	err := s.db.QueryRow(`SELECT source_url,reopened,width,height,EXISTS(SELECT 1 FROM task_events WHERE task_id=public_screenshots.task_id AND type='workspace_screenshot'),EXISTS(SELECT 1 FROM task_events WHERE task_id=public_screenshots.task_id AND type='host_screenshot') FROM public_screenshots WHERE task_id=?`, task).Scan(&info.URL, &info.Reopened, &info.Width, &info.Height, &info.Workspace, &info.Host)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return &info, err
}

func (s *Store) ScreenshotJPEG(bot, task string) ([]byte, error) {
	var image []byte
	err := s.db.QueryRow(`SELECT p.jpeg FROM public_screenshots p JOIN tasks t ON t.id=p.task_id
 WHERE t.bot_id=? AND t.id=? AND t.state IN ('succeeded','failed')`, bot, task).Scan(&image)
	return image, err
}
