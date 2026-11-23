package tasks

import "bothub/internal/store"

// Serialize removal with worker claiming and human browser leases. The store
// checks queued work and pauses schedules transactionally as well.
func (s *Service) ArchiveBot(bot string) (store.Bot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.activeBot(bot) != nil || s.idleControl != nil && s.idleControl.t.BotID == bot || s.lease != nil && s.lease.r != nil && s.lease.r.t.BotID == bot {
		return store.Bot{}, store.ErrConflict
	}
	return s.db.ArchiveBot(bot, true)
}
