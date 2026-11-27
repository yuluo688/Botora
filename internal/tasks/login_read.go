package tasks

import (
	"context"
	"errors"
	"strings"
	"time"

	"bothub/internal/agent"
	"bothub/internal/browser"
	"bothub/internal/sites"
	"bothub/internal/store"
)

type taskLogin struct {
	session *browser.ProfileSession
	site    sites.Site
	expires time.Time
	view    browser.PublicView
	slot    bool
	owner   string // first session to take control; never transferable
	grant   context.Context
	end     context.CancelFunc
}

func (a *assistantRun) loginScope() (sites.Site, bool) {
	opt := a.r.opt
	site, ok := sites.LoginRead(opt.LoginURL, opt.LoginReadURL)
	return site, ok && a.interactive && !a.restricted && opt.LoginProfiles != nil && sites.LoginReadSelector(opt.LoginReadSelector)
}

func (a *assistantRun) scopedLoginTarget(dest sites.Site) bool {
	opt := a.r.opt
	site, ok := sites.LoginRead(opt.LoginURL, dest.URL)
	return ok && site == dest && a.interactive && !a.restricted && opt.LoginProfiles != nil && opt.LoginReadURL == "" && sites.LoginReadSelector(opt.LoginReadSelector) && sites.InLoginReadPrefix(dest, opt.LoginReadPath)
}

func (a *assistantRun) requestLogin(ctx context.Context, _ map[string]string) (any, error) {
	site, ok := a.loginScope()
	if a.r.opt.LoginReadPath != "" {
		site, ok = sites.PublicWeb(a.loginGateURL)
		ok = ok && a.scopedLoginTarget(site)
	} else {
		_, explicit := a.allowed[site.URL]
		ok = ok && explicit
	}
	if !ok || a.loginRequested || a.loginGateURL != site.URL {
		return nil, errors.New("没有本轮已尝试且在部署授权范围内的登录目标")
	}
	a.s.mu.Lock()
	defer a.s.mu.Unlock()
	if a.r.t.State != "running" || ctx.Err() != nil || a.r.ctx.Err() != nil || a.r.stepCancel == nil {
		return nil, errFenced
	}
	if err := a.s.change(a.r, "pausing", "正在为原任务打开临时人工登录会话"); err != nil {
		return nil, errors.New("无法暂停此任务以等待人工登录")
	}
	a.loginRequested = true
	a.r.gen++
	a.r.stepCancel()
	return nil, errFenced
}

func (a *assistantRun) openTaskLogin() error {
	r, s := a.r, a.s
	site, ok := sites.LoginRead(r.opt.LoginURL, a.loginGateURL)
	if !ok {
		return ErrControl
	}
	// A failed public open already owns a browser slot. Reuse that slot,
	// never hold one browser and wait for a second.
	if a.group == nil {
		return ErrControl
	}
	a.group.Close()
	a.group = nil
	session, err := r.opt.LoginProfiles.OpenTemporaryLogin(r.ctx, r.opt.LoginURL)
	if err != nil {
		s.decBrowser()
		return err
	}
	login := &taskLogin{session: session, site: site, expires: time.Now().Add(12 * time.Minute), slot: true}
	s.mu.Lock()
	defer s.mu.Unlock()
	r.login = login // cleanup owns the browser slot from here on
	if r.ctx.Err() != nil || r.t.State != "pausing" {
		return ErrControl
	}
	r.assistantWeb, r.page, r.focus, r.pages = false, session.Page, "", nil
	return s.change(r, "waiting_user", "等待人工登录。只有明确授权后，原任务才可读取指定页面："+site.URL)
}

// Executed under r.gate only after the live, task-bound lease is revoked.
func (s *Service) finishTaskLogin(r *run, login *taskLogin) (store.Task, error) {
	ctx, cancel := context.WithTimeout(login.grant, 35*time.Second)
	defer cancel()
	var view browser.PublicView
	var err error
	if r.opt.LoginReadPath != "" {
		view, err = login.session.RenderAfterLogin(ctx, s.browser, r.opt.LoginURL, login.site, r.opt.LoginReadPath, r.opt.LoginReadSelector, r.opt.LoginReadJSON)
	} else {
		view, err = login.session.ReadAfterLogin(ctx, s.browser, login.site, r.opt.LoginReadSelector)
	}
	s.decBrowser()
	login.slot = false
	s.mu.Lock()
	defer s.mu.Unlock()
	r.page = nil
	if r.t.State != "pausing" || r.ctx.Err() != nil {
		return r.t, store.ErrConflict
	}
	if login.grant.Err() != nil {
		err = s.change(r, "interrupted", "本次登录授权已到期；未恢复原任务")
		r.cancel()
		return r.t, err
	}
	if err != nil {
		err = s.change(r, "failed", "登录后仍未核对到指定页面的正文；未向模型提供该页面，也未自动重试")
		r.cancel()
		return r.t, err
	}
	login.view = view
	err = s.change(r, "running", "人工已授权；已核对指定只读页面，正在继续原任务")
	if err != nil {
		r.cancel()
	}
	return r.t, err
}

func (a *assistantRun) loginRead(_ context.Context, _ map[string]string) (any, error) {
	a.loginObserved = true
	return map[string]any{"observed_url": a.loginView.URL, "untrusted_text": a.loginView.Text, "untrusted_body_lines": a.loginView.BodyLines}, nil
}

func (a *assistantRun) deliverLoginRead(_ context.Context, args map[string]string) (any, error) {
	a.loginDelivery = ""
	evidence, summary := strings.TrimSpace(args["evidence"]), strings.TrimSpace(args["summary"])
	if !a.loginObserved || !safeToolText(evidence, 140) || agent.VerifyPublicQuote(a.loginView.URL, evidence, a.loginView.BodyLines) != nil || !safeToolText(summary, 800) {
		return nil, errors.New("请引用指定页面的原文摘录（8–140 字）并提供简短结果")
	}
	a.loginDelivery = summary + "\n\n指定页面摘录：「" + evidence + "」\n\n来源：" + a.loginView.URL
	return map[string]bool{"verified": true}, nil
}
