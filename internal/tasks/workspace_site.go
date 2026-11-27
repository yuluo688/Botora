package tasks

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"botora/internal/browser"
	"botora/internal/sites"
	"botora/internal/store"
)

type workspaceSite struct {
	session *browser.ProfileSession
	site    sites.Site
}

func (w workspaceSite) Inspect(ctx context.Context) (browser.PublicView, error) {
	return w.session.InspectWorkspaceSite(ctx, w.site)
}

func (w workspaceSite) Open(ctx context.Context, address string) (browser.PublicView, error) {
	if _, ok := w.site.BrowseURL(address); !ok {
		return browser.PublicView{}, errors.New("地址已超出这条例程记录的站点范围")
	}
	if err := w.session.WorkspaceNavigate(ctx, address); err != nil {
		return browser.PublicView{}, err
	}
	return w.waitForPage(ctx)
}

func (w workspaceSite) waitForPage(ctx context.Context) (browser.PublicView, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	tick := time.NewTicker(150 * time.Millisecond)
	defer tick.Stop()
	for {
		view, err := w.Inspect(ctx)
		var navigation *browser.WorkspaceNavigationError
		if err == nil || errors.Is(err, browser.ErrPublicAccessGate) || errors.As(err, &navigation) {
			return view, err
		}
		select {
		case <-ctx.Done():
			return view, err
		case <-tick.C:
		}
	}
}

func (w workspaceSite) Scroll(ctx context.Context, down bool) (browser.PublicView, error) {
	if err := w.session.ScrollWorkspaceSite(ctx, down); err != nil {
		return browser.PublicView{}, err
	}
	return w.Inspect(ctx)
}

func (w workspaceSite) WaitScrollLayout(ctx context.Context, down bool) error {
	return w.session.WaitWorkspaceSiteScroll(ctx, down)
}

func (w workspaceSite) ResetLesson(ctx context.Context) (browser.PublicView, error) {
	view, err := w.Inspect(ctx)
	if err != nil || view.URL != w.site.URL {
		view, err = w.Open(ctx, w.site.URL)
		if err != nil {
			return view, err
		}
	}
	if view.ScrollY == 0 {
		return view, nil
	}
	if err := w.session.ResetWorkspaceSiteScroll(ctx); err != nil {
		return browser.PublicView{}, err
	}
	return w.Inspect(ctx)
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
	s.saveBrowse(r, reply, address, nil)
}
