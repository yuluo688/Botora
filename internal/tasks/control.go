package tasks

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"botora/internal/browser"
	"botora/internal/host"
	"botora/internal/store"
)

type lease struct {
	r            *run
	owner, token string
	gen          uint64
	expires      time.Time
	conn         *Control
	timer        *time.Timer
	ctx          context.Context
	cancel       context.CancelFunc
}

func newLease(r *run, owner string) *lease {
	ctx, cancel := context.WithCancel(r.localizedContext())
	return &lease{r: r, owner: owner, token: store.ID(), gen: r.gen, ctx: ctx, cancel: cancel}
}

type Control struct {
	l            *lease
	page         *browser.Page
	ctx          context.Context
	cancel       context.CancelFunc
	cast         *browser.Cast
	hostCast     *host.ScreenCast
	hostVideo    bool
	hostViewport uint64
	hoverSeq     uint64
	pt           browser.Pointer
	seq          uint64
	workspace    controlPage
}

func (c *Control) Done() <-chan struct{} { return c.ctx.Done() }
func (c *Control) PageID() string        { return c.workspace.ID }
func (c *Control) InteractiveWeb() bool  { return c.workspace.InteractiveWeb }
func (c *Control) HostDesktop() bool     { return c.workspace.HostDesktop }
func (c *Control) DesktopVideoCast() *host.ScreenCast {
	if c.hostVideo {
		return c.hostCast
	}
	return nil
}
func (c *Control) WebState() browser.ManualState {
	if !c.InteractiveWeb() {
		return browser.ManualState{}
	}
	return c.page.ManualState()
}
func (c *Control) Frames() <-chan *browser.Frame {
	if c.hostCast != nil {
		return c.hostCast.Frames
	}
	return c.cast.Frames
}
func (c *Control) CastDone() <-chan struct{} {
	if c.hostCast != nil {
		return c.hostCast.Done()
	}
	return c.cast.Done()
}

func (c *Control) CastError() error {
	if c.hostCast != nil {
		return c.hostCast.Err()
	}
	return nil
}

func (c *Control) stopCapture() {
	if c.hostCast != nil {
		c.hostCast.Stop()
		return
	}
	if c.page != nil {
		c.page.Reset(&c.pt)
		if c.cast != nil {
			c.page.Stop(c.cast)
		}
	}
}

func (c *Control) startCapture(p controlPage) error {
	c.workspace, c.page = p, p.page
	c.cast, c.hostCast, c.pt = nil, nil, browser.Pointer{}
	var err error
	if p.hostDesktop {
		viewport := c.hostViewport + 1
		c.hostViewport += 1 << 20
		if c.hostVideo {
			c.hostCast = host.StartScreenCastDeferred(c.ctx, viewport)
			return nil
		}
		c.hostCast, err = host.StartScreenCastChecked(c.ctx, viewport)
		return err
	}
	c.cast, err = c.page.Start(c.ctx)
	return err
}

func (s *Service) Takeover(id string, version int, owner string) (store.Task, string, error) {
	return s.TakeoverBot("", id, version, owner)
}

func (s *Service) TakeoverBot(bot, id string, version int, owner string) (store.Task, string, error) {
	s.mu.Lock()
	if s.db.TaskAdmissionPaused() {
		s.mu.Unlock()
		return store.Task{}, "", store.ErrUpdateInProgress
	}
	r := s.active[id]
	if r == nil || (bot != "" && r.t.BotID != bot) || len(livePages(r)) == 0 || r.t.Version != version || s.closing {
		s.mu.Unlock()
		return store.Task{}, "", store.ErrConflict
	}
	if s.lease != nil {
		if s.lease.r == r && s.lease.owner == owner && s.lease.conn == nil && r.t.State == "manual" && time.Now().Before(s.lease.expires) {
			// A refresh in the same session can renew a disconnected claim,
			// invalidating the old token without restoring automation.
			s.lease.token = store.ID()
			s.lease.expires = time.Now().Add(s.lease.r.opt.Grace)
			s.expire(s.lease)
			t, token := r.t, s.lease.token
			s.mu.Unlock()
			return t, token, nil
		}
		busy := Busy{s.lease.r.t.BotID}
		t := r.t
		s.mu.Unlock()
		return t, "", busy
	}
	if r.t.State != "running" && r.t.State != "waiting_user" && r.t.State != "manual" {
		t := r.t
		s.mu.Unlock()
		return t, "", store.ErrConflict
	}
	if r.t.PendingInput != nil {
		t := r.t
		s.mu.Unlock()
		return t, "", store.ErrConflict
	}
	if r.t.State == "running" {
		if err := s.change(r, "pausing", "已封住新的自动动作，正在移交"); err != nil {
			t := r.t
			s.mu.Unlock()
			return t, "", err
		}
	}
	r.gen++
	if r.stepCancel != nil {
		r.stepCancel()
	}
	l := newLease(r, owner)
	l.expires = time.Now().Add(r.opt.Grace)
	s.lease = l
	s.mu.Unlock()
	r.gate.Lock()
	defer r.gate.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lease != l || r.ctx.Err() != nil {
		return r.t, "", ErrControl
	}
	pages := livePages(r)
	if len(pages) == 0 {
		s.revoke()
		if r.t.State == "pausing" {
			_ = s.change(r, "running", "页面已不可接管，Bot 将重新观察并继续")
		}
		return r.t, "", ErrControl
	}
	if r.assistantWeb {
		if r.workspaceSession != nil {
			r.workspaceSession.AbortRecording("录屏已被人工接管中断，如需继续请重新开始录屏")
		}
		p, _ := findPage(pages, focusPage(r, pages))
		r.focus, r.page = p.ID, p.page
	}
	if r.t.State != "manual" {
		message := "人工接管中；断线不会自动恢复执行"
		if r.hostScreenActive && !r.assistantWeb {
			message = "电脑桌面由你接管；操作完成后请交还 Bot"
		} else if r.workspaceWeb {
			message = "Bot 已暂停；你正在操作同一浏览器页面，交还后继续"
		}
		if err := s.change(r, "manual", message); err != nil {
			s.revoke()
			return r.t, "", err
		}
	}
	l.expires = time.Now().Add(l.r.opt.Grace)
	s.expire(l)
	return r.t, l.token, nil
}

func (s *Service) expire(l *lease) {
	if l.timer != nil {
		l.timer.Stop()
	}
	l.timer = time.AfterFunc(time.Until(l.expires), func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.lease == l && l.conn == nil && !time.Now().Before(l.expires) {
			s.revoke()
			_ = s.record(l.r, "control_available", "接管连接已超时；Bot 保持暂停，可重新接管或交还")
		}
	})
}

func (s *Service) revoke() {
	if s.lease == nil {
		return
	}
	if s.lease.cancel != nil {
		s.lease.cancel()
	}
	if s.lease.timer != nil {
		s.lease.timer.Stop()
	}
	if s.lease.conn != nil {
		s.lease.conn.cancel()
	}
	if s.lease.r.savedRevision != "" {
		s.lease.r.cancel()
	}
	s.lease = nil
}

func (s *Service) RevokeOwner(owner string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lease != nil && s.lease.owner == owner {
		s.revoke()
	}
}

func (s *Service) RevokeControl() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revoke()
}

func (s *Service) Connect(ctx context.Context, id, owner, token string) (*Control, error) {
	return s.ConnectBot(ctx, "", id, owner, token)
}

func (s *Service) ConnectBot(ctx context.Context, bot, id, owner, token string) (*Control, error) {
	return s.connect(ctx, bot, id, "", owner, token, false)
}

func (s *Service) ConnectBotVideo(ctx context.Context, bot, id, owner, token string) (*Control, error) {
	return s.connect(ctx, bot, id, "", owner, token, true)
}

func (s *Service) ConnectSavedWorkspace(ctx context.Context, bot, revision, owner, token string) (*Control, error) {
	if bot == "" || len(revision) != 48 {
		return nil, ErrControl
	}
	return s.connect(ctx, bot, "", revision, owner, token, false)
}

func (s *Service) connect(ctx context.Context, bot, id, revision, owner, token string, video bool) (*Control, error) {
	s.mu.Lock()
	l := s.lease
	if l == nil || l.r.t.ID != id || l.r.savedRevision != revision || (bot != "" && l.r.t.BotID != bot) || l.owner != owner || l.token != token || l.conn != nil || time.Now().After(l.expires) || l.r.t.State != "manual" {
		s.mu.Unlock()
		return nil, ErrControl
	}
	if revision != "" {
		if _, err := s.db.Session(owner); err != nil {
			s.mu.Unlock()
			return nil, ErrControl
		}
	}
	pages := livePages(l.r)
	p, ok := findPage(pages, focusPage(l.r, pages))
	if !ok {
		s.mu.Unlock()
		return nil, ErrControl
	}
	c, cancel := context.WithCancel(ctx)
	control := &Control{l: l, ctx: c, cancel: cancel, hostVideo: video}
	l.conn = control
	l.timer.Stop()
	s.mu.Unlock()
	l.r.gate.Lock()
	err := s.startControlCapture(control, p)
	l.r.gate.Unlock()
	if err != nil || c.Err() != nil {
		if err != nil && c.Err() == nil {
			slog.Warn("control capture failed", "error", err)
		}
		s.Disconnect(control)
		if err != nil && c.Err() == nil {
			return nil, fmt.Errorf("无法开启接管画面：%w", err)
		}
		return nil, errors.New("无法开启接管画面；可以重连或取消任务")
	}
	return control, nil
}

func (s *Service) startControlCapture(c *Control, p controlPage) error {
	s.mu.Lock()
	valid := s.validControl(c)
	s.mu.Unlock()
	if !valid {
		return ErrControl
	}
	if c.l.r.workspaceWeb || p.hostDesktop {
		return c.startCapture(p)
	}
	return ErrControl
}

// RefreshControlTabs discovers popups while the human owns the workspace. It
// only updates the list: focus/capture change exclusively via SelectControlPage.
func (s *Service) RefreshControlTabs(c *Control) ([]WorkspacePage, error) {
	r := c.l.r
	s.mu.Lock()
	if !s.validControl(c) {
		s.mu.Unlock()
		return nil, ErrControl
	}
	if r.workspaceSession == nil || !r.workspaceWeb {
		s.mu.Unlock()
		return nil, nil
	}
	s.mu.Unlock()
	r.gate.Lock()
	defer r.gate.Unlock()
	s.mu.Lock()
	if !s.validControl(c) {
		s.mu.Unlock()
		return nil, ErrControl
	}
	session := r.workspaceSession
	s.mu.Unlock()
	if session == nil || !r.workspaceWeb {
		return nil, nil
	}
	tabs, err := session.WorkspaceTabs(c.ctx)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	if !s.validControl(c) {
		s.mu.Unlock()
		return nil, ErrControl
	}
	changed := workspaceTabsChangedLocked(r, session, tabs)
	updateWorkspaceTabsLocked(r, session, tabs, false)
	pages := make([]WorkspacePage, 0, len(r.pages))
	for _, p := range livePages(r) {
		pages = append(pages, p.WorkspacePage)
	}
	s.mu.Unlock()
	if changed {
		_ = s.checkpointWorkspace(c.ctx, r.t.BotID, session)
	}
	return pages, nil
}

// SelectControlPage switches capture without relinquishing the Bot's lease.
// The websocket event loop owns the capture fields; the task gate fences input
// and teardown against this change.
func (s *Service) SelectControlPage(c *Control, seq uint64, id string) error {
	r := c.l.r
	r.gate.Lock()
	defer r.gate.Unlock()
	err := s.selectControlPageLocked(c, seq, id)
	if err == nil && r.workspaceSession != nil {
		_ = s.checkpointWorkspace(c.ctx, r.t.BotID, r.workspaceSession)
	}
	return err
}

func (s *Service) selectControlPageLocked(c *Control, seq uint64, id string) error {
	r := c.l.r
	s.mu.Lock()
	if !s.validControl(c) {
		s.mu.Unlock()
		return ErrControl
	}
	if seq <= c.seq {
		s.mu.Unlock()
		return nil
	}
	c.seq = seq
	p, ok := findPage(livePages(r), id)
	if !ok {
		s.mu.Unlock()
		return errors.New("此页面不属于当前可控工作区")
	}
	s.mu.Unlock()
	if c.PageID() == id {
		return nil
	}
	c.stopCapture()
	if err := s.startControlCapture(c, p); err != nil {
		slog.Warn("control page switch failed", "error", err)
		c.cancel()
		return ErrControl
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.validControl(c) {
		return ErrControl
	}
	r.focus = p.ID
	if r.assistantWeb {
		r.page = p.page
		if r.workspaceSession != nil {
			r.workspaceSession.Page = p.page
		}
		select {
		case r.wake <- struct{}{}:
		default:
		}
	}
	return nil
}

// CloseControlPage is explicit: it can discard unsaved page state. Switching
// capture before closing the selected tab fences stale screen input.
func (s *Service) CloseControlPage(c *Control, seq uint64, id string) error {
	r := c.l.r
	r.gate.Lock()
	defer r.gate.Unlock()
	s.mu.Lock()
	if !s.validControl(c) {
		s.mu.Unlock()
		return ErrControl
	}
	if seq <= c.seq {
		s.mu.Unlock()
		return nil
	}
	if !r.workspaceWeb || r.workspaceSession == nil {
		c.seq = seq
		s.mu.Unlock()
		return errors.New("当前工作区不支持关闭标签")
	}
	session := r.workspaceSession
	s.mu.Unlock()
	tabs, err := session.WorkspaceTabs(c.ctx)
	if err != nil {
		return err
	}
	s.mu.Lock()
	if !s.validControl(c) {
		s.mu.Unlock()
		return ErrControl
	}
	updateWorkspaceTabsLocked(r, session, tabs, false)
	pages := livePages(r)
	wanted, ok := findPage(pages, id)
	if !ok || len(pages) <= 1 {
		c.seq = seq
		s.mu.Unlock()
		return errors.New("标签不存在或是最后一个标签，不能关闭")
	}
	var fallback string
	if c.page == wanted.page {
		for _, p := range pages {
			if p.ID != id {
				fallback = p.ID
				break
			}
		}
	}
	s.mu.Unlock()
	if fallback != "" {
		if err := s.selectControlPageLocked(c, seq, fallback); err != nil {
			return err
		}
	} else {
		s.mu.Lock()
		c.seq = seq
		s.mu.Unlock()
	}
	if err := session.CloseWorkspaceTab(c.ctx, id); err != nil {
		return err
	}
	_ = s.checkpointWorkspace(c.ctx, r.t.BotID, session)
	tabs, err = session.WorkspaceTabs(c.ctx)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.validControl(c) {
		return ErrControl
	}
	updateWorkspaceTabsLocked(r, session, tabs, false)
	return nil
}

// Called with s.mu held.
func (s *Service) validControl(c *Control) bool {
	r := c.l.r
	return s.lease == c.l && c.l.conn == c && c.l.gen == r.gen && c.ctx.Err() == nil && r.ctx.Err() == nil && r.t.State == "manual"
}

func (s *Service) Disconnect(c *Control) {
	c.cancel()
	r := c.l.r
	r.gate.Lock()
	defer r.gate.Unlock()
	c.stopCapture()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.lease == c.l && c.l.conn == c {
		c.l.conn = nil
		c.l.expires = time.Now().Add(c.l.r.opt.Grace)
		s.expire(c.l)
		_ = s.record(r, "control_disconnected", "接管画面已断开；Bot 保持暂停")
	}
}

// DesktopHover accepts only disposable cursor movement from the unordered channel.
// Reliable input still uses the control socket and its own sequence fence.
func (s *Service) DesktopHover(c *Control, cast *host.ScreenCast, in browser.Input) {
	if in.Kind != "hover" {
		return
	}
	r := c.l.r
	r.gate.Lock()
	defer r.gate.Unlock()
	s.mu.Lock()
	if !s.validControl(c) || c.hostCast != cast ||
		in.Seq <= c.seq || in.Seq <= c.hoverSeq {
		s.mu.Unlock()
		return
	}
	c.hoverSeq = in.Seq
	s.mu.Unlock()
	_ = cast.Apply(c.ctx, in)
}

func (s *Service) Input(c *Control, in browser.Input) error {
	r := c.l.r
	r.gate.Lock()
	defer r.gate.Unlock()
	defer func() {
		if r.workspaceWeb && r.workspaceSession != nil && c.ctx.Err() == nil && (in.Kind == "tap" || in.Kind == "navigate" || in.Kind == "back" || in.Kind == "forward" || in.Kind == "reload") {
			_ = s.checkpointWorkspace(c.ctx, r.t.BotID, r.workspaceSession)
		}
	}()
	s.mu.Lock()
	if !s.validControl(c) {
		s.mu.Unlock()
		return ErrControl
	}
	if in.Seq <= c.seq {
		s.mu.Unlock()
		return nil
	}
	c.seq = in.Seq
	if c.hostCast != nil && in.Kind == "hover" && in.Seq <= c.hoverSeq {
		s.mu.Unlock()
		return nil
	}
	s.mu.Unlock()
	if c.hostCast != nil {
		return c.hostCast.Apply(c.ctx, in)
	}
	if c.InteractiveWeb() && r.workspaceWeb {
		switch in.Kind {
		case "navigate":
			return c.page.WorkspaceNavigate(c.ctx, in.Text)
		case "back":
			return c.page.ManualHistory(c.ctx, -1)
		case "forward":
			return c.page.ManualHistory(c.ctx, 1)
		case "reload":
			return c.page.ManualReload(c.ctx)
		case "dialog_accept":
			return c.page.ManualDialog(c.ctx, true, in.Text)
		case "dialog_dismiss":
			return c.page.ManualDialog(c.ctx, false, "")
		}
	} else if in.Kind == "navigate" || in.Kind == "back" || in.Kind == "forward" || in.Kind == "reload" || in.Kind == "dialog_accept" || in.Kind == "dialog_dismiss" {
		return errors.New("当前没有可操作的网页浏览器")
	}
	return c.page.Apply(c.ctx, c.cast, in, &c.pt)
}

func (s *Service) Release(id string, version int, owner string) (store.Task, error) {
	return s.ReleaseBot("", id, version, owner)
}

func (s *Service) ReleaseBot(bot, id string, version int, owner string) (store.Task, error) {
	return s.releaseBot(bot, id, version, owner, false)
}

func (s *Service) forceReleaseRun(r *run) error {
	_, err := s.releaseBot("", r.t.ID, r.t.Version, "", true)
	return err
}

func (s *Service) releaseBot(bot, id string, version int, owner string, force bool) (store.Task, error) {
	s.mu.Lock()
	r := s.active[id]
	if r == nil || (bot != "" && r.t.BotID != bot) || (!force && (r.t.State != "manual" || r.t.Version != version)) || (force && r.t.State != "manual" && (s.lease == nil || s.lease.r != r)) {
		s.mu.Unlock()
		return store.Task{}, store.ErrConflict
	}
	if !force && s.lease != nil && s.lease.r == r && s.lease.owner != owner {
		s.mu.Unlock()
		return store.Task{}, ErrControl
	}
	var c *Control
	if s.lease != nil && s.lease.r == r {
		c = s.lease.conn
		s.revoke()
	}
	if r.t.State != "pausing" {
		if err := s.change(r, "pausing", "控制权已撤销，正在重新观察页面"); err != nil {
			t := r.t
			s.mu.Unlock()
			return t, err
		}
	}
	r.gen++
	if r.stepCancel != nil {
		r.stepCancel()
	}
	s.mu.Unlock()
	r.gate.Lock()
	defer r.gate.Unlock()
	if c != nil {
		c.stopCapture()
	}
	s.mu.Lock()
	if r.hostScreenActive && (!r.assistantWeb || r.focus == host.HostScreenTarget) {
		defer s.mu.Unlock()
		if r.t.State != "pausing" || r.ctx.Err() != nil {
			return r.t, store.ErrConflict
		}
		err := s.change(r, "running", "人工已交还电脑桌面，Bot 正在恢复任务")
		if err == nil {
			r.hostResumeHandback = true
		}
		return r.t, err
	}
	if r.workspaceWeb {
		selected, ok := findPage(livePages(r), r.focus)
		s.mu.Unlock()
		var observeErr error
		if !ok || selected.page == nil {
			observeErr = ErrControl
		} else {
			_, observeErr = selected.page.ObserveWorkspace(r.ctx)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if r.t.State != "pausing" || r.ctx.Err() != nil {
			return r.t, store.ErrConflict
		}
		if observeErr != nil {
			_ = s.change(r, "interrupted", "交还后无法读取浏览器页面")
			r.cancel()
			return r.t, observeErr
		}
		err := s.change(r, "running", "人工已交还同一浏览器页面；Bot 将重新观察")
		if err == nil {
			r.workspaceHandbacks++
		}
		return r.t, err
	}
	defer s.mu.Unlock()
	_ = s.change(r, "interrupted", "当前任务不存在可交还的受控页面")
	r.cancel()
	return r.t, ErrControl
}
