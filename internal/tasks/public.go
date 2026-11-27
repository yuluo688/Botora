package tasks

import (
	"context"
	"errors"
	"fmt"
	"time"

	"botora/internal/agent"
	"botora/internal/browser"
	"botora/internal/sites"
	"botora/internal/store"
)

func newAnonymousPage(ctx context.Context, group *browser.Group, site sites.Site, loginURL string) (*browser.Page, *browser.PublicPage, error) {
	if entry, ok := sites.LoginEntry(loginURL); ok && entry.Name == site.Name {
		return group.NewLoginAwarePublicPage(ctx, site, entry.URL)
	}
	return group.NewPublicPage(ctx, site)
}

type browserSitePage interface {
	lessonPage
	WaitScrollLayout(context.Context, bool) error
}

func (s *Service) browse(r *run, task store.Task) {
	fail := func(message string) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if r.ctx.Err() != nil {
			s.interruptOnExit(r)
		} else {
			_ = s.change(r, "failed", message)
		}
	}
	openOnly := task.IsChatOpen()
	m := s.modelForBotLocked(r.opt, task.BotID)
	useWorkspace := r.opt.WorkspaceProfiles != nil
	var history agent.Conversation
	var expected string
	var lesson []store.LessonStep
	lessonOnly := task.Kind == store.KindLesson
	if s.browser == nil && !useWorkspace {
		fail("当前实例没有可用的浏览器")
		return
	}
	site, ok := sites.PublicWeb(task.Site)
	if (!ok && (!openOnly || !useWorkspace)) || task.Tabs != 1 {
		fail("这项旧任务没有固定的公开入口；历史记录保留，请从聊天重新派单")
		return
	}
	if task.IsChat() && !openOnly {
		var err error
		expected, err = s.db.RoutineExpectation(task.ID)
		if err != nil {
			fail("无法读取例程的网页检查点")
			return
		}
		lesson, err = s.db.LessonRun(task.ID)
		if err != nil {
			fail("无法读取公开浏览示教")
			return
		}
		if len(lesson) == 0 {
			history, _, err = s.chatContext(task)
			if err != nil {
				fail("无法读取对话上下文，未调用模型")
				return
			}
		}
	}
	var p *browser.Page
	var tab browserSitePage
	var legacy *browser.PublicPage
	var initial browser.PublicView
	var err error
	var session *browser.ProfileSession
	if useWorkspace {
		owner := &assistantRun{s: s, r: r}
		defer owner.close()
		if err := s.openTaskWorkspace(r, task, owner); err != nil {
			fail(fmt.Sprintf("无法在 Bot 工作区打开网页：%v", err))
			return
		}
		session = owner.workspaceSession
		if openOnly {
			s.completeWorkspaceOpen(r, session, fail)
			return
		}
		p = session.Page
		workspace := workspaceSite{session, site}
		tab = workspace
		if len(lesson) != 0 {
			initial, err = workspace.ResetLesson(r.ctx)
		} else {
			initial, err = workspace.waitForPage(r.ctx)
		}
	} else {
		var g *browser.Group
		g, err = s.browser.NewWebGroup(r.ctx, site)
		if err != nil {
			fail("无法创建浏览器会话")
			return
		}
		defer g.Close()
		p, legacy, err = newAnonymousPage(r.ctx, g, site, r.opt.LoginURL)
		if err != nil {
			fail("无法为公开网站启用浏览器访问限制")
			return
		}
		defer func() {
			s.mu.Lock()
			if s.lease != nil && s.lease.r == r {
				s.revoke()
			}
			s.mu.Unlock()
			r.gate.Lock()
			defer r.gate.Unlock()
			p.Close()
		}()
		tab = legacy
		initial, err = tab.Open(r.ctx, site.URL)
	}
	if err != nil {
		s.mu.Lock()
		_ = s.record(r, "browse_error", fmt.Sprintf("%s · %v", site.URL, err))
		s.mu.Unlock()
		fail(fmt.Sprintf("%s：%v", site.Name, err))
		return
	}
	if openOnly || (m == nil && len(lesson) == 0 && !lessonOnly) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if r.ctx.Err() != nil {
			s.interruptOnExit(r)
			return
		}
		_ = s.record(r, "public_ready", "已打开公开页面 · "+initial.URL)
		if openOnly {
			id := store.ID()
			snapshot := &store.BrowserWorkspace{Pages: []store.BrowserPage{{ID: id, Title: initial.Title, URL: initial.URL}}, Selected: id}
			s.saveBrowse(r, "已打开「"+site.Name+"」的页面，未核对正文。", initial.URL, snapshot)
		} else {
			_ = s.change(r, "failed", "已打开公开页面，但未配置对话模型，无法分析正文；可在「应用设置」配置后重试")
		}
		return
	}
	if len(lesson) != 0 {
		s.replayLesson(r, tab, initial, lesson)
		return
	}
	s.mu.Lock()
	if r.ctx.Err() != nil {
		s.interruptOnExit(r)
		s.mu.Unlock()
		return
	}
	r.page = p
	if session != nil {
		id := store.ID()
		r.workspaceSession, r.workspaceWeb, r.assistantWeb = session, true, true
		r.pages = []controlPage{{WorkspacePage: WorkspacePage{ID: id, Title: initial.Title, URL: initial.URL, InteractiveWeb: true, SharedBrowser: true}, page: p}}
		r.focus = id
	} else if task.Kind == store.KindChatBrowse && expected == "" {
		r.webURL, r.webPage = initial.URL, legacy
	}
	if lessonOnly && initial.URL == site.URL {
		r.public = tab
	}
	opened := "已打开公开页面"
	if session != nil {
		opened = "已在 Bot 工作区浏览器打开页面"
	}
	_ = s.record(r, "public_ready", opened+" · "+initial.URL)
	if lessonOnly {
		if err := s.change(r, "waiting_user", "公开浏览示教已就绪；接管后开始记录步骤"); err != nil {
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()
		s.waitForHuman(r, p.Done())
		return
	}
	s.mu.Unlock()

	// The budget is across all replans, not reset on repeated takeovers.
	remaining := 10
	for {
		s.mu.Lock()
		if r.ctx.Err() != nil {
			s.interruptOnExit(r)
			s.mu.Unlock()
			return
		}
		if r.t.State != "running" {
			s.mu.Unlock()
			select {
			case <-p.Done():
				s.interrupt(r)
				return
			case <-r.ctx.Done():
			case <-r.wake:
			}
			continue
		}
		gen := r.gen
		ctx, cancel := context.WithTimeout(r.ctx, 105*time.Second)
		r.stepCancel = cancel
		s.mu.Unlock()
		// Every agent run starts without a valid observation: after takeover,
		// it must call inspect before it can select a link or scroll again.
		goal := task.Goal
		if expected != "" {
			goal += "\n这条已批准的每日例程以最后观察到的页面 URL 为检查点：" + expected + "。只允许使用当前页面实际出现的链接，不要尝试绕过站点范围。"
		}
		invoke := func(c context.Context, name, arg string) (browser.PublicView, error) {
			r.gate.Lock()
			defer r.gate.Unlock()
			s.mu.Lock()
			if r.gen != gen || r.t.State != "running" || c.Err() != nil {
				s.mu.Unlock()
				return browser.PublicView{}, errFenced
			}
			if remaining == 0 {
				s.mu.Unlock()
				return browser.PublicView{}, fmt.Errorf("浏览动作配额已用完")
			}
			remaining--
			s.mu.Unlock()
			var view browser.PublicView
			var err error
			before := initial
			what := "读取公开页面"
			switch name {
			case "inspect_public_page":
				view, err = tab.Inspect(c)
			case "open_public_link":
				what = "打开站内公开链接"
				view, err = tab.Open(c, arg)
			case "scroll_public_page":
				what = "滚动公开页面"
				// The first readable content can arrive before the
				// rest of the document. Wait for room, then scroll at most once.
				if view, err = tab.Inspect(c); err == nil && (arg == "down" || view.ScrollY > 0) {
					err = tab.WaitScrollLayout(c, arg == "down")
				}
				if err != nil {
					break
				}
				view, err = tab.Scroll(c, arg == "down")
			default:
				return view, fmt.Errorf("未知公开浏览工具")
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			if r.gen != gen || r.t.State != "running" || c.Err() != nil {
				return view, errFenced
			}
			if err != nil {
				_ = s.record(r, "browse_error", what+"失败："+err.Error())
				return view, err
			}
			initial = view
			if r.webPage != nil {
				r.webURL = view.URL
			}
			kind := "browse_action"
			if (name == "open_public_link" && view.URL != before.URL) || (name == "scroll_public_page" && view.ScrollY != before.ScrollY) {
				kind = "browse_progress"
			}
			return view, s.record(r, kind, fmt.Sprintf("%s · %s · 滚动位置 %d", what, view.URL, view.ScrollY))
		}
		result, err := agent.RunPublicConversation(ctx, m, history, goal, initial, invoke, true)
		cancel()
		s.mu.Lock()
		r.stepCancel = nil
		if r.ctx.Err() != nil {
			s.interruptOnExit(r)
			s.mu.Unlock()
			return
		}
		if r.gen != gen || r.t.State != "running" {
			s.mu.Unlock()
			continue
		}
		if errors.Is(err, browser.ErrPublicAccessGate) {
			_ = s.change(r, "failed", browser.ErrPublicAccessGate.Error())
		} else if err != nil {
			_ = s.change(r, "failed", modelFailure(err, "模型未完成公开浏览任务；请查看页面事件，未自动重试"))
		} else if expected != "" && initial.URL != expected {
			_ = s.change(r, "failed", "最后观察到的页面没有达到例程检查点；未将结果标记为完成")
		} else {
			s.saveBrowse(r, result, initial.URL, nil)
		}
		s.mu.Unlock()
		return
	}
}

// saveBrowse commits the observed URL and the chat reply together. Caller holds s.mu.
func (s *Service) saveBrowse(r *run, reply, address string, snapshot *store.BrowserWorkspace) {
	updated, err := s.db.CompleteBrowse(r.t.ID, r.t.Version, reply, address, snapshot)
	if err != nil {
		_ = s.change(r, "interrupted", "无法保存浏览回执；未自动重试")
		return
	}
	r.t = updated
}
