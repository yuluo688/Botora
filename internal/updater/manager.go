package updater

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

type State string

const (
	StateIdle        State = "idle"
	StateChecking    State = "checking"
	StateAvailable   State = "available"
	StateDownloading State = "downloading"
	StateReady       State = "ready"
	StateWaitIdle    State = "waiting_idle"
	StateApplying    State = "applying"
	StateFailed      State = "failed"
)

const defaultCheckInterval = 6 * time.Hour

type Preferences struct {
	AutoCheck    bool   `json:"auto_check"`
	AutoDownload bool   `json:"auto_download"`
	Channel      string `json:"channel"`
	MirrorURL    string `json:"mirror_url"`
}

type Blockers struct {
	ActiveTasks     int  `json:"active_tasks"`
	QueuedTasks     int  `json:"queued_tasks"`
	ManualTakeovers int  `json:"manual_takeovers"`
	WaitIdlePending bool `json:"wait_idle_pending"`
}

func (b Blockers) Any() bool {
	return b.ActiveTasks > 0 || b.QueuedTasks > 0 || b.ManualTakeovers > 0
}

type Status struct {
	CurrentVersion    string      `json:"current_version"`
	Commit            string      `json:"commit"`
	SchemaVersion     int         `json:"schema_version"`
	InstallKind       InstallKind `json:"install_kind"`
	CanSelfUpdate     bool        `json:"can_self_update"`
	CanSelfRestart    bool        `json:"can_self_restart"`
	EnvReason         string      `json:"env_reason,omitempty"`
	Preferences       Preferences `json:"preferences"`
	State             State       `json:"state"`
	Progress          int         `json:"progress"`
	DownloadedBytes   int64       `json:"downloaded_bytes,omitempty"`
	TotalBytes        int64       `json:"total_bytes,omitempty"`
	CheckedAt         string      `json:"checked_at,omitempty"`
	Error             string      `json:"error,omitempty"`
	Latest            *Manifest   `json:"latest,omitempty"`
	Asset             *Asset      `json:"asset,omitempty"`
	UpdateAvailable   bool        `json:"update_available"`
	SchemaCompatible  bool        `json:"schema_compatible"`
	SignatureVerified bool        `json:"signature_verified"`
	ReadyToInstall    bool        `json:"ready_to_install"`
	StagedVersion     string      `json:"staged_version,omitempty"`
	WaitIdlePending   bool        `json:"wait_idle_pending,omitempty"`
	Blockers          Blockers    `json:"blockers"`
}

type Manager struct {
	mu              sync.Mutex
	ctx             context.Context
	opts            Options
	env             Environment
	prefs           Preferences
	state           State
	progress        int
	downloaded      int64
	total           int64
	checkedAt       string
	errMsg          string
	lastCheck       *CheckResult
	staged          *StagedUpdate
	waitIdle        bool
	checking        bool
	downloading     bool
	applying        bool
	sourceVersion   uint64
	cancelOperation context.CancelFunc
	listeners       map[chan Status]struct{}
	blockerProbe    func() Blockers
	onApply         func(HelperConfig) error
}

func NewManager(ctx context.Context, opts Options, prefs Preferences, blockerProbe func() Blockers, onApply func(HelperConfig) error) *Manager {
	prefs.Channel = normalizeChannel(prefs.Channel, opts.CurrentVersion)
	opts.Channel, opts.MirrorURL = prefs.Channel, prefs.MirrorURL
	env := detectFromOptions(opts)
	m := &Manager{
		ctx:          ctx,
		opts:         opts,
		env:          env,
		prefs:        prefs,
		state:        StateIdle,
		listeners:    make(map[chan Status]struct{}),
		blockerProbe: blockerProbe,
		onApply:      onApply,
	}
	if opts.DataDir != "" {
		if prevErr := readHelperError(opts.DataDir); prevErr != "" {
			m.errMsg = "上次自动更新未成功: " + prevErr
		}
		if staged, err := LoadStaged(opts.DataDir, opts); err == nil && staged != nil {
			if cmp, err := CompareVersions(staged.Manifest.Version, opts.CurrentVersion); err == nil && cmp > 0 {
				if VerifyStagedIntegrity(*staged, opts) == nil {
					m.staged = staged
					manifestCopy := staged.Manifest
					asset := staged.Manifest.Assets[staged.AssetKey]
					m.lastCheck = &CheckResult{
						signedManifest:    staged.signedManifest,
						source:            staged.Source,
						Manifest:          manifestCopy,
						AssetKey:          staged.AssetKey,
						Asset:             asset,
						UpdateAvailable:   true,
						SchemaCompatible:  staged.SchemaCompatible,
						SignatureVerified: true,
						CheckedAt:         staged.StagedAt,
					}
					m.state = StateReady
					m.progress = 100
				} else {
					clearStagedFiles(opts.DataDir)
				}
			} else {
				// Already running >= staged version; clean up obsolete staging files.
				clearStagedFiles(opts.DataDir)
			}
		}
	}
	return m
}

// StartBackground runs initial + periodic checks and idle-triggered applies.
func (m *Manager) StartBackground(startupDelay, interval time.Duration) {
	if startupDelay <= 0 {
		startupDelay = 30 * time.Second
	}
	if interval <= 0 {
		interval = defaultCheckInterval
	}
	go func() {
		select {
		case <-m.ctx.Done():
			return
		case <-time.After(startupDelay):
			m.mu.Lock()
			auto := m.prefs.AutoCheck
			m.mu.Unlock()
			if auto {
				_, _ = m.CheckNow(m.ctx)
			}
		}
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		idleTicker := time.NewTicker(3 * time.Second)
		defer idleTicker.Stop()
		for {
			select {
			case <-m.ctx.Done():
				return
			case <-ticker.C:
				m.mu.Lock()
				auto := m.prefs.AutoCheck
				m.mu.Unlock()
				if auto {
					_, _ = m.CheckNow(m.ctx)
				}
			case <-idleTicker.C:
				m.maybeApplyWhenIdle()
			}
		}
	}()
}

// UpdatePreferences updates runtime update settings and clears stale check cache when channel/mirror changed.
func (m *Manager) UpdatePreferences(prefs Preferences) {
	m.mu.Lock()
	prefs.Channel = normalizeChannel(prefs.Channel, m.opts.CurrentVersion)
	changedSource := m.prefs.Channel != prefs.Channel || m.prefs.MirrorURL != prefs.MirrorURL
	m.prefs = prefs
	m.opts.Channel = prefs.Channel
	m.opts.MirrorURL = prefs.MirrorURL
	if changedSource {
		m.sourceVersion++
		if m.cancelOperation != nil {
			m.cancelOperation()
		}
		m.lastCheck = nil
		m.waitIdle = false
		if !m.applying {
			m.staged = nil
			m.state = StateIdle
			m.errMsg, m.checkedAt = "", ""
			m.progress, m.downloaded, m.total = 0, 0, 0
			if !m.downloading {
				clearStagedFiles(m.opts.DataDir)
			}
		}
	}
	m.mu.Unlock()
	m.broadcast()
}

func (m *Manager) Subscribe() (<-chan Status, func()) {
	ch := make(chan Status, 8)
	m.mu.Lock()
	m.listeners[ch] = struct{}{}
	m.mu.Unlock()
	return ch, func() {
		m.mu.Lock()
		delete(m.listeners, ch)
		m.mu.Unlock()
	}
}

func (m *Manager) broadcast() {
	snap := m.Status()
	m.mu.Lock()
	targets := make([]chan Status, 0, len(m.listeners))
	for ch := range m.listeners {
		targets = append(targets, ch)
	}
	m.mu.Unlock()
	for _, ch := range targets {
		select {
		case ch <- snap:
		default:
		}
	}
}

func (m *Manager) Status() Status {
	var blockers Blockers
	if m.blockerProbe != nil {
		blockers = m.blockerProbe()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	blockers.WaitIdlePending = m.waitIdle
	s := Status{
		CurrentVersion:  m.opts.CurrentVersion,
		Commit:          m.opts.Commit,
		SchemaVersion:   m.opts.SchemaVersion,
		InstallKind:     m.env.Kind,
		CanSelfUpdate:   m.env.CanSelfUpdate,
		CanSelfRestart:  m.env.CanSelfRestart,
		EnvReason:       m.env.Reason,
		Preferences:     m.prefs,
		State:           m.state,
		Progress:        m.progress,
		DownloadedBytes: m.downloaded,
		TotalBytes:      m.total,
		CheckedAt:       m.checkedAt,
		Error:           m.errMsg,
		ReadyToInstall:  m.staged != nil,
		WaitIdlePending: m.waitIdle,
		Blockers:        blockers,
	}
	if m.staged != nil {
		s.StagedVersion = m.staged.Manifest.Version
	}
	if m.lastCheck != nil && m.lastCheck.Manifest.Version != "" {
		man := m.lastCheck.Manifest
		asset := m.lastCheck.Asset
		s.Latest = &man
		s.Asset = &asset
		s.UpdateAvailable = m.lastCheck.UpdateAvailable
		s.SchemaCompatible = m.lastCheck.SchemaCompatible
		s.SignatureVerified = m.lastCheck.SignatureVerified
		if s.CheckedAt == "" {
			s.CheckedAt = m.lastCheck.CheckedAt
		}
	}
	return s
}

func (m *Manager) CheckNow(ctx context.Context) (Status, error) {
	m.mu.Lock()
	if m.checking || m.downloading || m.applying {
		m.mu.Unlock()
		return m.Status(), errUpdateBusy
	}
	m.checking = true
	m.state = StateChecking
	m.errMsg = ""
	opts := m.opts
	revision := m.sourceVersion
	ctx, cancel := context.WithCancel(ctx)
	m.cancelOperation = cancel
	m.mu.Unlock()
	m.broadcast()

	res, err := Check(ctx, opts)
	cancel()

	m.mu.Lock()
	m.checking = false
	m.cancelOperation = nil
	if revision != m.sourceVersion {
		m.mu.Unlock()
		return m.Status(), errUpdateSourceChanged
	}
	if err != nil {
		m.state = StateFailed
		m.errMsg = err.Error()
		m.mu.Unlock()
		m.broadcast()
		return m.Status(), err
	}
	m.checkedAt = res.CheckedAt
	m.lastCheck = &res
	alreadyStaged := m.staged != nil && bytes.Equal(m.staged.Document, res.Document)
	switch {
	case !res.UpdateAvailable:
		m.state = StateIdle
		m.progress = 0
		m.staged = nil
		m.waitIdle = false
		clearStagedFiles(opts.DataDir)
	case alreadyStaged:
		m.state = StateReady
		if m.waitIdle {
			m.state = StateWaitIdle
		}
		m.progress = 100
	default:
		if m.staged != nil {
			clearStagedFiles(opts.DataDir)
		}
		m.staged = nil
		m.waitIdle = false
		m.state = StateAvailable
		m.progress = 0
	}
	shouldDownload := res.UpdateAvailable && !alreadyStaged && m.prefs.AutoDownload && res.SchemaCompatible && m.env.Kind != KindMacOSApp
	m.mu.Unlock()
	m.broadcast()

	if shouldDownload {
		go func() {
			_, _ = m.DownloadNow(m.ctx)
		}()
	}
	return m.Status(), nil
}

func (m *Manager) DownloadNow(ctx context.Context) (Status, error) {
	m.mu.Lock()
	if m.checking || m.downloading || m.applying {
		m.mu.Unlock()
		return m.Status(), errUpdateBusy
	}
	if m.lastCheck == nil || !m.lastCheck.UpdateAvailable {
		m.mu.Unlock()
		status, err := m.CheckNow(ctx)
		if err != nil {
			return status, err
		}
		m.mu.Lock()
		if m.checking || m.downloading || m.applying {
			m.mu.Unlock()
			return m.Status(), errUpdateBusy
		}
		if m.lastCheck == nil || !m.lastCheck.UpdateAvailable {
			m.mu.Unlock()
			return m.Status(), errors.New("当前已是最新版本")
		}
	}
	if m.staged != nil && bytes.Equal(m.staged.Document, m.lastCheck.Document) {
		m.mu.Unlock()
		m.broadcast()
		return m.Status(), nil
	}
	check := *m.lastCheck
	if !check.SchemaCompatible {
		m.errMsg = ErrSchemaMismatch.Error()
		m.state = StateFailed
		m.mu.Unlock()
		m.broadcast()
		return m.Status(), ErrSchemaMismatch
	}
	m.downloading = true
	m.state = StateDownloading
	m.progress = 0
	m.downloaded = 0
	m.total = check.Asset.Size
	m.errMsg = ""
	opts := m.opts
	revision := m.sourceVersion
	ctx, cancel := context.WithCancel(ctx)
	m.cancelOperation = cancel
	m.mu.Unlock()
	m.broadcast()

	staged, err := downloadAsset(ctx, opts, check, func(pct int, downloaded, total int64) {
		m.mu.Lock()
		if m.sourceVersion != revision {
			m.mu.Unlock()
			return
		}
		m.progress = pct
		m.downloaded = downloaded
		m.total = total
		m.mu.Unlock()
		m.broadcast()
	})
	cancel()

	m.mu.Lock()
	m.downloading = false
	m.cancelOperation = nil
	if revision != m.sourceVersion {
		clearStagedFiles(opts.DataDir)
		m.mu.Unlock()
		return m.Status(), errUpdateSourceChanged
	}
	if err == nil {
		err = saveStaged(opts.DataDir, staged)
	}
	if err != nil {
		m.state = StateFailed
		m.errMsg = err.Error()
		m.mu.Unlock()
		m.broadcast()
		return m.Status(), err
	}
	m.staged = &staged
	m.state = StateReady
	m.progress = 100
	m.downloaded = check.Asset.Size
	m.total = check.Asset.Size
	m.mu.Unlock()
	m.broadcast()
	return m.Status(), nil
}

// ApplyRequest describes how an administrator wants to apply a staged update.
type ApplyRequest struct {
	Force    bool `json:"force"`
	WaitIdle bool `json:"wait_idle"`
}

var ErrApplyBlocked = errors.New("当前有正在执行的任务或人工接管，暂不能立即重启更新")
var errUpdateSourceChanged = errors.New("更新来源已改变，请重新检查更新")
var errUpdateBusy = errors.New("已有更新操作正在进行")

func (m *Manager) Apply(req ApplyRequest) (Status, error) {
	m.mu.Lock()
	if m.applying || m.checking || m.downloading {
		m.mu.Unlock()
		return m.Status(), errUpdateBusy
	}
	if m.staged == nil {
		m.mu.Unlock()
		return m.Status(), errors.New("尚未下载并校验可用的更新包")
	}
	if !m.staged.SchemaCompatible {
		m.mu.Unlock()
		return m.Status(), ErrSchemaMismatch
	}
	if !m.env.CanSelfUpdate {
		reason := m.env.Reason
		if reason == "" {
			reason = "当前运行形态不支持网页一键应用更新"
		}
		m.mu.Unlock()
		return m.Status(), errors.New(reason)
	}
	if m.blockerProbe != nil && !req.Force {
		blockers := m.blockerProbe()
		if blockers.Any() {
			if req.WaitIdle {
				m.waitIdle = true
				m.state = StateWaitIdle
				m.errMsg = ""
				m.mu.Unlock()
				m.broadcast()
				return m.Status(), nil
			}
			m.mu.Unlock()
			return m.Status(), ErrApplyBlocked
		}
	}
	return m.startApplyLocked(req)
}

func (m *Manager) CancelWaitIdle() Status {
	m.mu.Lock()
	if m.waitIdle && !m.applying {
		m.waitIdle = false
		if m.staged != nil {
			m.state = StateReady
		} else {
			m.state = StateIdle
		}
	}
	m.mu.Unlock()
	m.broadcast()
	return m.Status()
}

func (m *Manager) maybeApplyWhenIdle() {
	m.mu.Lock()
	if !m.waitIdle || m.applying || m.checking || m.downloading || m.staged == nil || m.blockerProbe == nil {
		m.mu.Unlock()
		return
	}
	if m.blockerProbe().Any() {
		m.mu.Unlock()
		return
	}
	_, _ = m.startApplyLocked(ApplyRequest{WaitIdle: true})
}

func (m *Manager) startApplyLocked(req ApplyRequest) (Status, error) {
	if err := VerifyStagedIntegrity(*m.staged, m.opts); err != nil {
		clearStagedFiles(m.opts.DataDir)
		m.staged = nil
		m.state = StateFailed
		m.errMsg = err.Error()
		m.waitIdle = false
		m.mu.Unlock()
		m.broadcast()
		return m.Status(), err
	}
	m.applying = true
	m.waitIdle = false
	m.state = StateApplying
	m.errMsg = ""
	cfg := HelperConfig{
		Force:         req.Force,
		ParentPID:     0,
		TrayPID:       m.opts.TrayPID,
		Kind:          m.env.Kind,
		TargetExe:     m.env.ExecPath,
		DataDir:       m.opts.DataDir,
		ConfigPath:    m.opts.ConfigPath,
		OldVersion:    m.opts.CurrentVersion,
		Relaunch:      true,
		OpenPanel:     m.opts.OpenPanel,
		HealthURL:     m.opts.HealthURL,
		Staged:        *m.staged,
		PublicKey:     m.opts.PublicKey,
		SchemaVersion: m.opts.SchemaVersion,
	}
	onApply := m.onApply
	m.mu.Unlock()
	m.broadcast()

	if onApply == nil {
		m.mu.Lock()
		m.applying = false
		m.state = StateFailed
		m.errMsg = fmt.Errorf("未配置更新重启回调").Error()
		m.mu.Unlock()
		m.broadcast()
		return m.Status(), errors.New("未配置更新重启回调")
	}
	if err := onApply(cfg); err != nil {
		m.mu.Lock()
		m.applying = false
		switch {
		case m.staged.Source != sourceFor(m.opts):
			m.staged = nil
			m.state = StateIdle
			clearStagedFiles(m.opts.DataDir)
		case errors.Is(err, ErrApplyBlocked):
			m.state = StateReady
			if req.WaitIdle {
				m.waitIdle = true
				m.state = StateWaitIdle
				err = nil
			}
		default:
			m.state = StateFailed
			m.errMsg = err.Error()
		}
		m.mu.Unlock()
		m.broadcast()
		return m.Status(), err
	}
	return m.Status(), nil
}
