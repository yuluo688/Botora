package tasks

import (
	"time"

	"bothub/internal/store"
)

func (s *Service) ProfilesEnabled() bool { return s != nil && s.opt.Load().Profiles != nil }

const legacyLoginURL = "https://github.com/login"

func (s *Service) BrowserLoginURL() string {
	if s != nil {
		if opt := s.opt.Load(); opt.LoginProfiles != nil {
			return opt.LoginURL
		}
	}
	return ""
}

func (s *Service) profile(r *run, t store.Task) {
	profiles, entry := r.opt.LoginProfiles, r.opt.LoginURL
	if t.Site == "github" {
		profiles, entry = r.opt.Profiles, legacyLoginURL
	}
	if profiles == nil || entry == "" || (t.Site != "github" && t.Site != entry) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if r.ctx.Err() != nil {
			s.interruptOnExit(r)
			return
		}
		_ = s.change(r, "failed", "该人工登录入口未启用或已变更，未打开站点")
		return
	}
	p, err := profiles.OpenAt(r.ctx, t.BotID, entry)
	if p != nil {
		defer func() {
			s.mu.Lock()
			if s.lease != nil && s.lease.r == r {
				s.revoke()
			}
			s.mu.Unlock()
			r.gate.Lock()
			defer r.gate.Unlock()
			p.Close()
		}()
	}
	s.mu.Lock()
	if r.ctx.Err() != nil {
		s.interruptOnExit(r)
		s.mu.Unlock()
		return
	}
	if err != nil {
		_ = s.change(r, "failed", "无法打开获准的登录站点，请检查连通性、站点范围和浏览器")
		s.mu.Unlock()
		return
	}
	r.page, r.profile = p.Page, p
	if err = s.change(r, "waiting_user", "请接管会话；只允许人工操作，结束时保存各 Bot 独立资料"); err != nil {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	deadline := time.NewTimer(12 * time.Minute)
	defer deadline.Stop()
	s.waitForHumanUntil(r, p.Done(), deadline.C)
}

func (s *Service) waitForHuman(r *run, done <-chan struct{}) {
	s.waitForHumanUntil(r, done, nil)
}

func (s *Service) waitForHumanUntil(r *run, done <-chan struct{}, deadline <-chan time.Time) {
	for {
		lost := false
		select {
		case <-r.ctx.Done():
		case <-done:
			lost = true
		case <-deadline:
			lost = true
		case <-r.wake:
		}
		s.mu.Lock()
		finished := r.t.State == "succeeded" || r.t.State == "cancelled" || r.t.State == "failed" || r.t.State == "interrupted"
		if lost && r.t.Kind == store.KindProfile && r.t.State == "pausing" && r.ctx.Err() == nil {
			// Handback deliberately closes the Chromium target before it
			// writes the terminal state. Wait for that transition.
			done, deadline = nil, nil
			s.mu.Unlock()
			continue
		}
		if !finished && (r.ctx.Err() != nil || lost) {
			if lost && r.t.Kind == store.KindProfile && r.ctx.Err() == nil {
				_ = s.change(r, "interrupted", "人工登录会话到期或页面已关闭；未确认登录结果，不自动重试")
			} else {
				s.interruptOnExit(r)
			}
			finished = true
		}
		s.mu.Unlock()
		if finished {
			return
		}
	}
}
