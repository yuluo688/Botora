package tasks

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"bothub/internal/browser"
	"bothub/internal/sites"
	"bothub/internal/store"
)

var ErrWorkspaceUnavailable = errors.New("无法重新核对保存的公开页面，未开放画面")
var ErrBrowserCapacity = errors.New("浏览器名额已满，请等待其他会话结束")

const liveWorkspaceRevision = "000000000000000000000000000000000000000000000000"

// Called with s.mu held. This includes a terminal task still tearing down.
func (s *Service) activeBot(bot string) *run {
	for _, r := range s.active {
		if r.t.BotID == bot {
			return r
		}
	}
	return nil
}

func (s *Service) TakeoverSavedWorkspace(ctx context.Context, bot, revision, owner string) (string, error) {
	for {
		s.mu.Lock()
		if s.closing || s.browser == nil || ctx.Err() != nil || revision == "" {
			s.mu.Unlock()
			return "", ErrControl
		}
		if r := s.activeBot(bot); r != nil {
			switch r.t.State {
			case "succeeded", "failed", "cancelled", "interrupted":
				s.mu.Unlock()
				select {
				case <-r.closed:
					continue
				case <-ctx.Done():
					return "", ErrControl
				}
			default:
				s.mu.Unlock()
				return "", store.ErrConflict
			}
		}
		break
	}
	if _, err := s.db.Session(owner); err != nil {
		s.mu.Unlock()
		return "", ErrControl
	}
	if l := s.lease; l != nil {
		r := l.r
		if r.savedRevision == revision && r.t.BotID == bot && l.owner == owner && l.conn == nil && r.t.State == "manual" && time.Now().Before(l.expires) {
			l.token, l.expires = store.ID(), time.Now().Add(r.opt.Grace)
			s.expire(l)
			token := l.token
			s.mu.Unlock()
			return token, nil
		}
		busy := Busy{r.t.BotID}
		s.mu.Unlock()
		return "", busy
	}
	if s.idleControl != nil {
		s.mu.Unlock()
		return "", ErrControl
	}
	if revision == liveWorkspaceRevision {
		session := s.idleBrowsers[bot]
		if session == nil {
			s.mu.Unlock()
			return "", store.ErrConflict
		}
		select {
		case <-session.Done():
			s.mu.Unlock()
			return "", ErrWorkspaceUnavailable
		default:
		}
		s.takeIdleWorkspaceLocked(bot)
		controlCtx, cancel := context.WithCancel(s.ctx)
		r := &run{t: store.Task{BotID: bot, State: "manual"}, opt: s.opt.Load(), ctx: controlCtx, cancel: cancel,
			gen: 1, savedRevision: revision, closed: make(chan struct{}), workspaceWeb: true, assistantWeb: true, page: session.Page, focus: "live", workspaceSession: session}
		r.pages = []controlPage{{WorkspacePage: WorkspacePage{ID: "live", Title: "Bot 浏览器", InteractiveWeb: true, SharedBrowser: true}, page: session.Page}}
		l := newLease(r, owner)
		s.idleControl, s.lease = r, l
		l.expires = time.Now().Add(r.opt.Grace)
		s.expire(l)
		s.wg.Add(1)
		token := l.token
		s.mu.Unlock()
		go func() {
			defer s.wg.Done()
			<-r.ctx.Done()
			r.gate.Lock()
			defer r.gate.Unlock()
			s.mu.Lock()
			if s.lease == l {
				s.revoke()
			}
			control := l.conn
			l.conn = nil
			s.mu.Unlock()
			if control != nil {
				control.stopCapture()
			}
			checkpointCtx, checkpointDone := context.WithTimeout(context.Background(), 5*time.Second)
			_ = s.checkpointWorkspace(checkpointCtx, bot, session)
			checkpointDone()
			s.mu.Lock()
			keepIdle := !s.closing && s.workspaceIdleMax() > 0
			if keepIdle {
				s.retainIdleWorkspaceLocked(bot, session)
			}
			s.idleControl = nil
			close(r.closed)
			s.mu.Unlock()
			s.triggerDispatch()
			if keepIdle {
				s.reclaimIdleWorkspaces("", s.workspaceIdleMax())
			} else {
				_ = session.Finish()
				s.decBrowser()
			}
		}()
		return token, nil
	}
	saved, err := s.db.BrowserWorkspace(bot)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && saved.Revision != revision) {
		err = store.ErrConflict
	}
	if err != nil {
		s.mu.Unlock()
		return "", err
	}
	if s.opt.Load().WorkspaceProfiles != nil && s.idleBrowsers[bot] != nil {
		s.mu.Unlock()
		return "", store.ErrConflict
	}
	s.incBrowser()
	controlCtx, cancel := context.WithCancel(s.ctx)
	r := &run{t: store.Task{BotID: bot, State: "opening"}, opt: s.opt.Load(), ctx: controlCtx, cancel: cancel,
		gen: 1, savedRevision: revision, closed: make(chan struct{})}
	l := newLease(r, owner)
	s.idleControl, s.lease = r, l
	s.wg.Add(1)
	s.mu.Unlock()

	// Do not bind the finished review to the HTTP request. Cancellation while
	// still opening, however, must release the reservation and close all tabs.
	stop := context.AfterFunc(ctx, cancel)
	setup, stopSetup := context.WithTimeout(r.ctx, 55*time.Second)
	var group *browser.Group
	var pages []controlPage
	var session *browser.ProfileSession
	var pageIDs map[string]string
	selected := saved.Selected
	if profiles := r.opt.WorkspaceProfiles; profiles != nil {
		s.reclaimIdleWorkspaces(bot, max(0, s.workspaceIdleMax()-1))
		s.waitClosingBrowser(setup, bot)
		addresses := make([]string, len(saved.Pages))
		for i, p := range saved.Pages {
			addresses[i] = p.URL
		}
		var tabs []browser.WorkspaceTab
		session, tabs, err = profiles.ReopenSavedWorkspace(setup, bot, addresses, slices.IndexFunc(saved.Pages, func(p store.BrowserPage) bool { return p.ID == saved.Selected }))
		if err == nil {
			pageIDs = make(map[string]string, len(tabs))
			for i, tab := range tabs {
				pageIDs[tab.ID] = saved.Pages[i].ID
				pages = append(pages, controlPage{WorkspacePage: WorkspacePage{ID: tab.ID, Title: tab.Title, URL: tab.URL, InteractiveWeb: true, SharedBrowser: true}, page: tab.Page})
				if session.Page == tab.Page {
					selected = tab.ID
				}
			}
		}
	} else {
		group, pages, err = s.reopenWorkspace(setup, saved, r.opt.LoginURL)
	}
	if err == nil {
		err = setup.Err()
	}
	stopSetup()
	requestAlive := stop() && ctx.Err() == nil
	s.mu.Lock()
	if err != nil || !requestAlive || r.ctx.Err() != nil || s.lease != l {
		s.mu.Unlock()
		s.closeSavedWorkspace(l, session, group, pages)
		return "", ErrWorkspaceUnavailable
	}
	r.pages, r.focus, r.assistantWeb = pages, selected, true
	if session != nil {
		r.workspaceSession, r.workspaceWeb, r.page, r.savedPageIDs = session, true, session.Page, pageIDs
	}
	r.t.State = "manual"
	l.expires = time.Now().Add(r.opt.Grace)
	s.expire(l)
	token := l.token
	s.mu.Unlock()
	go func() {
		<-r.ctx.Done()
		s.closeSavedWorkspace(l, session, group, pages)
	}()
	return token, nil
}

func (s *Service) reopenWorkspace(ctx context.Context, saved store.BrowserWorkspace, loginURL string) (*browser.Group, []controlPage, error) {
	site, _ := sites.PublicWeb(saved.Pages[0].URL) // checkpoint was structurally validated by Store
	g, err := s.browser.NewWebGroup(ctx, site)
	if err != nil {
		return nil, nil, err
	}
	var pages []controlPage
	for _, p := range saved.Pages {
		target, tab, err := newAnonymousPage(ctx, g, site, loginURL)
		if err != nil {
			return g, pages, err
		}
		view, err := tab.OpenExact(ctx, p.URL)
		if err != nil || view.URL != p.URL {
			target.Close()
			return g, pages, ErrWorkspaceUnavailable
		}
		pages = append(pages, controlPage{WorkspacePage: WorkspacePage{ID: p.ID, Title: view.Title, URL: view.URL, ReadOnly: true, PublicFrame: true, InteractiveWeb: true}, page: target, public: tab})
	}
	return g, pages, nil
}

func (s *Service) closeSavedWorkspace(l *lease, session *browser.ProfileSession, group *browser.Group, pages []controlPage) {
	defer s.wg.Done()
	r := l.r
	r.cancel()
	r.gate.Lock()
	defer r.gate.Unlock()
	s.mu.Lock()
	if l := s.lease; l != nil && l.r == r {
		s.revoke()
	}
	// If the lease was already revoked, the websocket's Disconnect will also
	// attempt capture cleanup. Close targets under the same gate before reuse.
	s.mu.Unlock()
	l.closeManual()
	if session != nil {
		_ = session.Finish()
	}
	for _, p := range pages {
		p.page.Close()
	}
	if group != nil {
		group.Close()
	}
	s.decBrowser()
	s.mu.Lock()
	s.idleControl = nil
	close(r.closed)
	s.mu.Unlock()
	s.triggerDispatch()
}

func (s *Service) ReleaseSavedWorkspace(ctx context.Context, bot, revision, owner string) error {
	s.mu.Lock()
	l := s.lease
	if l == nil || l.r.savedRevision == "" || l.r.savedRevision != revision || l.r.t.BotID != bot || l.owner != owner || l.r.t.State != "manual" {
		s.mu.Unlock()
		return ErrControl
	}
	s.revoke()
	s.mu.Unlock()
	select {
	case <-l.r.closed:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) ClearSavedWorkspace(bot, revision string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closing || s.activeBot(bot) != nil || (s.idleControl != nil && s.idleControl.t.BotID == bot) {
		return store.ErrConflict
	}
	return s.db.ClearBrowserWorkspace(bot, revision)
}
