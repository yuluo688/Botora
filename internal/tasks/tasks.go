// Package tasks owns queue workers and serializes browser actions against manual control.
package tasks

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"bothub/internal/agent"
	"bothub/internal/browser"
	"bothub/internal/desktop"
	"bothub/internal/store"
	"bothub/internal/xpost"
	"github.com/cloudwego/eino/components/model"
)

var ErrControl = errors.New("当前没有可用的控制权")
var errFenced = errors.New("执行代次已撤销")

const workerLimit = 3

type Busy struct{ BotID string }

func (b Busy) Error() string { return "接管名额已被 " + b.BotID + " 占用" }

type Options struct {
	Interval          time.Duration
	Target            int
	Grace             time.Duration
	FixtureModel      model.ToolCallingChatModel
	ProductionModel   model.ToolCallingChatModel
	X                 XPublisher
	Profiles          *browser.Profiles
	LoginProfiles     *browser.Profiles
	WorkspaceProfiles *browser.Profiles
	LoginURL          string
	LoginReadURL      string
	LoginReadSelector string
	LoginReadPath     string
	LoginReadJSON     string
	Workspace         string
	Desktop           *desktop.Runner
}

type XPublisher interface {
	Account() string
	Publish(context.Context, string) xpost.Result
	Verify(context.Context, string, string, int64) bool
}

type Service struct {
	ctx          context.Context
	cancel       context.CancelFunc
	db           *store.Store
	browser      *browser.Manager
	opt          atomic.Pointer[Options]
	mu           sync.Mutex
	screenMu     sync.Mutex
	active       map[string]*run
	idleBrowsers map[string]*browser.ProfileSession // one retained workspace per Bot
	idleControl  *run                               // a manually reopened public workspace, outside the worker pool
	lease        *lease
	wg           sync.WaitGroup
	closing      bool
	browserSlots chan struct{}
	modelSlots   chan struct{}
	desktopSlots chan struct{}
}

type run struct {
	t                  store.Task
	opt                *Options // immutable settings as of queue claim
	ctx                context.Context
	cancel             context.CancelFunc
	page               *browser.Page
	gate               sync.Mutex
	gen                uint64
	wake               chan struct{}
	stepCancel         context.CancelFunc
	last               browser.State
	public             lessonPage
	webURL             string // last verified anonymous URL for legacy chat browsing
	webPage            *browser.PublicPage
	assistantWeb       bool                    // read-only tool browser owned by the live assistant loop
	workspaceWeb       bool                    // shared live page, fenced during human control
	workspaceHandbacks int                     // successful handbacks, protected by Service.mu
	workspaceSession   *browser.ProfileSession // shared tabs, only changed under the action gate
	pages              []controlPage           // verified assistant pages, protected by Service.mu
	focus              string                  // selected workspace page, protected by Service.mu
	lesson             *lessonRecording
	editor             *desktop.Session
	profile            *browser.ProfileSession
	login              *taskLogin // temporary login for just this claimed run
	savedRevision      string     // nonempty only for an idle workspace; no task row
	closed             chan struct{}
}

type lease struct {
	r            *run
	owner, token string
	gen          uint64
	expires      time.Time
	conn         *Control
	ready        bool // screencast and first frame delivered to this control stream
	timer        *time.Timer
	ctx          context.Context
	cancel       context.CancelFunc
	manual       *browser.ManualBrowser // task gate only
}

func newLease(r *run, owner string) *lease {
	ctx, cancel := context.WithCancel(r.ctx)
	return &lease{r: r, owner: owner, token: store.ID(), gen: r.gen, ctx: ctx, cancel: cancel}
}

func (l *lease) closeManual() {
	if l.manual != nil {
		l.manual.Close()
		l.manual = nil
	}
}

type Control struct {
	l           *lease
	page        *browser.Page
	ctx         context.Context
	cancel      context.CancelFunc
	cast        *browser.Cast
	editor      *desktop.Session
	desktopCast *desktop.Cast
	pt          browser.Pointer
	seq         uint64
	workspace   controlPage
}

func (c *Control) Done() <-chan struct{} { return c.ctx.Done() }
func (c *Control) PageID() string        { return c.workspace.ID }
func (c *Control) PublicFrame() bool     { return c.workspace.PublicFrame }
func (c *Control) InteractiveWeb() bool  { return c.workspace.InteractiveWeb }
func (c *Control) WebState() browser.ManualState {
	if !c.InteractiveWeb() {
		return browser.ManualState{}
	}
	return c.page.ManualState()
}
func (c *Control) Frames() <-chan *browser.Frame {
	if c.desktopCast != nil {
		return c.desktopCast.Frames
	}
	return c.cast.Frames
}
func (c *Control) CastDone() <-chan struct{} {
	if c.desktopCast != nil {
		return c.desktopCast.Done()
	}
	return c.cast.Done()
}

func (c *Control) stopCapture() {
	if c.desktopCast != nil {
		c.desktopCast.Stop()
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
	c.workspace, c.page, c.editor = p, p.page, p.editor
	c.cast, c.desktopCast, c.pt = nil, nil, browser.Pointer{}
	if c.editor != nil {
		c.desktopCast = c.editor.Start(c.ctx)
		return nil
	}
	var err error
	c.cast, err = c.page.Start(c.ctx)
	return err
}

func New(ctx context.Context, db *store.Store, b *browser.Manager, opt Options) *Service {
	c, cancel := context.WithCancel(ctx)
	s := &Service{ctx: c, cancel: cancel, db: db, browser: b, active: make(map[string]*run), idleBrowsers: make(map[string]*browser.ProfileSession), browserSlots: make(chan struct{}, 3), modelSlots: make(chan struct{}, 3), desktopSlots: make(chan struct{}, 1)}
	s.opt.Store(s.prepare(opt))
	s.wg.Add(workerLimit + 2)
	for range workerLimit {
		go s.worker()
	}
	go s.schedule()
	go s.publish()
	return s
}

func (s *Service) prepare(opt Options) *Options {
	if opt.Interval <= 0 {
		opt.Interval = 1200 * time.Millisecond
	}
	if opt.FixtureModel != nil {
		// Keep the real API cost bounded for the fixed diagnostic workflow.
		if opt.Target < 3 || opt.Target > 6 {
			opt.Target = 4
		}
	} else if opt.Target < 3 {
		opt.Target = 24
	}
	if opt.Grace <= 0 {
		opt.Grace = 15 * time.Second
	}
	if opt.FixtureModel != nil {
		opt.FixtureModel = limitedModel{opt.FixtureModel, s.modelSlots}
	}
	if opt.ProductionModel != nil {
		opt.ProductionModel = limitedModel{opt.ProductionModel, s.modelSlots}
	}
	return &opt
}

// ApplySettings serializes persistence and swapping against queue and X claims.
// Work already claimed continues with its original model and permissions.
func (s *Service) ApplySettings(opt Options, save func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := save(); err != nil {
		return err
	}
	s.opt.Store(s.prepare(opt))
	return nil
}

func (s *Service) Close() {
	s.mu.Lock()
	s.closing = true
	s.revoke()
	s.cancel()
	s.mu.Unlock()
	s.wg.Wait()
	s.mu.Lock()
	retained := s.idleBrowsers
	s.idleBrowsers = nil
	s.mu.Unlock()
	for _, session := range retained {
		_ = session.Finish()
		<-s.browserSlots
	}
}

func (s *Service) ChatEnabled() bool { return s != nil && s.opt.Load().ProductionModel != nil }

func (s *Service) ChatOpenEnabled() bool { return s != nil && s.browser != nil }

func (s *Service) BrowserReady(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.active[id]
	return r != nil && r.page != nil
}

func (s *Service) worker() {
	defer s.wg.Done()
	for s.ctx.Err() == nil {
		s.mu.Lock()
		if s.closing {
			s.mu.Unlock()
			return
		}
		busy := make([]string, 0, len(s.active))
		for _, r := range s.active {
			busy = append(busy, r.t.BotID)
		}
		if s.idleControl != nil {
			busy = append(busy, s.idleControl.t.BotID)
		}
		t, err := s.db.ClaimNext(s.ctx, busy)
		if err == nil {
			ctx, cancel := context.WithCancel(s.ctx)
			r := &run{t: t, opt: s.opt.Load(), ctx: ctx, cancel: cancel, gen: 1, wake: make(chan struct{}, 1), closed: make(chan struct{})}
			s.active[t.ID] = r
			s.mu.Unlock()
			s.play(r, t)
			continue
		}
		s.mu.Unlock()
		if !errors.Is(err, sql.ErrNoRows) && s.ctx.Err() == nil {
			slog.Error("claim failed")
		}
		select {
		case <-s.ctx.Done():
			return
		case <-time.After(150 * time.Millisecond):
		}
	}
}

func (s *Service) change(r *run, state, message string) error {
	t, err := s.db.Transition(r.t.ID, r.t.Version, state, message)
	if err != nil {
		return err
	}
	r.t = t
	select {
	case r.wake <- struct{}{}:
	default:
	}
	return nil
}

func (s *Service) record(r *run, kind, message string) error {
	if r.savedRevision != "" {
		return nil // no synthetic task or task events for manual workspace review
	}
	return s.db.Event(r.t.ID, kind, message)
}

func (s *Service) play(r *run, task store.Task) {
	defer func() {
		s.mu.Lock()
		if s.lease != nil && s.lease.r == r {
			s.revoke()
		}
		s.mu.Unlock()
		r.cancel()
		r.gate.Lock()
		if task.Kind == store.KindFixture && r.page != nil {
			r.page.Close()
		}
		r.gate.Unlock()
		s.mu.Lock()
		delete(s.active, task.ID)
		close(r.closed)
		s.mu.Unlock()
	}()
	if task.Kind != store.KindChat && task.Kind != store.KindPatch && task.Kind != store.KindDesktop {
		select {
		case s.browserSlots <- struct{}{}:
			defer func() { <-s.browserSlots }()
		case <-r.ctx.Done():
			s.mu.Lock()
			s.interruptOnExit(r)
			s.mu.Unlock()
			return
		}
	}
	switch task.Kind {
	case store.KindDesktop:
		s.runDesktop(r, task)
		return
	case store.KindChat:
		s.chat(r, task)
		return
	case store.KindChatBrowse, store.KindLesson:
		s.browse(r, task)
		return
	case store.KindPreview, store.KindPublic:
		s.mu.Lock()
		if r.ctx.Err() != nil {
			s.interruptOnExit(r)
		} else {
			_ = s.change(r, "failed", "旧站点预览已移除；历史记录保留，请从聊天发送公开网址")
		}
		s.mu.Unlock()
		return
	case store.KindProfile:
		s.profile(r, task)
		return
	case store.KindPatch:
		s.patch(r, task)
		return
	}
	botID := task.BotID
	p, err := s.browser.Open(r.ctx, botID)
	s.mu.Lock()
	r.page = p
	if r.ctx.Err() != nil {
		s.interruptOnExit(r)
		s.mu.Unlock()
		return
	}
	if err != nil {
		slog.Warn("built-in fixture browser failed", "bot", botID, "error", err)
		_ = s.change(r, "failed", "无法打开内置测试页，请检查浏览器路径及沙箱支持")
		s.mu.Unlock()
		return
	}
	if r.opt.FixtureModel != nil {
		_ = s.record(r, "model_mode", "真实模型通过 Eino 驱动内置测试页")
	}
	s.mu.Unlock()
	for {
		s.mu.Lock()
		if r.ctx.Err() != nil {
			s.interruptOnExit(r)
			s.mu.Unlock()
			return
		}
		gen := r.gen
		if r.t.State != "running" {
			s.mu.Unlock()
			select {
			case <-p.Done():
				s.interrupt(r)
				return
			case <-r.ctx.Done():
			case <-r.wake:
			}
			continue
		}
		budget := 10 * time.Second
		if r.opt.FixtureModel != nil {
			budget = 180 * time.Second
		}
		tick, cancel := context.WithTimeout(r.ctx, budget)
		r.stepCancel = cancel
		bot, goal := r.t.BotID, r.t.Goal
		s.mu.Unlock()
		invoke := func(ctx context.Context, name string) (browser.State, error) { return s.auto(ctx, r, gen, name) }
		var result string
		if r.opt.FixtureModel != nil {
			result, err = agent.RunLiveFixture(tick, r.opt.FixtureModel, bot, r.opt.Target, invoke)
		} else {
			result, err = agent.Tick(tick, bot, goal, r.opt.Target, invoke)
		}
		cancel()
		s.mu.Lock()
		r.stepCancel = nil
		if r.ctx.Err() != nil {
			s.interruptOnExit(r)
			s.mu.Unlock()
			return
		}
		if r.gen != gen || r.t.State != "running" {
			s.mu.Unlock()
			continue
		}
		if err != nil {
			message := "自动动作失败或结果未确认，未重放；请查看最近事件"
			if r.opt.FixtureModel != nil {
				message = "模型调用或浏览器动作未能完成内置测试，未重放"
			}
			_ = s.change(r, "interrupted", message)
			s.mu.Unlock()
			return
		}
		switch result {
		case "wait":
			_ = s.change(r, "waiting_user", "模拟页面需要设备确认；接管后输入「确认」并回车")
		case "done":
			_ = s.change(r, "succeeded", fmt.Sprintf("隔离标记 %s；自动进度 %d；人工确认 %d 次", r.last.Account, r.last.Count, r.last.Confirmations))
			s.mu.Unlock()
			return
		}
		s.mu.Unlock()
		select {
		case <-p.Done():
			s.interrupt(r)
			return
		case <-r.ctx.Done():
		case <-time.After(r.opt.Interval):
		}
	}
}

func (s *Service) interruptOnExit(r *run) {
	if r.t.State != "cancelled" && r.t.State != "interrupted" {
		message := "服务停止；浏览器现场无法恢复，未重放"
		if r.t.Kind == store.KindChat || r.t.Kind == store.KindPatch {
			message = "服务停止；未完成的模型回复未自动重试"
		}
		_ = s.change(r, "interrupted", message)
	}
}

func (s *Service) interrupt(r *run) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.t.State != "cancelled" {
		_ = s.change(r, "interrupted", "浏览器现场丢失；最后动作可能未确认，未重放")
	}
}

func (s *Service) auto(ctx context.Context, r *run, gen uint64, name string) (browser.State, error) {
	if name != "inspect_page" && name != "advance_fixture" {
		return browser.State{}, errors.New("未知测试页工具")
	}
	r.gate.Lock()
	defer r.gate.Unlock()
	s.mu.Lock()
	if r.gen != gen || r.t.State != "running" || ctx.Err() != nil {
		s.mu.Unlock()
		return browser.State{}, errFenced
	}
	if name == "advance_fixture" {
		if err := s.record(r, "action_started", "已登记自动点击测试按钮；等待结果"); err != nil {
			s.mu.Unlock()
			return browser.State{}, err
		}
	}
	s.mu.Unlock()
	if name == "inspect_page" {
		state, err := r.page.Inspect(ctx)
		s.mu.Lock()
		if err == nil {
			r.last = state
		}
		s.mu.Unlock()
		return state, err
	}
	state, err := r.page.Advance(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		_ = s.record(r, "action_uncertain", "自动点击结果未确认；不会重发")
		return state, err
	}
	r.last = state
	return state, s.record(r, "progress", fmt.Sprintf("%s 自动进度 %d", state.Account, state.Count))
}

func (s *Service) Cancel(id string, version int) (store.Task, error) {
	s.mu.Lock()
	r := s.active[id]
	if r == nil {
		defer s.mu.Unlock()
		t, err := s.db.Task(id)
		if err != nil {
			return t, err
		}
		if t.State != "queued" && t.State != "interrupted" {
			return t, store.ErrConflict
		}
		return s.db.Transition(id, version, "cancelled", "任务已取消")
	}
	if r.t.Version != version || (r.t.State != "running" && r.t.State != "waiting_user" && r.t.State != "manual" && r.t.State != "pausing") {
		t := r.t
		s.mu.Unlock()
		return t, store.ErrConflict
	}
	if err := s.change(r, "cancelled", "任务已取消；已完成的动作不会撤回"); err != nil {
		t := r.t
		s.mu.Unlock()
		return t, err
	}
	r.gen++
	r.cancel()
	if s.lease != nil && s.lease.r == r {
		s.revoke()
	}
	t := r.t
	s.mu.Unlock()
	return t, nil
}

func (s *Service) Takeover(id string, version int, owner string) (store.Task, string, error) {
	return s.TakeoverBot("", id, version, owner)
}

func (s *Service) TakeoverBot(bot, id string, version int, owner string) (store.Task, string, error) {
	s.mu.Lock()
	r := s.active[id]
	if r == nil || (bot != "" && r.t.BotID != bot) || len(livePages(r)) == 0 || r.t.Version != version || s.closing {
		s.mu.Unlock()
		return store.Task{}, "", store.ErrConflict
	}
	if r.login != nil && (r.login.owner != "" && r.login.owner != owner || !time.Now().Before(r.login.expires)) {
		s.mu.Unlock()
		return store.Task{}, "", ErrControl
	}
	var loginDeadline time.Time
	if r.login != nil {
		var err error
		loginDeadline, err = s.db.SessionDeadline(owner)
		if err != nil {
			s.mu.Unlock()
			return store.Task{}, "", ErrControl
		}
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
		p, _ := findPage(pages, focusPage(r, pages))
		r.focus, r.page = p.ID, p.page
	}
	if r.t.State != "manual" {
		message := "人工接管中；断线不会自动恢复执行"
		if r.t.Kind == store.KindDesktop {
			message = "隔离编辑器由你控制；交还后读取文本并保存产物"
		} else if r.login != nil || r.t.Kind == store.KindProfile {
			message = "人工登录会话；模型不读取画面或输入，断线保持暂停"
		} else if r.workspaceWeb {
			message = "Bot 已暂停；你正在操作同一浏览器页面，交还后继续"
		} else if r.t.Kind == store.KindLesson {
			message = "人工示教；需明确开启记录，断线丢弃未保存步骤"
		} else if r.t.Kind == store.KindChatBrowse || r.assistantWeb {
			message = "Bot 已暂停；你可在独立浏览器中操作，交还后 Bot 回到已核对的公开页面"
		}
		if err := s.change(r, "manual", message); err != nil {
			s.revoke()
			return r.t, "", err
		}
	}
	l.expires = time.Now().Add(l.r.opt.Grace)
	if r.login != nil {
		r.login.owner = owner
		if loginDeadline.Before(r.login.expires) {
			r.login.expires = loginDeadline
		}
	}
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
	s.lease.r.lesson = nil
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
	s.revokeLoginReads(owner)
}

func (s *Service) RevokeControl() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revoke()
	s.revokeLoginReads("")
}

func (s *Service) revokeLoginReads(owner string) {
	for _, r := range s.active {
		if r.login != nil && r.login.owner != "" && (owner == "" || r.login.owner == owner) {
			switch r.t.State {
			case "waiting_user", "manual", "pausing", "running":
				_ = s.change(r, "interrupted", "管理员会话已退出或撤销；已停止本次授权读取")
			}
			r.cancel()
		}
	}
}

func (s *Service) Connect(ctx context.Context, id, owner, token string) (*Control, error) {
	return s.ConnectBot(ctx, "", id, owner, token)
}

func (s *Service) ConnectBot(ctx context.Context, bot, id, owner, token string) (*Control, error) {
	return s.connect(ctx, bot, id, "", owner, token)
}

func (s *Service) ConnectSavedWorkspace(ctx context.Context, bot, revision, owner, token string) (*Control, error) {
	if bot == "" || len(revision) != 48 {
		return nil, ErrControl
	}
	return s.connect(ctx, bot, "", revision, owner, token)
}

func (s *Service) connect(ctx context.Context, bot, id, revision, owner, token string) (*Control, error) {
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
	control := &Control{l: l, ctx: c, cancel: cancel}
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
		return nil, errors.New("无法开启接管画面；可以重连或取消任务")
	}
	return control, nil
}

// Called with the task gate held. Public originals remain attached to the
// agent. The control socket only sees the separate human tab for this page ID.
func (s *Service) startControlCapture(c *Control, p controlPage) error {
	s.mu.Lock()
	valid := s.validControl(c)
	s.mu.Unlock()
	if !valid {
		return ErrControl
	}
	if !p.InteractiveWeb || c.l.r.workspaceWeb {
		return c.startCapture(p)
	}
	l := c.l
	if l.manual == nil {
		b, err := s.browser.NewManualBrowser(c.ctx)
		if err != nil {
			return err
		}
		s.mu.Lock()
		if !s.validControl(c) || s.closing {
			s.mu.Unlock()
			b.Close()
			return ErrControl
		}
		l.manual = b
		s.wg.Add(1)
		s.mu.Unlock()
		go func() {
			defer s.wg.Done()
			<-l.ctx.Done()
			l.r.gate.Lock()
			defer l.r.gate.Unlock()
			l.closeManual()
		}()
	}
	p.page, p.public = nil, nil
	page, err := l.manual.Tab(c.ctx, p.ID, p.URL)
	if err != nil {
		return err
	}
	p.page, p.ReadOnly, p.PublicFrame = page, false, false
	return c.startCapture(p)
}

// RefreshControlTabs discovers popups while the human owns the workspace. It
// only updates the list: focus/capture change exclusively via SelectControlPage.
func (s *Service) RefreshControlTabs(c *Control) ([]WorkspacePage, error) {
	r := c.l.r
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
	_ = s.checkpointWorkspace(c.ctx, r.t.BotID, session)
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.validControl(c) {
		return nil, ErrControl
	}
	updateWorkspaceTabsLocked(r, session, tabs, false)
	pages := make([]WorkspacePage, 0, len(r.pages))
	for _, p := range livePages(r) {
		pages = append(pages, p.WorkspacePage)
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
	if !ok || r.lesson != nil {
		s.mu.Unlock()
		return errors.New("此页面不属于当前可控工作区，或正在示教")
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
	if r.savedRevision != "" && r.savedRevision != liveWorkspaceRevision {
		if err := s.db.SelectBrowserPage(r.t.BotID, r.savedRevision, p.ID); err != nil {
			s.revoke()
			return ErrControl
		}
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
	if !r.workspaceWeb || r.workspaceSession == nil || r.lesson != nil {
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
	return s.lease == c.l && c.l.conn == c && c.l.gen == r.gen && c.ctx.Err() == nil && r.ctx.Err() == nil && r.t.State == "manual" && (r.login == nil || time.Now().Before(r.login.expires))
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
		r.lesson = nil
		c.l.conn = nil
		c.l.ready = false
		c.l.expires = time.Now().Add(c.l.r.opt.Grace)
		s.expire(c.l)
		_ = s.record(r, "control_disconnected", "接管画面已断开；Bot 保持暂停")
	}
}

func (s *Service) ControlFrameDelivered(c *Control) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c.l.r.login != nil && s.validControl(c) {
		c.l.ready = true
	}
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
	readOnly := c.workspace.ReadOnly
	if r.lesson != nil && in.Kind != "cancel" {
		s.mu.Unlock()
		return errors.New("示教中只能使用核对后的导航或滚动按钮")
	}
	s.mu.Unlock()
	if c.editor != nil {
		return c.editor.Apply(c.ctx, c.desktopCast, in)
	}
	if c.InteractiveWeb() {
		switch in.Kind {
		case "navigate":
			if r.workspaceWeb {
				return c.page.WorkspaceNavigate(c.ctx, in.Text)
			}
			return c.page.ManualNavigate(c.ctx, in.Text)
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
	if readOnly && in.Kind != "scroll" && in.Kind != "cancel" {
		return errors.New("公开网站的人工画面只允许滚动")
	}
	return c.page.Apply(c.ctx, c.cast, in, &c.pt)
}

func (s *Service) Release(id string, version int, owner string) (store.Task, error) {
	return s.ReleaseBot("", id, version, owner)
}

func (s *Service) ReleaseBot(bot, id string, version int, owner string) (store.Task, error) {
	return s.releaseBot(bot, id, version, owner, false)
}

func (s *Service) AuthorizeLoginRead(bot, id string, version int, owner string) (store.Task, error) {
	return s.releaseBot(bot, id, version, owner, true)
}

func (s *Service) releaseBot(bot, id string, version int, owner string, authorize bool) (store.Task, error) {
	s.mu.Lock()
	r := s.active[id]
	if r == nil || (bot != "" && r.t.BotID != bot) || r.t.State != "manual" || r.t.Version != version {
		s.mu.Unlock()
		return store.Task{}, store.ErrConflict
	}
	if s.lease != nil && s.lease.r == r && s.lease.owner != owner {
		s.mu.Unlock()
		return store.Task{}, ErrControl
	}
	login := r.login
	if authorize != (login != nil) || (authorize && (bot == "" || time.Now().After(login.expires) || s.lease == nil || s.lease.r != r || s.lease.conn == nil || !s.lease.ready || !s.validControl(s.lease.conn))) {
		s.mu.Unlock()
		return store.Task{}, ErrControl
	}
	var deadline time.Time
	if authorize {
		sessionDeadline, err := s.db.SessionDeadline(owner)
		if err != nil {
			s.mu.Unlock()
			return store.Task{}, ErrControl
		}
		deadline = login.expires
		if sessionDeadline.Before(deadline) {
			deadline = sessionDeadline
		}
	}
	var c *Control
	var l *lease
	if s.lease != nil && s.lease.r == r {
		l = s.lease
		c = l.conn
		s.revoke()
	}
	message := "控制权已撤销，正在重新观察页面"
	if r.t.Kind == store.KindDesktop {
		message = "控制权已撤销，正在读取隔离编辑器"
	} else if r.t.Kind == store.KindProfile {
		message = "控制权已撤销，正在关闭浏览器并保存资料"
	} else if login != nil {
		message = "人工已授权本任务，仅检查指定的只读页面"
	}
	if err := s.change(r, "pausing", message); err != nil {
		t := r.t
		s.mu.Unlock()
		return t, err
	}
	r.gen++
	if login != nil {
		login.grant, login.end = context.WithDeadline(r.ctx, deadline)
	}
	s.mu.Unlock()
	r.gate.Lock()
	defer r.gate.Unlock()
	if c != nil {
		c.stopCapture()
	}
	if l != nil {
		l.closeManual()
	}
	if login != nil {
		return s.finishTaskLogin(r, login)
	}
	if r.editor != nil {
		return s.finishDesktop(r)
	}
	if r.profile != nil {
		closed := r.profile.Finish()
		s.mu.Lock()
		defer s.mu.Unlock()
		if r.t.State != "pausing" || r.ctx.Err() != nil {
			return r.t, store.ErrConflict
		}
		if closed != nil {
			err := s.change(r, "interrupted", "浏览器未正常关闭，无法确认资料已保存；未自动复试")
			r.cancel()
			return r.t, err
		}
		err := s.change(r, "succeeded", "已关闭浏览器并保留本 Bot 的资料；是否登录请在站点核对")
		if err != nil {
			r.cancel()
		}
		return r.t, err
	}
	s.mu.Lock()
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
	if r.assistantWeb {
		selected, ok := findPage(livePages(r), r.focus)
		s.mu.Unlock()
		var view browser.PublicView
		var err error
		if ok {
			view, err = selected.public.Inspect(r.ctx)
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if r.t.State != "pausing" || r.ctx.Err() != nil {
			return r.t, store.ErrConflict
		}
		if !ok || err != nil || view.URL != selected.URL {
			err = s.change(r, "interrupted", "交还后无法重新核对所选公开页面，未恢复执行")
			r.cancel()
			return r.t, err
		}
		err = s.change(r, "running", "人工已交还；已重新核对所选公开页面 · "+view.URL)
		return r.t, err
	}
	if r.t.Kind == store.KindLesson {
		defer s.mu.Unlock()
		if r.t.State != "pausing" || r.ctx.Err() != nil {
			return r.t, store.ErrConflict
		}
		steps, err := s.db.Lesson(r.t.ID)
		if err != nil {
			r.cancel()
			return r.t, err
		}
		if len(steps) == 0 {
			err = s.change(r, "cancelled", "示教已结束，没有保存步骤")
		} else {
			err = s.change(r, "succeeded", "示教已保存，可单独试跑或安排每日复跑")
		}
		return r.t, err
	}
	if r.t.Kind == store.KindChatBrowse {
		address, tab := r.webURL, r.webPage
		s.mu.Unlock()
		var verified bool
		if tab != nil {
			view, err := tab.Inspect(r.ctx)
			verified = err == nil && view.URL == address
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if r.t.State != "pausing" || r.ctx.Err() != nil {
			return r.t, store.ErrConflict
		}
		if tab != nil && !verified {
			err := s.change(r, "interrupted", "交还后无法重新核对原公开页面，未恢复执行")
			r.cancel()
			return r.t, err
		}
		err := s.change(r, "running", "人工已交还；Bot 回到原匿名页面")
		return r.t, err
	}
	s.mu.Unlock()
	state, err := r.page.Inspect(r.ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	if r.t.State != "pausing" || r.ctx.Err() != nil {
		return r.t, store.ErrConflict
	}
	if err != nil {
		_ = s.change(r, "interrupted", "交还后无法观察页面；未恢复执行")
		r.cancel()
		return r.t, err
	}
	r.last = state
	returnResult := s.change(r, "running", fmt.Sprintf("人工已交还；重新观察到进度 %d，确认 %d 次", state.Count, state.Confirmations))
	return r.t, returnResult
}
