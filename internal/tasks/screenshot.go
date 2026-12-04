package tasks

import (
	"context"
	"errors"

	"botora/internal/browser"
	"botora/internal/store"
)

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
