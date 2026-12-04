package tasks

import (
	"fmt"
	"strings"

	"botora/internal/browser"
	"botora/internal/store"
)

func (s *Service) openDirectBrowse(r *run, task store.Task) {
	fail := func(message string) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if r.ctx.Err() != nil {
			s.interruptOnExit(r)
		} else {
			_ = s.change(r, "failed", message)
		}
	}
	if r.opt.WorkspaceProfiles == nil {
		fail("当前实例未启用 Bot 工作区浏览器")
		return
	}
	if task.Tabs != 1 {
		fail("这项旧任务没有固定的公开入口；历史记录保留，请从聊天重新派单")
		return
	}
	owner := &assistantRun{s: s, r: r}
	defer owner.close()
	if err := s.openTaskWorkspace(r, task, owner); err != nil {
		if r.ctx.Err() == nil && s.retryRoutine(r, err, "网页暂时无法访问。") {
			return
		}
		fail(fmt.Sprintf("无法在 Bot 工作区打开网页：%v", err))
		return
	}
	s.completeWorkspaceOpen(r, owner.workspaceSession, fail)
}

// openTaskWorkspace takes the owning Bot's idle session, if any. Only the
// current run can operate it until the deferred assistant cleanup returns it.
func (s *Service) openTaskWorkspace(r *run, task store.Task, owner *assistantRun) error {
	s.mu.Lock()
	session := s.takeIdleWorkspaceLocked(task.BotID)
	s.mu.Unlock()
	if session != nil {
		select {
		case <-session.Done():
			_ = session.Finish()
			s.decBrowser()
			session = nil
		default:
		}
	}
	if session != nil {
		owner.workspaceSession = session
		return session.WorkspaceNavigate(r.ctx, task.Site)
	}
	s.reclaimIdleWorkspaces(task.BotID, max(0, s.workspaceIdleMax()-1))
	s.waitClosingBrowser(r.ctx, task.BotID)
	s.incBrowser()
	session, err := r.opt.WorkspaceProfiles.OpenWorkspace(r.ctx, task.BotID, task.Site)
	if err != nil {
		s.decBrowser()
		return err
	}
	owner.workspaceSession = session
	return nil
}

func (s *Service) completeWorkspaceOpen(r *run, session *browser.ProfileSession, fail func(string)) {
	view, err := session.ObserveWorkspace(r.ctx)
	address, valid := browser.WorkspaceMessageURL(view.URL)
	if err != nil || !valid {
		fail("浏览器未打开有效页面，请检查网址和网络")
		return
	}
	if view.HTTPStatus >= 400 {
		fail(fmt.Sprintf("浏览器打开网页时收到 HTTP %d", view.HTTPStatus))
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.ctx.Err() != nil {
		s.interruptOnExit(r)
		return
	}
	_ = s.record(r, "browser_workspace", "已在 Bot 工作区浏览器打开网页")
	reply := "已在 Bot 工作区浏览器打开网页。"
	if title := strings.Join(strings.Fields(view.Title), " "); title != "" {
		reply = "已在 Bot 工作区浏览器打开「" + title + "」。"
	}
	s.saveBrowse(r, reply, address)
}

// saveBrowse commits the observed URL and the chat reply together. Caller holds s.mu.
func (s *Service) saveBrowse(r *run, reply, address string) {
	updated, err := s.db.CompleteBrowse(r.t.ID, r.t.Version, reply, address)
	if err != nil {
		_ = s.change(r, "interrupted", "无法保存浏览回执；未自动重试")
		return
	}
	r.t = updated
}
