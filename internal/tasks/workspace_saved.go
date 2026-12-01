package tasks

import (
	"context"
	"errors"
	"time"

	"botora/internal/store"
)

var ErrWorkspaceUnavailable = errors.New("浏览器工作区不可用")
var ErrBrowserCapacity = errors.New("浏览器名额已满，请等待其他会话结束")

const liveWorkspaceRevision = "000000000000000000000000000000000000000000000000"

// Called with s.mu held. Read-only interjections do not own the workspace.
func (s *Service) activeBot(bot string) *run {
	for _, r := range s.active {
		if r.t.BotID == bot && !r.interjection {
			return r
		}
	}
	return nil
}

func (s *Service) TakeoverSavedWorkspace(ctx context.Context, bot, revision, owner string) (string, error) {
	for {
		s.mu.Lock()
		if s.db.TaskAdmissionPaused() {
			s.mu.Unlock()
			return "", store.ErrUpdateInProgress
		}
		if s.closing || (s.browser == nil && s.opt.Load().WorkspaceProfiles == nil) || ctx.Err() != nil || revision != liveWorkspaceRevision {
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
