// Package tasks owns queue workers and serializes browser actions against manual control.
package tasks

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"botora/internal/agent"
	"botora/internal/appsettings"
	"botora/internal/browser"
	"botora/internal/bus"
	"botora/internal/desktop"
	"botora/internal/evolution"
	"botora/internal/extensions"
	"botora/internal/hooks"
	"botora/internal/host"
	"botora/internal/mcp"
	"botora/internal/memory"
	"botora/internal/rules"
	"botora/internal/skill"
	"botora/internal/store"
	"botora/internal/xpost"
	"github.com/cloudwego/eino/components/model"
)

var ErrControl = errors.New("当前没有可用的控制权")
var errFenced = errors.New("执行代次已撤销")

const (
	defaultWorkspaceIdleTTL = 30 * time.Minute
	defaultWorkspaceIdleMax = 1
)

type Busy struct{ BotID string }

func (b Busy) Error() string { return "接管名额已被 " + b.BotID + " 占用" }

// ModelChoice describes an available provider/model pair without secrets.
type ModelChoice struct {
	ProviderID   string `json:"model_provider_id"`
	ProviderName string `json:"provider_name,omitempty"`
	ModelID      string `json:"model_id"`
}

type Options struct {
	Interval                time.Duration
	Target                  int
	Grace                   time.Duration
	FixtureModel            model.ToolCallingChatModel
	ProductionModel         model.ToolCallingChatModel
	Models                  map[string]model.ToolCallingChatModel
	ModelCatalog            []ModelChoice
	DefaultProviderID       string
	DefaultModelID          string
	DefaultFallbackDisabled bool
	TokenUsageDisabled      bool
	MCPServers              []mcp.ServerConfig
	MCPCatalog              MCPCatalog
	Skills                  *skill.Store
	X                       XPublisher
	Profiles                *browser.Profiles
	LoginProfiles           *browser.Profiles
	WorkspaceProfiles       *browser.Profiles
	Vault                   *appsettings.Vault
	WebsiteVault            *appsettings.WebsiteVault
	LoginURL                string
	LoginReadURL            string
	LoginReadSelector       string
	LoginReadPath           string
	LoginReadJSON           string
	Workspace               string
	Desktop                 *desktop.Runner
	WorkspaceIdleTTL        time.Duration
	WorkspaceIdleMax        int
	Resources               *Resources
	AutoMemoryExtract       bool
	AutoEvolution           bool
}

type MCPCatalog interface {
	MCPServers() []mcp.ServerConfig
	InstallMCP(context.Context, store.Task, mcp.ServerConfig) error
}

func (o *Options) mcpServers() []mcp.ServerConfig {
	if o.MCPCatalog != nil {
		return o.MCPCatalog.MCPServers()
	}
	return o.MCPServers
}

func ModelKey(providerID, modelID string) string {
	return providerID + "\x00" + modelID
}

func (o *Options) ModelForBot(providerID, modelID string) model.ToolCallingChatModel {
	if o == nil {
		return nil
	}
	if providerID != "" && modelID != "" {
		if m, ok := o.Models[ModelKey(providerID, modelID)]; ok && m != nil {
			return m
		}
	}
	if o.DefaultFallbackDisabled {
		return nil
	}
	return o.ProductionModel
}

type XPublisher interface {
	Account() string
	Publish(context.Context, string) xpost.Result
	Verify(context.Context, string, string, int64) bool
}

type Service struct {
	ctx             context.Context
	cancel          context.CancelFunc
	db              *store.Store
	browser         *browser.Manager
	resources       *Resources
	opt             atomic.Pointer[Options]
	mu              sync.Mutex
	screenMu        sync.Mutex
	tokenUsageMu    sync.RWMutex
	active          map[string]*run
	idleBrowsers    map[string]*browser.ProfileSession // one retained workspace per Bot
	idleTimers      map[string]*time.Timer
	idleOrder       map[string]int64
	idleSeq         int64
	closingBrowsers map[string]chan struct{}
	idleControl     *run // a browser being restored or controlled outside the worker pool
	lease           *lease
	wg              sync.WaitGroup
	closing         bool
	browserActive   atomic.Int64
	modelActive     atomic.Int64
	liveRevision    atomic.Uint64
	liveSignal      chan struct{}
	desktopActive   atomic.Int64
	bg              *host.BgManager
	resumedInputs   map[string]resumedInput
	wakeDispatch    chan struct{}
	wakePublish     chan struct{}
	wakeReclaim     chan struct{}
	eventBus        *bus.Bus
	hookReg         *hooks.Registry
	ruleEngine      *rules.Engine
	extReg          *extensions.Registry
	memStore        *memory.Store
	memExt          *memory.Extractor
	evoEng          *evolution.Engine
	evoVerify       *evolution.Verifier
	playbooks       *browser.PlaybookStore
	traceMu         sync.Mutex
	taskToolTrace   map[string][]string
	taskSkillUsed   map[string]string
}

type hostApproval struct {
	PromptID string
	Key      string
	Category string
	Summary  string
	NonHost  bool
}

type run struct {
	t                       store.Task
	rootTaskID              string
	internalTask            bool
	tokenTaskID             atomic.Value
	interjection            bool
	opt                     *Options // immutable settings as of queue claim
	ctx                     context.Context
	cancel                  context.CancelFunc
	page                    *browser.Page
	gate                    sync.Mutex
	gen                     uint64
	wake                    chan struct{}
	stepCancel              context.CancelFunc
	live                    *liveChatTurn
	last                    browser.State
	public                  lessonPage
	webURL                  string // last verified anonymous URL for legacy chat browsing
	webPage                 *browser.PublicPage
	assistantWeb            bool                    // read-only tool browser owned by the live assistant loop
	workspaceWeb            bool                    // shared live page, fenced during human control
	workspaceHandbacks      int                     // successful handbacks, protected by Service.mu
	workspaceSession        *browser.ProfileSession // shared tabs, only changed under the action gate
	pages                   []controlPage           // verified assistant pages, protected by Service.mu
	focus                   string                  // selected workspace page, protected by Service.mu
	lesson                  *lessonRecording
	editor                  *desktop.Session
	profile                 *browser.ProfileSession
	login                   *taskLogin        // temporary login for just this claimed run
	savedRevision           string            // nonempty only for an idle workspace; no task row
	pendingInputResult      string            // in-memory user-input submission delivered only to active run
	pendingInputCredentials map[string]string // scoped to the task; never persisted
	pendingSteerNote        string
	pendingHostApproval     *hostApproval
	checkpointSaved         bool
	browserCheckpoint       bool
	resumedInput            resumedInput
	resumedApproval         *store.AssistantCheckpoint
	approvedHostKeys        map[string]bool
	approvedHostCategories  map[string]bool
	deniedActionKeys        map[string]bool
	hostScreenActive        bool
	hostResumeHandback      bool
	waitingDelegation       int // protected by Service.mu
	closed                  chan struct{}
}

func New(ctx context.Context, db *store.Store, b *browser.Manager, opt Options) *Service {
	c, cancel := context.WithCancel(ctx)
	s := &Service{
		ctx:             c,
		cancel:          cancel,
		db:              db,
		browser:         b,
		resources:       opt.Resources,
		active:          make(map[string]*run),
		idleBrowsers:    make(map[string]*browser.ProfileSession),
		idleTimers:      make(map[string]*time.Timer),
		idleOrder:       make(map[string]int64),
		closingBrowsers: make(map[string]chan struct{}),
		bg:              host.NewBgManager(),
		wakeDispatch:    make(chan struct{}, 1),
		wakePublish:     make(chan struct{}, 1),
	}
	s.opt.Store(s.prepare(opt))
	s.initCoreSubsystems()
	s.wg.Add(3)
	go s.dispatch()
	go s.schedule()
	go s.publish()
	if s.resources != nil {
		s.wakeReclaim = make(chan struct{}, 1)
		s.wg.Add(2)
		go s.monitorResources()
		go s.reclaimBrowserResources()
	}
	return s
}

func (s *Service) prepare(opt Options) *Options {
	if opt.Interval <= 0 {
		opt.Interval = 1200 * time.Millisecond
	}
	if opt.WorkspaceIdleTTL == 0 {
		if prev := s.opt.Load(); prev != nil && prev.WorkspaceIdleTTL != 0 {
			opt.WorkspaceIdleTTL = prev.WorkspaceIdleTTL
		} else {
			opt.WorkspaceIdleTTL = defaultWorkspaceIdleTTL
		}
	}
	if opt.WorkspaceIdleMax == 0 {
		if prev := s.opt.Load(); prev != nil && prev.WorkspaceIdleMax != 0 {
			opt.WorkspaceIdleMax = prev.WorkspaceIdleMax
		} else if s.resources == nil {
			opt.WorkspaceIdleMax = defaultWorkspaceIdleMax
		}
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
	if prev := s.opt.Load(); prev != nil {
		if !opt.AutoMemoryExtract {
			opt.AutoMemoryExtract = prev.AutoMemoryExtract
		}
		if !opt.AutoEvolution {
			opt.AutoEvolution = prev.AutoEvolution
		}
	}
	if opt.FixtureModel != nil {
		opt.FixtureModel = countedModel{opt.FixtureModel, &s.modelActive}
	}
	if opt.ProductionModel != nil {
		opt.ProductionModel = countedModel{opt.ProductionModel, &s.modelActive}
	}
	if len(opt.Models) > 0 {
		wrapped := make(map[string]model.ToolCallingChatModel, len(opt.Models))
		for k, m := range opt.Models {
			if m != nil {
				wrapped[k] = countedModel{m, &s.modelActive}
			}
		}
		opt.Models = wrapped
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
	next := s.prepare(opt)
	// Drain usage writes before publishing settings that disable collection.
	s.tokenUsageMu.Lock()
	s.opt.Store(next)
	s.tokenUsageMu.Unlock()
	s.triggerPublish()
	return nil
}

func (s *Service) Close() {
	s.mu.Lock()
	s.closing = true
	for _, timer := range s.idleTimers {
		timer.Stop()
	}
	s.idleTimers = nil
	retained := s.idleBrowsers
	s.idleBrowsers = nil
	s.idleOrder = nil
	s.revoke()
	s.cancel()
	s.mu.Unlock()
	s.wg.Wait()
	if s.bg != nil {
		s.bg.CloseAll()
	}
	for _, session := range retained {
		session.Close()
		s.decBrowser()
	}
}

func (s *Service) incBrowser() { s.browserActive.Add(1) }
func (s *Service) decBrowser() { s.browserActive.Add(-1) }
func (s *Service) incDesktop() { s.desktopActive.Add(1) }
func (s *Service) decDesktop() { s.desktopActive.Add(-1) }

func (s *Service) triggerDispatch() {
	if s.wakeDispatch == nil {
		return
	}
	select {
	case s.wakeDispatch <- struct{}{}:
	default:
	}
}

func (s *Service) triggerPublish() {
	if s.wakePublish == nil {
		return
	}
	select {
	case s.wakePublish <- struct{}{}:
	default:
	}
}

func (s *Service) workspaceIdleTTL() time.Duration {
	opt := s.opt.Load()
	if opt == nil || opt.WorkspaceIdleTTL == 0 {
		return defaultWorkspaceIdleTTL
	}
	if opt.WorkspaceIdleTTL < 0 {
		return 0
	}
	return opt.WorkspaceIdleTTL
}

func (s *Service) workspaceIdleMax() int {
	opt := s.opt.Load()
	if opt == nil || opt.WorkspaceIdleMax == 0 {
		if s.resources != nil {
			return math.MaxInt
		}
		return defaultWorkspaceIdleMax
	}
	if opt.WorkspaceIdleMax < 0 {
		return 0
	}
	return opt.WorkspaceIdleMax
}

// retainIdleWorkspaceLocked saves a live workspace session and arms its idle eviction timer.
// Callers must hold s.mu.
func (s *Service) retainIdleWorkspaceLocked(bot string, session *browser.ProfileSession) {
	if s.idleBrowsers == nil {
		s.idleBrowsers = make(map[string]*browser.ProfileSession)
	}
	if s.idleTimers == nil {
		s.idleTimers = make(map[string]*time.Timer)
	}
	if s.idleOrder == nil {
		s.idleOrder = make(map[string]int64)
	}
	if prev := s.idleTimers[bot]; prev != nil {
		prev.Stop()
		delete(s.idleTimers, bot)
	}
	s.idleSeq++
	s.idleOrder[bot] = s.idleSeq
	s.idleBrowsers[bot] = session
	if ttl := s.workspaceIdleTTL(); ttl > 0 && !s.closing {
		var timer *time.Timer
		timer = time.AfterFunc(ttl, func() { s.evictIdleWorkspace(bot, session, timer) })
		s.idleTimers[bot] = timer
	}
}

// takeIdleWorkspaceLocked removes any retained workspace for bot and cancels its idle timer.
// Callers must hold s.mu.
func (s *Service) takeIdleWorkspaceLocked(bot string) *browser.ProfileSession {
	if t := s.idleTimers[bot]; t != nil {
		t.Stop()
		delete(s.idleTimers, bot)
	}
	delete(s.idleOrder, bot)
	session := s.idleBrowsers[bot]
	delete(s.idleBrowsers, bot)
	return session
}

func (s *Service) popOldestIdleWorkspaceLocked(excludeBot string) (string, *browser.ProfileSession) {
	var bestBot string
	var bestSeq int64
	for bot := range s.idleBrowsers {
		if bot == excludeBot {
			continue
		}
		seq := s.idleOrder[bot]
		if bestBot == "" || seq < bestSeq || (seq == bestSeq && bot < bestBot) {
			bestBot, bestSeq = bot, seq
		}
	}
	if bestBot == "" {
		return "", nil
	}
	return bestBot, s.takeIdleWorkspaceLocked(bestBot)
}

func (s *Service) beginClosingBrowserLocked(bot string) chan struct{} {
	if s.closingBrowsers == nil {
		s.closingBrowsers = make(map[string]chan struct{})
	}
	ch := make(chan struct{})
	s.closingBrowsers[bot] = ch
	return ch
}

func (s *Service) finishIdleSession(bot string, session *browser.ProfileSession, doneCh chan struct{}) {
	defer s.wg.Done()
	defer func() {
		if doneCh != nil {
			s.mu.Lock()
			if s.closingBrowsers[bot] == doneCh {
				delete(s.closingBrowsers, bot)
			}
			s.mu.Unlock()
			close(doneCh)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	_ = s.checkpointWorkspace(ctx, bot, session)
	cancel()
	session.Close()
	s.decBrowser()
}

func (s *Service) waitClosingBrowser(ctx context.Context, bot string) {
	for {
		s.mu.Lock()
		ch := s.closingBrowsers[bot]
		s.mu.Unlock()
		if ch == nil {
			return
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return
		}
	}
}

func (s *Service) reclaimIdleWorkspaces(excludeBot string, keepMax int) {
	for {
		s.mu.Lock()
		if s.closing {
			s.mu.Unlock()
			return
		}
		idleCount := len(s.idleBrowsers)
		if excludeBot != "" && s.idleBrowsers[excludeBot] != nil {
			idleCount--
		}
		if idleCount <= keepMax {
			s.mu.Unlock()
			return
		}
		victimBot, victim := s.popOldestIdleWorkspaceLocked(excludeBot)
		if victim == nil {
			s.mu.Unlock()
			return
		}
		doneCh := s.beginClosingBrowserLocked(victimBot)
		s.wg.Add(1)
		s.mu.Unlock()
		s.finishIdleSession(victimBot, victim, doneCh)
	}
}

func (s *Service) evictIdleWorkspace(bot string, expected *browser.ProfileSession, expectedTimer *time.Timer) {
	s.mu.Lock()
	if s.closing || s.idleBrowsers[bot] != expected || (expectedTimer != nil && s.idleTimers[bot] != expectedTimer) {
		s.mu.Unlock()
		return
	}
	delete(s.idleBrowsers, bot)
	delete(s.idleTimers, bot)
	delete(s.idleOrder, bot)
	doneCh := s.beginClosingBrowserLocked(bot)
	s.wg.Add(1)
	s.mu.Unlock()
	s.finishIdleSession(bot, expected, doneCh)
}

func (s *Service) ChatEnabled() bool {
	if s == nil {
		return false
	}
	opt := s.opt.Load()
	return opt != nil && (opt.ProductionModel != nil || len(opt.Models) > 0)
}

func (s *Service) ChatEnabledForBot(botID string) bool {
	if s == nil {
		return false
	}
	opt := s.opt.Load()
	return s.modelForBotLocked(opt, botID) != nil
}

func (s *Service) modelForBotLocked(opt *Options, botID string) model.ToolCallingChatModel {
	if opt == nil {
		return nil
	}
	if s != nil && s.db != nil && botID != "" {
		if b, err := s.db.Bot(botID); err == nil {
			return opt.ModelForBot(b.ModelProviderID, b.ModelID)
		}
	}
	return opt.ModelForBot("", "")
}

func (s *Service) WorkspaceBrowsingEnabled() bool {
	if s == nil {
		return false
	}
	opt := s.opt.Load()
	return opt != nil && opt.WorkspaceProfiles != nil
}

func (s *Service) ChatOpenEnabled() bool {
	return s != nil && (s.WorkspaceBrowsingEnabled() || s.browser != nil)
}

func (s *Service) BrowserReady(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.active[id]
	return r != nil && (r.page != nil || r.hostScreenActive)
}

func (s *Service) dispatch() {
	defer s.wg.Done()
	for s.ctx.Err() == nil {
		waitDB := s.db.TaskSignal()
		if s.claimNextAvailable() {
			continue
		}
		select {
		case <-s.ctx.Done():
			return
		case <-waitDB:
		case <-s.wakeDispatch:
		}
	}
}

func (s *Service) claimNextAvailable() bool {
	s.mu.Lock()
	if s.closing || s.db.TaskAdmissionPaused() {
		s.mu.Unlock()
		return false
	}
	busy := make([]string, 0, len(s.active)+1)
	activeWorkers := 0
	for _, r := range s.active {
		busy = append(busy, r.t.BotID)
		switch r.t.State {
		case "waiting_user", "manual", "pausing":
		default:
			if r.waitingDelegation == 0 {
				activeWorkers++
			}
		}
	}
	if s.resources != nil && !s.resources.reserveTask(activeWorkers) {
		s.mu.Unlock()
		return false
	}
	if s.idleControl != nil {
		busy = append(busy, s.idleControl.t.BotID)
	}
	t, err := s.db.ClaimNext(s.ctx, busy)
	if s.resources != nil {
		s.resources.finishTaskClaim(err == nil)
	}
	if err != nil {
		s.mu.Unlock()
		if !errors.Is(err, sql.ErrNoRows) && s.ctx.Err() == nil {
			slog.Error("claim failed")
		}
		return false
	}
	r := s.registerRun(t, s.opt.Load(), false)
	r.resumedInput = s.resumedInputs[t.ID]
	delete(s.resumedInputs, t.ID)
	s.mu.Unlock()
	go func() {
		defer s.wg.Done()
		s.play(r, t)
	}()
	return true
}

// Called under s.mu for both queued work and read-only interjections.
func (s *Service) registerRun(t store.Task, opt *Options, interjection bool) *run {
	internalTask := false
	if !interjection && t.Kind == store.KindChat {
		internalTask, _ = s.db.IsInternalTask(t.ID)
	}
	ctx, cancel := context.WithCancel(s.ctx)
	r := &run{
		t:            t,
		rootTaskID:   t.ID,
		internalTask: internalTask,
		opt:          opt,
		interjection: interjection,
		cancel:       cancel,
		gen:          1,
		wake:         make(chan struct{}, 1),
		closed:       make(chan struct{}),
	}
	r.tokenTaskID.Store(t.ID)
	r.ctx = s.withDynamicTokenUsage(ctx, t.BotID, func() string {
		id, _ := r.tokenTaskID.Load().(string)
		if id != "" {
			return id
		}
		return t.ID
	})
	s.active[t.ID] = r
	s.wg.Add(1)
	return r
}

func (r *run) steerRootID() string {
	if r.rootTaskID != "" {
		return r.rootTaskID
	}
	return r.t.ID
}

// Caller holds s.mu.
func (s *Service) adoptSteerTaskLocked(r *run, t store.Task) {
	if r.rootTaskID == "" {
		r.rootTaskID = r.t.ID
	}
	delete(s.active, r.t.ID)
	s.active[t.ID] = r
	r.t = t
	r.checkpointSaved = false
	r.tokenTaskID.Store(t.ID)
	s.clearLiveLocked(r)
}

// Caller holds s.mu.
func (s *Service) cancelPendingSteersLocked(r *run, state, message string) {
	if r.interjection || r.internalTask {
		return
	}
	_ = s.db.CancelPendingSteers(r.t.BotID, r.steerRootID(), state, message)
}

func (s *Service) releaseRun(r *run) {
	s.mu.Lock()
	s.clearLiveLocked(r)
	delete(s.active, r.t.ID)
	close(r.closed)
	s.mu.Unlock()
	s.triggerDispatch()
}

func (s *Service) change(r *run, state, message string) error {
	t, err := s.db.Transition(r.t.ID, r.t.Version, state, message)
	if err != nil {
		return err
	}
	r.t = t
	if state != "running" {
		s.clearLiveLocked(r)
	}
	switch state {
	case "cancelled":
		s.cancelPendingSteersLocked(r, "cancelled", "所属任务已取消，未继续执行")
	case "failed", "interrupted":
		s.cancelPendingSteersLocked(r, "interrupted", "关联任务已中断，未继续执行")
	}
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
		s.releaseRun(r)
	}()
	workspaceHandlesBrowser := r.opt.WorkspaceProfiles != nil && (task.Kind == store.KindChatBrowse || task.Kind == store.KindLesson)
	if task.Kind != store.KindChat && task.Kind != store.KindPatch && task.Kind != store.KindDesktop && !workspaceHandlesBrowser {
		s.incBrowser()
		defer s.decBrowser()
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
	if (r.checkpointSaved && r.t.State == "waiting_user" && r.t.PendingInput != nil) ||
		(r.browserCheckpoint && (r.t.State == "waiting_user" || r.t.State == "manual" || r.t.State == "pausing")) {
		return
	}
	if r.t.CanResumeOnRestart() {
		updated, err := s.db.RequeueInterruptedTask(r.t.ID, r.t.Version)
		if err != nil {
			slog.Error("could not requeue interrupted task", "task", r.t.ID, "error", err)
			return // Leave the durable running row for startup recovery.
		}
		r.t = updated
		return
	}
	if r.t.State == "running" || r.t.State == "waiting_user" || r.t.State == "manual" || r.t.State == "pausing" {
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
		if t.State != "queued" && t.State != "interrupted" && (t.State != "waiting_user" || t.PendingInput == nil) {
			return t, store.ErrConflict
		}
		cancelled, err := s.db.Transition(id, version, "cancelled", "任务已取消")
		if err == nil {
			delete(s.resumedInputs, id)
			_ = s.db.AdvanceGroupRun(id, false)
		}
		return cancelled, err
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

func (s *Service) StopGroupRun(groupID string) error {
	activeIDs, err := s.db.StopGroupRun(groupID)
	if err != nil {
		return err
	}
	for _, id := range activeIDs {
		t, err := s.db.Task(id)
		if err == nil {
			_, _ = s.Cancel(id, t.Version)
		}
	}
	return nil
}
