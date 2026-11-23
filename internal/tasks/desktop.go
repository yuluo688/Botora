package tasks

import (
	"context"
	"strings"
	"time"

	"bothub/internal/agent"
	"bothub/internal/desktop"
	"bothub/internal/store"
)

func (s *Service) DesktopEnabled() bool {
	if s == nil {
		return false
	}
	o := s.opt.Load()
	return o.ProductionModel != nil && o.Desktop != nil
}

func (s *Service) runDesktop(r *run, t store.Task) {
	fail := func(message string) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if r.ctx.Err() != nil {
			s.interruptOnExit(r)
		} else {
			_ = s.change(r, "failed", message)
		}
	}
	if r.opt.ProductionModel == nil || r.opt.Desktop == nil {
		fail("隔离桌面或正式模型未配置")
		return
	}
	select {
	case s.desktopSlots <- struct{}{}:
		defer func() { <-s.desktopSlots }()
	case <-r.ctx.Done():
		fail("等待隔离桌面已取消")
		return
	}
	if t.Automate {
		s.runDesktopAgent(r, t, fail)
		return
	}
	ctx, stop := context.WithTimeout(r.ctx, 45*time.Second)
	// Do not use browsing history, login credentials or other workspace files.
	text, err := agent.RunChat(ctx, r.opt.ProductionModel, agent.Conversation{}, "根据目标写一份可在隔离图形编辑器里审阅的纯文本草稿。不要要求输入凭据，不要声称已执行操作。目标："+t.Goal)
	stop()
	if err != nil {
		fail(modelFailure(err, "未能生成编辑器草稿"))
		return
	}
	text = strings.TrimSpace(text)
	if text == "" || !desktop.ValidNote(text) {
		fail("编辑器草稿为空或超过 8 KiB；请缩短任务")
		return
	}
	session, err := r.opt.Desktop.Open(r.ctx, t.RunID, text)
	if err != nil {
		fail("无法启动隔离编辑器，请检查本地镜像、rootless Podman 和资源限制")
		return
	}
	defer func() {
		s.mu.Lock()
		if s.lease != nil && s.lease.r == r {
			s.revoke()
		}
		s.mu.Unlock()
		r.gate.Lock()
		defer r.gate.Unlock()
		session.Close()
	}()
	s.mu.Lock()
	if r.ctx.Err() != nil {
		s.interruptOnExit(r)
		s.mu.Unlock()
		return
	}
	r.editor = session
	err = s.change(r, "waiting_user", "草稿已载入隔离编辑器；请接管、审阅并交还")
	s.mu.Unlock()
	if err == nil {
		deadline := time.NewTimer(25 * time.Minute)
		defer deadline.Stop()
		s.waitForHumanUntil(r, session.Done(), deadline.C)
	}
}

func (s *Service) runDesktopAgent(r *run, t store.Task, fail func(string)) {
	ctx, stop := context.WithTimeout(r.ctx, 105*time.Second)
	defer stop()
	session, err := r.opt.Desktop.Open(ctx, t.RunID, "")
	if err != nil {
		fail("无法启动隔离编辑器，请检查本机 rootless Podman 和镜像")
		return
	}
	defer session.Close()
	_ = s.record(r, "desktop_ready", "已打开独立文本编辑器，模型开始操作")
	text, err := agent.RunEditor(ctx, r.opt.ProductionModel, t.Goal, session)
	if err != nil {
		fail(modelFailure(err, "模型未写入并核对有效文本；未保存产物"))
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.ctx.Err() != nil {
		s.interruptOnExit(r)
		return
	}
	if ctx.Err() != nil {
		_ = s.change(r, "failed", "隔离编辑任务超时；未保存产物")
		return
	}
	updated, err := s.db.CompleteDesktop(r.t.ID, r.t.Version, text)
	if err != nil {
		_ = s.change(r, "interrupted", "未能保存已核对的文本产物")
		return
	}
	r.t = updated
}

// finishDesktop executes under the same gate as input. After moving to
// pausing, the old viewer can no longer change the editor's result.
func (s *Service) finishDesktop(r *run) (store.Task, error) {
	text, readErr := r.editor.Read(r.ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.ctx.Err() != nil || r.t.State != "pausing" {
		return r.t, store.ErrConflict
	}
	if readErr != nil {
		err := s.change(r, "failed", "交还后未能读取编辑器，未保存文本产物")
		return r.t, err
	}
	t, err := s.db.CompleteDesktop(r.t.ID, r.t.Version, text)
	if err != nil {
		r.cancel()
		return r.t, err
	}
	r.t = t
	select {
	case r.wake <- struct{}{}:
	default:
	}
	return t, nil
}
