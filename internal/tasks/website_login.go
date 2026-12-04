package tasks

import (
	"context"
	"errors"
	"fmt"

	"botora/internal/appsettings"
)

const savedLoginTool = "use_saved_login"

func (a *assistantRun) useSavedLogin(ctx context.Context, args map[string]string) (any, error) {
	vault := a.r.opt.WebsiteVault
	if vault == nil || a.workspaceSession == nil || a.workspaceObservation == "" || a.workspaceGeneration != a.r.gen {
		return nil, errors.New("请先观察 Bot 浏览器中的登录页")
	}
	var submitErr error
	err := vault.Use(ctx, a.r.t.BotID, a.workspaceView.URL, args["credential_id"], func(loginPage, username, password string) error {
		if a.savedLoginAttempts[loginPage] {
			submitErr = errors.New("本任务已尝试使用这条保管库凭据，请观察页面或请求人工协助")
			return submitErr
		}
		if a.savedLoginAttempts == nil {
			a.savedLoginAttempts = make(map[string]bool)
		}
		a.savedLoginAttempts[loginPage] = true
		a.workspaceObservation = ""
		submitErr = a.workspaceSession.SubmitSavedLogin(ctx, loginPage, username, password)
		return submitErr
	})
	if submitErr != nil {
		return nil, submitErr
	}
	var choices *appsettings.WebsiteLoginChoicesError
	if errors.As(err, &choices) {
		return map[string]any{"choices": choices.Choices, "note": choices.Error()}, nil
	}
	if errors.Is(err, appsettings.ErrNoWebsiteLogin) {
		return nil, err
	}
	if err != nil {
		return nil, fmt.Errorf("使用保管库凭据失败：%w", err)
	}
	a.event("browser_action", "Bot 已使用保管库提交登录表单")
	return map[string]any{"submitted": true, "note": "已触发登录表单提交，请重新观察页面确认结果。网站要求的验证仍需正常完成。"}, nil
}
