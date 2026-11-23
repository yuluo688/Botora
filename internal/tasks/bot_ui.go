package tasks

import (
	"bothub/internal/browser"
	"bothub/internal/store"
)

// Serialize removal with worker claiming and human browser leases. The store
// checks queued work and pauses schedules transactionally as well.
func (s *Service) ArchiveBot(bot string) (store.Bot, error) {
	s.mu.Lock()
	if s.activeBot(bot) != nil || s.idleControl != nil && s.idleControl.t.BotID == bot || s.lease != nil && s.lease.r != nil && s.lease.r.t.BotID == bot {
		s.mu.Unlock()
		return store.Bot{}, store.ErrConflict
	}
	b, err := s.db.ArchiveBot(bot, true)
	var idle *browser.ProfileSession
	if err == nil {
		idle = s.takeIdleWorkspaceLocked(bot)
	}
	s.mu.Unlock()
	if idle != nil {
		idle.Close()
		s.decBrowser()
	}
	return b, err
}
