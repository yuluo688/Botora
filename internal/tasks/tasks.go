// Package tasks owns queue workers and serializes browser actions against manual control.
package tasks

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"math"
	"sync"
	"sync/atomic"
	"time"

	"botora/internal/appsettings"
	"botora/internal/browser"
	"botora/internal/bus"
	"botora/internal/evolution"
	"botora/internal/extensions"
	"botora/internal/hooks"
	"botora/internal/host"
	"botora/internal/i18n"
	"botora/internal/limits"
	"botora/internal/mcp"
	"botora/internal/memory"
	"botora/internal/rules"
	"botora/internal/skill"
	"botora/internal/store"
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
	ProviderID     string `json:"model_provider_id"`
	ProviderName   string `json:"provider_name,omitempty"`
	ModelID        string `json:"model_id"`
	DisplayName    string `json:"display_name,omitempty"`
	AuthType       string `json:"auth_type,omitempty"`
	OAuthAccountID string `json:"oauth_account_id,omitempty"`
}

type Options struct {
	Interval                time.Duration
	Grace                   time.Duration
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
	WorkspaceProfiles       *browser.Profiles
	Vault                   *appsettings.Vault
	WebsiteVault            *appsettings.WebsiteVault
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
	modelGate       *modelGate
	liveRevision    atomic.Uint64
	liveSignal      chan struct{}
	bg              *host.BgManager
	resumedInputs   map[string]resumedInput
	wakeDispatch    chan struct{}
	wakeReclaim     chan struct{}
	eventBus        *bus.Bus
	hookReg         *hooks.Registry
	ruleEngine      *rules.Engine
	extReg          *extensions.Registry
	memStore        *memory.Store
	memExt          *memory.Extractor
	evoEng          *evolution.Engine
	evoVerify       *evolution.Verifier
	traceMu         sync.Mutex
	taskToolTrace   map[string][]string
	taskSkillUsed   map[string]string
	evolvingBots    map[string]bool
	taskLocales     map[string]i18n.Locale
	directPending   map[string]int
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
	locale                  atomic.Pointer[i18n.Locale]
	cancel                  context.CancelFunc
	page                    *browser.Page
	gate                    sync.Mutex
	gen                     uint64
	wake                    chan struct{}
	stepCancel              context.CancelFunc
	live                    *liveChatTurn
	assistantWeb            bool                    // read-only tool browser owned by the live assistant loop
	workspaceWeb            bool                    // shared live page, fenced during human control
	workspaceHandbacks      int                     // successful handbacks, protected by Service.mu
	workspaceSession        *browser.ProfileSession // shared tabs, only changed under the action gate
	pages                   []controlPage           // verified assistant pages, protected by Service.mu
	focus                   string                  // selected workspace page, protected by Service.mu
	savedRevision           string                  // nonempty only for an idle workspace; no task row
	pendingInputResult      string                  // in-memory user-input submission delivered only to active run
	pendingInputCredentials map[string]string       // scoped to the task; never persisted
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
		taskLocales:     make(map[string]i18n.Locale),
	}
	if opt.Resources != nil {
		res := opt.Resources
		s.modelGate = &modelGate{
			limitFn: func() int {
				res.mu.Lock()
				defer res.mu.Unlock()
				return res.modelLimitLocked()
			},
		}
	}
	s.opt.Store(s.prepare(opt))
	s.initCoreSubsystems()
	s.wg.Add(2)
	go s.dispatch()
	go s.schedule()
	if s.resources != nil {
		s.wakeReclaim = make(chan struct{}, 1)
		s.wg.Add(2)
		go s.monitorResources()
		go s.reclaimBrowserResources()
	}
	return s
}

// Limits returns the active centralized capacity limits.
func (s *Service) Limits() limits.Limits {
	if s != nil && s.db != nil {
		return s.db.Limits()
	}
	return limits.Default()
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
	if opt.ProductionModel != nil {
		opt.ProductionModel = countedModel{opt.ProductionModel, &s.modelActive, s.modelGate}
	}
	if len(opt.Models) > 0 {
		wrapped := make(map[string]model.ToolCallingChatModel, len(opt.Models))
		for k, m := range opt.Models {
			if m != nil {
				wrapped[k] = countedModel{m, &s.modelActive, s.modelGate}
			}
		}
		opt.Models = wrapped
	}
	return &opt
}

// ApplySettings serializes persistence and swapping against active queue claims.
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
func (s *Service) decBrowser() {
	s.browserActive.Add(-1)
	if s.resources != nil {
		s.resources.NotifyChanged()
	}
}

func (s *Service) triggerDispatch() {
	if s.wakeDispatch == nil {
		return
	}
	select {
	case s.wakeDispatch <- struct{}{}:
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
		seq := s.idleSeq
		s.idleTimers[bot] = time.AfterFunc(ttl, func() { s.evictIdleWorkspace(bot, seq) })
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

func (s *Service) evictIdleWorkspace(bot string, seq int64) {
	s.mu.Lock()
	if s.closing || s.idleOrder[bot] != seq {
		s.mu.Unlock()
		return
	}
	session := s.takeIdleWorkspaceLocked(bot)
	doneCh := s.beginClosingBrowserLocked(bot)
	s.wg.Add(1)
	s.mu.Unlock()
	s.finishIdleSession(bot, session, doneCh)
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
	return s != nil && s.WorkspaceBrowsingEnabled()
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
	busy := make([]string, 0, len(s.active)+len(s.directPending)+1)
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
	for botID, count := range s.directPending {
		if count > 0 {
			busy = append(busy, botID)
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
	s.launchClaimedRunLocked("", t)
	s.mu.Unlock()
	return true
}

// Caller holds s.mu.
func (s *Service) launchClaimedRunLocked(loc i18n.Locale, t store.Task) {
	if loc != "" {
		if s.taskLocales == nil {
			s.taskLocales = make(map[string]i18n.Locale)
		}
		s.taskLocales[t.ID] = loc
	}
	r := s.registerRun(t, s.opt.Load(), false)
	r.resumedInput = s.resumedInputs[t.ID]
	delete(s.resumedInputs, t.ID)
	go func() {
		defer s.wg.Done()
		s.play(r, t)
	}()
}

// SetTaskLocale associates a user request locale with a queued or active task.
func (s *Service) SetTaskLocale(taskID string, loc i18n.Locale) {
	if s == nil || taskID == "" || loc == "" {
		return
	}
	s.mu.Lock()
	if s.taskLocales == nil {
		s.taskLocales = make(map[string]i18n.Locale)
	}
	if r := s.active[taskID]; r != nil {
		r.locale.Store(new(loc))
	} else {
		if len(s.taskLocales) > 1024 {
			clear(s.taskLocales)
		}
		s.taskLocales[taskID] = loc
	}
	s.mu.Unlock()
}

// localizedContext snapshots the current locale without replacing the task's cancellation context.
func (r *run) localizedContext() context.Context {
	if loc := r.locale.Load(); loc != nil {
		return i18n.WithLocale(r.ctx, *loc)
	}
	return r.ctx
}

// Called under s.mu for both queued work and read-only interjections.
func (s *Service) registerRun(t store.Task, opt *Options, interjection bool) *run {
	internalTask := false
	if !interjection && t.Kind == store.KindChat {
		internalTask, _ = s.db.IsInternalTask(t.ID)
	}
	ctx, cancel := context.WithCancel(s.ctx)
	loc := s.taskLocales[t.ID]
	delete(s.taskLocales, t.ID)
	if loc == "" {
		loc = i18n.DefaultLocale()
	}
	ctx = i18n.WithLocale(ctx, loc)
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
		s.releaseRun(r)
	}()
	switch task.Kind {
	case store.KindChat:
		s.chat(r, task)
	case store.KindChatBrowse:
		if task.IsChatOpen() {
			s.openDirectBrowse(r, task)
		} else {
			s.chat(r, task)
		}
	default:
		s.mu.Lock()
		if r.ctx.Err() != nil {
			s.interruptOnExit(r)
		} else {
			_ = s.change(r, "failed", "不支持的任务类型")
		}
		s.mu.Unlock()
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
		if r.t.Kind == store.KindChat {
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

// Caller holds s.mu.
func (s *Service) forceCancelRunLocked(r *run, message string) <-chan struct{} {
	if r == nil {
		return nil
	}
	r.pendingHostApproval = nil
	if s.lease != nil && s.lease.r == r {
		s.revoke()
	}
	if r.t.State == "running" || r.t.State == "waiting_user" || r.t.State == "manual" || r.t.State == "pausing" {
		_ = s.change(r, "cancelled", message)
	}
	r.gen++
	r.cancel()
	return r.closed
}

func (s *Service) forceCancelByID(id, message string) <-chan struct{} {
	s.mu.Lock()
	if r := s.active[id]; r != nil {
		closed := s.forceCancelRunLocked(r, message)
		s.mu.Unlock()
		return closed
	}
	s.mu.Unlock()
	if t, err := s.db.Task(id); err == nil {
		if t.State == "queued" || t.State == "waiting_user" || t.State == "manual" || t.State == "pausing" || t.State == "interrupted" {
			_, _ = s.db.Transition(id, t.Version, "cancelled", message)
			delete(s.resumedInputs, id)
			_ = s.db.AdvanceGroupRun(id, false)
		}
	}
	return nil
}

func (s *Service) StopGroupRun(groupID string) error {
	activeIDs, err := s.db.StopGroupRun(groupID)
	if err != nil {
		return err
	}
	for _, id := range activeIDs {
		_ = s.forceCancelByID(id, "任务已取消；已完成的动作不会撤回")
	}
	return nil
}
