package tasks

import (
	"context"
	"database/sql"

	"bothub/internal/host"
	"bothub/internal/store"
)

// Screen provides a low-frequency, read-only thumbnail without claiming
// control or disrupting the current browser action. Login and editor sessions
// never expose unattended thumbnails.
func (s *Service) Screen(ctx context.Context, id string) ([]byte, error) {
	if s == nil || !s.screenMu.TryLock() {
		return nil, sql.ErrNoRows
	}
	defer s.screenMu.Unlock()
	s.mu.Lock()
	r := s.active[id]
	s.mu.Unlock()
	if r == nil || !r.gate.TryLock() {
		return nil, sql.ErrNoRows
	}
	defer r.gate.Unlock()
	s.mu.Lock()
	if s.active[id] != r || r.ctx.Err() != nil || (r.t.State != "running" && r.t.State != "waiting_user") || r.login != nil || r.t.Kind == store.KindProfile || r.t.Kind == store.KindDesktop {
		s.mu.Unlock()
		return nil, sql.ErrNoRows
	}
	useHost := r.hostScreenActive && (r.page == nil || r.focus == host.HostScreenTarget)
	p, gen := r.page, r.gen
	s.mu.Unlock()
	var image []byte
	var err error
	if useHost {
		var shot host.CaptureScreenResult
		shot, err = host.CaptureScreen(ctx, host.CaptureScreenRequest{MaxWidth: 960, Quality: 65, IncludeCursor: true})
		image = shot.JPEG
	} else if p != nil {
		image, err = p.Thumbnail(ctx)
	} else {
		return nil, sql.ErrNoRows
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil || gen != r.gen || ctx.Err() != nil || r.ctx.Err() != nil || (r.t.State != "running" && r.t.State != "waiting_user") {
		return nil, sql.ErrNoRows
	}
	return image, nil
}
