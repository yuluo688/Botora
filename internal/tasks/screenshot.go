package tasks

import (
	"context"
	"database/sql"
	"errors"

	"bothub/internal/browser"
	"bothub/internal/sites"
	"bothub/internal/store"
)

func (a *assistantRun) listSavedPages(_ context.Context, _ map[string]string) (any, error) {
	w, err := a.s.db.BrowserWorkspace(a.r.t.BotID)
	if errors.Is(err, sql.ErrNoRows) {
		a.savedPages = store.BrowserWorkspace{}
		return map[string]any{"pages": []store.BrowserPage{}}, nil
	}
	if err != nil {
		return nil, errors.New("未能读取本 Bot 的已保存页面")
	}
	a.savedPages = w
	return map[string]any{"pages": w.Pages, "selected_page": w.Selected}, nil
}

func (a *assistantRun) screenshotWorkspace(ctx context.Context, _ map[string]string) (any, error) {
	if a.screenshot != nil {
		return nil, errors.New("本轮已有一张截图附件")
	}
	if a.workspaceSession == nil {
		return nil, errors.New("本轮没有打开的持久浏览器页面")
	}
	data, address, err := a.workspaceSession.ScreenshotWorkspace(ctx)
	if err != nil {
		return nil, err
	}
	a.screenshot = &store.PublicScreenshot{ScreenshotInfo: store.ScreenshotInfo{URL: address, Workspace: true}, JPEG: data}
	return map[string]any{"captured": true, "source_url": address, "width": browser.PublicWidth, "height": browser.PublicHeight, "display": "本轮回复保存时附上持久浏览器截图；画面可能包含登录状态，不是匿名截图或公开网页回执。"}, nil
}

func (a *assistantRun) screenshotFullWorkspace(ctx context.Context, _ map[string]string) (any, error) {
	if a.screenshot != nil {
		return nil, errors.New("本轮已有一张截图附件")
	}
	if a.workspaceSession == nil {
		return nil, errors.New("请先打开 Bot 浏览器")
	}
	data, address, width, height, err := a.workspaceSession.ScreenshotFullWorkspace(ctx)
	if err != nil {
		return nil, err
	}
	a.screenshot = &store.PublicScreenshot{ScreenshotInfo: store.ScreenshotInfo{URL: address, Workspace: true}, JPEG: data}
	return map[string]any{"captured": true, "source_url": address, "width": width, "height": height, "display": "本轮回复保存时附上整页截图，可能包含敏感信息"}, nil
}

func (a *assistantRun) reopenSavedPage(ctx context.Context, args map[string]string) (any, error) {
	if a.reopenAttempted || a.gateError != "" || a.group != nil {
		return nil, errors.New("每轮仅可在尚未打开其他页面时尝试一次复查")
	}
	for _, p := range a.savedPages.Pages {
		if p.ID != args["page_id"] {
			continue
		}
		w, err := a.s.db.BrowserWorkspace(a.r.t.BotID)
		if err != nil || w.Revision != a.savedPages.Revision || w.Selected != a.savedPages.Selected {
			return nil, errors.New("原页面记录已变化，请重新列出已保存页面")
		}
		dest, ok := sites.PublicWeb(p.URL)
		if !ok {
			break
		}
		a.reopenAttempted = true
		out, err := a.openPublic(ctx, dest, true)
		if err != nil {
			return nil, err
		}
		a.reopenedURL = p.URL
		return map[string]any{"fresh_reopen": true, "page": out}, nil
	}
	return nil, errors.New("此页面不在本轮列出的当前 Bot 工作区中")
}

func (a *assistantRun) screenshotPublicPage(ctx context.Context, _ map[string]string) (any, error) {
	if a.screenshot != nil {
		return nil, errors.New("本轮已有一张截图附件")
	}
	if a.loginRequested || a.loginView.URL != "" || a.view.URL == "" {
		return nil, errors.New("当前没有可截图的匿名公开页面；此工具无法截取持久浏览器工作区、登录或授权页面。没有可截图页面不代表此前没有打开浏览器")
	}
	tab, err := a.currentTab()
	if err != nil {
		return nil, err
	}
	address := a.view.URL
	data, err := tab.Screenshot(ctx, address)
	if errors.Is(err, browser.ErrPublicAccessGate) {
		return a.observe(browser.PublicView{}, err)
	}
	if err != nil {
		return nil, errors.New("未获得可核对的公开网页截图")
	}
	a.screenshot = &store.PublicScreenshot{ScreenshotInfo: store.ScreenshotInfo{URL: address, Reopened: a.reopenedURL == address}, JPEG: data}
	return map[string]any{"captured": true, "source_url": address, "fresh_reopen": a.screenshot.Reopened, "width": browser.PublicWidth, "height": browser.PublicHeight, "display": "在回复成功保存时附上匿名网页截图。网页脚本与未获准的资源不会加载；截图不是正文核对回执。"}, nil
}
