package tasks

import (
	"log/slog"
	"time"

	"botora/internal/provider"
)

func (s *Service) schedule() {
	defer s.wg.Done()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for s.ctx.Err() == nil {
		s.mu.Lock()
		if !s.closing && !s.db.TaskAdmissionPaused() {
			if err := s.db.FireAvailableRoutines(time.Now(), s.ChatEnabled()); err != nil {
				slog.Warn("routine scheduler could not commit tick", "error", err)
			}
		}
		s.mu.Unlock()
		select {
		case <-s.ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// The caller holds s.mu and has checked the active execution generation.
func (s *Service) retryRoutine(r *run, cause error, message string) bool {
	if !provider.IsTransient(cause) {
		return false
	}
	updated, queued, err := s.db.RetryRoutineTask(r.t.ID, r.t.Version, message, time.Now())
	if err != nil {
		slog.Error("could not schedule routine retry", "task", r.t.ID, "error", err)
	}
	if queued {
		r.t = updated
		s.clearLiveLocked(r)
	}
	return queued
}
