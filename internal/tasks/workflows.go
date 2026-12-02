package tasks

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"time"

	"botora/internal/provider"
	"botora/internal/store"
)

func (s *Service) XAccount() string {
	if s == nil {
		return ""
	}
	x := s.opt.Load().X
	if x == nil {
		return ""
	}
	return x.Account()
}

func (s *Service) schedule() {
	defer s.wg.Done()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for s.ctx.Err() == nil {
		s.mu.Lock()
		if !s.closing && !s.db.TaskAdmissionPaused() {
			if err := s.db.FireAvailableRoutines(time.Now(), s.ChatEnabled(), s.ChatOpenEnabled()); err != nil {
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

func (s *Service) publish() {
	defer s.wg.Done()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for s.ctx.Err() == nil {
		at := time.Now()
		s.mu.Lock()
		x := s.opt.Load().X
		var p store.Publication
		err := sql.ErrNoRows
		if x != nil && !s.closing && !s.db.TaskAdmissionPaused() {
			if err = s.db.ExpirePublications(at); err == nil {
				p, err = s.db.ClaimPublication(x.Account(), at)
			}
		}
		s.mu.Unlock()
		if x == nil {
			select {
			case <-s.ctx.Done():
				return
			case <-s.wakePublish:
				continue
			}
		}
		if err == nil {
			result := x.Publish(s.ctx, p.Body)
			if _, err := s.db.RecordPublication(p, result.State, result.Message, result.ID, result.RetryAt); err != nil {
				// Leave sending fenced, including after a receipt persistence error.
				slog.Error("could not persist X result; account queue is fenced", "publication", p.ID)
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			slog.Warn("could not claim X publication")
		}
		select {
		case <-s.ctx.Done():
			return
		case <-s.wakePublish:
		case <-tick.C:
		}
	}
}

func (s *Service) VerifyX(ctx context.Context, p store.Publication, id string) (store.Publication, error) {
	x := s.opt.Load().X
	if p.State != "unknown" || x == nil || p.Account != x.Account() || !x.Verify(ctx, id, p.Body, p.Started) {
		return p, store.ErrConflict
	}
	return s.db.RecordPublication(p, "published", "已通过 X API 核对帖子账号、正文与时间", id, 0)
}

func (s *Service) ApproveX(owner, id string, version int, account string) (store.Publication, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if account == "" || account != s.XAccount() {
		return store.Publication{}, store.ErrConflict
	}
	if _, err := s.db.Session(owner); err != nil {
		return store.Publication{}, store.ErrConflict
	}
	p, err := s.db.ApprovePublication(id, version, account, time.Now())
	if err == nil {
		s.triggerPublish()
	}
	return p, err
}
