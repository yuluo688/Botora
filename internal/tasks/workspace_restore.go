package tasks

import (
	"context"
	"errors"
	"time"

	"bothub/internal/browser"
	"bothub/internal/store"
)

// Caller serializes access to session using the workspace action gate.
func (s *Service) checkpointWorkspace(ctx context.Context, bot string, session *browser.ProfileSession) error {
	if session == nil {
		return nil
	}
	c, err := session.WorkspaceRestoreCandidates(ctx)
	if err != nil {
		return err
	}
	return s.db.SaveWorkspaceRestore(bot, store.RestoreCandidates{Origins: c.Origins, Selected: c.Selected, Omitted: c.Omitted})
}

// Restore is an explicit authenticated operation; no network request is made
// on service startup. A reservation prevents tasks or other controls racing it.
func (s *Service) RestoreWorkspace(ctx context.Context, bot, revision string) error {
	s.mu.Lock()
	if s.closing || s.activeBot(bot) != nil || s.idleBrowsers[bot] != nil || s.idleControl != nil || s.lease != nil {
		s.mu.Unlock()
		return store.ErrConflict
	}
	saved, err := s.db.WorkspaceRestore(bot)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	if saved.Revision != revision || len(saved.Origins) == 0 {
		s.mu.Unlock()
		return store.ErrConflict
	}
	profiles := s.opt.Load().WorkspaceProfiles
	if profiles == nil {
		s.mu.Unlock()
		return ErrWorkspaceUnavailable
	}
	select {
	case s.browserSlots <- struct{}{}:
	default:
		s.mu.Unlock()
		return ErrBrowserCapacity
	}
	openCtx, cancel := context.WithCancel(s.ctx)
	r := &run{t: store.Task{BotID: bot, State: "opening"}, ctx: openCtx, cancel: cancel, closed: make(chan struct{})}
	s.idleControl = r
	s.wg.Add(1)
	s.mu.Unlock()
	defer s.wg.Done()
	defer cancel()
	stop := context.AfterFunc(ctx, cancel)
	defer stop()
	bounded, done := context.WithTimeout(openCtx, 55*time.Second)
	session, err := profiles.RestoreWorkspace(bounded, bot, browser.WorkspaceRestore{Origins: saved.Origins, Selected: saved.Selected, Omitted: saved.Omitted})
	done()
	s.mu.Lock()
	valid := err == nil && !s.closing && ctx.Err() == nil && openCtx.Err() == nil && s.idleControl == r
	if valid {
		s.idleBrowsers[bot] = session
		s.idleControl = nil
		close(r.closed)
	}
	s.mu.Unlock()
	if !valid {
		if session != nil {
			_ = session.Finish()
		}
		<-s.browserSlots
		s.mu.Lock()
		if s.idleControl == r {
			s.idleControl = nil
		}
		close(r.closed)
		s.mu.Unlock()
		if err != nil {
			return err
		}
		return errors.New("恢复已取消")
	}
	return nil
}
