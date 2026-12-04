package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"botora/internal/appsettings"
	"botora/internal/browser"
	"botora/internal/mcp"
	"botora/internal/provider"
	"botora/internal/skill"
	"botora/internal/store"
	"botora/internal/systemlog"
	"botora/internal/tailscale"
	"botora/internal/tasks"
	"botora/internal/updater"
	"github.com/cloudwego/eino/components/model"
	"github.com/pion/transport/v5"
)

var errTailscaleApply = errors.New("无法应用 Tailscale 接入配置")

type ApplicationSettings struct {
	mu                sync.Mutex
	vault             appsettings.Vault
	websiteVault      *appsettings.WebsiteVault
	db                *store.Store
	skills            *skill.Store
	origin, dir       string
	current           appsettings.Settings
	updater           *updater.Manager
	autoStart         func(bool) error
	systemLog         *systemlog.File
	workspaceProfiles *browser.Profiles
	desktopVideoIP    net.IP
	desktopTURN       *cloudflareTURN
	tailscale         *tailscale.Manager
	runtimeMu         sync.RWMutex
	tailscaleIPs      []net.IP
	clientServeOn     bool
	tsnetTransport    transport.Net
	notice            string
}

func (a *ApplicationSettings) SetUpdater(u *updater.Manager) {
	a.mu.Lock()
	a.updater = u
	a.mu.Unlock()
}

// SetTailscale binds a Tailscale runtime manager to application settings.
func (a *ApplicationSettings) SetTailscale(m *tailscale.Manager) {
	a.mu.Lock()
	a.tailscale = m
	a.mu.Unlock()
}

// TailscaleConfig returns the saved Tailscale configuration (or ModeOff if unset).
func (a *ApplicationSettings) TailscaleConfig() tailscale.Config {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.current.Tailscale == nil {
		return tailscale.Config{Mode: tailscale.ModeOff}
	}
	return a.current.Tailscale.Clone()
}

func (a *ApplicationSettings) RemoteAccessConfig() *appsettings.RemoteAccess {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.current.RemoteAccess == nil {
		return nil
	}
	config := *a.current.RemoteAccess
	config.Origins = slices.Clone(config.Origins)
	return &config
}

// SetTailscaleRuntime updates live network capabilities discovered by Tailscale.
func (a *ApplicationSettings) SetTailscaleRuntime(snap tailscale.RuntimeSnapshot) {
	a.runtimeMu.Lock()
	a.tailscaleIPs = append([]net.IP(nil), snap.ClientIPs...)
	a.clientServeOn = snap.ClientServeOn
	a.tsnetTransport = snap.TSNetTransport
	a.runtimeMu.Unlock()
}

// TailscaleClientIPs returns currently discovered host Tailscale IPs for WebRTC ICE filtering.
func (a *ApplicationSettings) TailscaleClientIPs() []net.IP {
	a.runtimeMu.RLock()
	defer a.runtimeMu.RUnlock()
	return append([]net.IP(nil), a.tailscaleIPs...)
}

// ClientServeEnabled reports whether host Tailscale Serve proxying is currently active.
func (a *ApplicationSettings) ClientServeEnabled() bool {
	a.runtimeMu.RLock()
	defer a.runtimeMu.RUnlock()
	return a.clientServeOn
}

// TSNetTransport returns the embedded tsnet WebRTC packet transport when running.
func (a *ApplicationSettings) TSNetTransport() transport.Net {
	a.runtimeMu.RLock()
	defer a.runtimeMu.RUnlock()
	return a.tsnetTransport
}

func (a *API) hasClientServe() bool {
	return a.settings != nil && a.settings.ClientServeEnabled()
}

func (a *ApplicationSettings) UpdatePreferences() updater.Preferences {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.current.UpdatePrefs()
}

const settingsUnavailable = "无法读取已保存的应用设置，请重新配置模型 API 和其他所需设置。"

func NewApplicationSettings(db *store.Store, dir, origin string, initial appsettings.Settings, workspaceProfiles *browser.Profiles) (*ApplicationSettings, tasks.Options, error) {
	skills, err := skill.NewStoreWithLimit(dir, db.Limits().SkillMaxBytes)
	if err != nil {
		return nil, tasks.Options{}, fmt.Errorf("初始化 Skill 存储目录失败：%w", err)
	}
	a := &ApplicationSettings{db: db, vault: appsettings.NewVault(db, dir), skills: skills, origin: origin, dir: dir, workspaceProfiles: workspaceProfiles, systemLog: systemlog.New(dir)}
	a.websiteVault = a.vault.WebsiteVault()
	saved, exists, err := a.vault.Load()
	switch {
	case errors.Is(err, appsettings.ErrSettingsAuthentication):
		a.notice = settingsUnavailable
	case err != nil:
		return nil, tasks.Options{}, fmt.Errorf("读取本机应用设置失败：%w", err)
	case !exists:
		saved = initial
	}
	opt, err := a.options(saved)
	if err != nil {
		return nil, tasks.Options{}, err
	}
	if err := a.systemLog.Configure(saved.SystemLogEnabled(), nil); err != nil {
		slog.Warn("无法开启系统日志", "error", err)
	}
	a.activate(saved)
	return a, opt, nil
}

func (a *ApplicationSettings) activate(s appsettings.Settings) {
	a.current = s
}

func configuredModel(m *appsettings.Model, providerID, providerName string, maxImageBase64Bytes int64) (model.ToolCallingChatModel, error) {
	if m == nil {
		return nil, nil
	}
	if !validText(m.Endpoint, 2048) || !validText(m.Name, 256) || len(m.Key) > 2048 || strings.ContainsAny(m.Key, " \t\r\n\x00") {
		return nil, errors.New("模型地址、模型 ID 或 API Key 格式无效")
	}
	protocol := m.Protocol
	if protocol == "" {
		protocol = "responses"
	}
	cfg := provider.Config{Endpoint: m.Endpoint, Model: m.Name, Protocol: protocol, APIKey: m.Key,
		ProviderID: providerID, ProviderName: providerName, IncludeEncryptedReasoning: m.Reason,
		ContextTokens: m.ContextTokens, ReasoningEffort: m.Effort, Timeout: 150 * time.Second,
		MaxImageBase64Bytes: maxImageBase64Bytes}
	switch protocol {
	case "chat_completions":
		return provider.NewChatCompletions(cfg)
	case "anthropic":
		return provider.NewAnthropic(cfg)
	case "gemini":
		return provider.NewGemini(cfg)
	default:
		cfg.StreamTimeout = 5 * time.Minute
		return provider.NewResponses(cfg)
	}
}

func (a *ApplicationSettings) options(s appsettings.Settings) (tasks.Options, error) {
	var opt tasks.Options
	vaultCopy := a.vault
	opt.Vault = &vaultCopy
	opt.WebsiteVault = a.websiteVault
	opt.DefaultFallbackDisabled = !s.UseDefaultEnabled()
	opt.TokenUsageDisabled = !s.TokenUsageEnabled()
	if len(s.Providers) > 0 {
		opt.Models = make(map[string]model.ToolCallingChatModel)
		candidates := make(map[string]provider.Candidate)
		opt.DefaultProviderID = s.DefaultProvider
		opt.DefaultModelID = s.DefaultModel
		for _, p := range s.Providers {
			health := &provider.Health{}
			proto := strings.TrimSpace(p.Protocol)
			if proto == "" {
				proto = "responses"
			}
			for _, pm := range p.Models {
				compiled, err := configuredModel(&appsettings.Model{
					Endpoint:      p.Endpoint,
					Name:          pm.ID,
					Protocol:      proto,
					Reason:        pm.Reason,
					Key:           p.Key,
					ContextTokens: pm.ContextTokens,
				}, p.ID, p.Name, a.db.Limits().ModelImageBase64MaxBytes)
				if err != nil {
					label := p.Name
					if label == "" {
						label = p.ID
					}
					return opt, fmt.Errorf("提供商 %s：%w", label, err)
				}
				key := tasks.ModelKey(p.ID, pm.ID)
				candidates[key] = provider.Candidate{ID: key, Model: compiled, Health: health}
				opt.ModelCatalog = append(opt.ModelCatalog, tasks.ModelChoice{
					ProviderID:   p.ID,
					ProviderName: p.Name,
					ModelID:      pm.ID,
				})
			}
		}
		var backups []provider.Candidate
		if s.BackupModel != nil {
			if backup, ok := candidates[tasks.ModelKey(s.BackupModel.ProviderID, s.BackupModel.ModelID)]; ok {
				backups = append(backups, backup)
			}
		}
		for key, primary := range candidates {
			opt.Models[key] = provider.Resilient(primary, backups...)
		}
		opt.ProductionModel = opt.Models[tasks.ModelKey(s.DefaultProvider, s.DefaultModel)]
	}
	opt.WorkspaceProfiles = a.workspaceProfiles
	opt.Skills = a.skills
	opt.MCPCatalog = a
	return opt, nil
}

func keepProviderSecrets(next []appsettings.ModelProvider, old []appsettings.ModelProvider) {
	byID := make(map[string]appsettings.ModelProvider, len(old))
	for _, p := range old {
		byID[p.ID] = p
	}
	for i := range next {
		if next[i].Key == "" {
			if prev, ok := byID[next[i].ID]; ok && prev.Endpoint == next[i].Endpoint {
				next[i].Key = prev.Key
			}
		}
	}
}

func (a *API) normalizeProviders(next *appsettings.Settings, old appsettings.Settings) error {
	seenProviders := make(map[string]bool, len(next.Providers))
	for i := range next.Providers {
		p := &next.Providers[i]
		p.ID = strings.TrimSpace(p.ID)
		p.Name = strings.TrimSpace(p.Name)
		p.Protocol = strings.TrimSpace(p.Protocol)
		p.Endpoint = strings.TrimSpace(p.Endpoint)
		p.Key = strings.TrimSpace(p.Key)
		p.HasKey = false
		if !validText(p.ID, 64) || seenProviders[p.ID] {
			return errors.New("提供商 ID 无效或重复")
		}
		seenProviders[p.ID] = true
		if !validText(p.Name, 80) {
			return errors.New("请填写提供商名称（不超过 80 字符）")
		}
		if p.Protocol == "" {
			p.Protocol = "responses"
		}
		if !validModelProtocol(p.Protocol) {
			return errors.New("协议类型仅支持 responses、chat_completions、anthropic 或 gemini")
		}
		endpoint, err := provider.NormalizeEndpoint(p.Endpoint, p.Protocol)
		if err != nil {
			return fmt.Errorf("提供商 %s：%w", p.Name, err)
		}
		p.Endpoint = endpoint
		if len(p.Models) == 0 {
			return fmt.Errorf("提供商 %s：请至少配置一个模型 ID", p.Name)
		}
		seenModels := make(map[string]bool, len(p.Models))
		for j := range p.Models {
			m := &p.Models[j]
			m.ID = strings.TrimSpace(m.ID)
			if !validText(m.ID, 256) || seenModels[m.ID] {
				return fmt.Errorf("提供商 %s：模型列表包含无效或重复的 ID", p.Name)
			}
			seenModels[m.ID] = true
			if m.ContextTokens != 0 && (m.ContextTokens < 16384 || m.ContextTokens > 1048576) {
				return fmt.Errorf("提供商 %s：上下文窗口须留空，或填写 16384 至 1048576", p.Name)
			}
			m.Effort = strings.TrimSpace(m.Effort)
			if !provider.ValidEffort(m.Effort) {
				return fmt.Errorf("提供商 %s：不支持的思考程度", p.Name)
			}
			if m.Reason && p.Protocol != "responses" {
				return fmt.Errorf("提供商 %s：加密推理只支持 Responses 协议", p.Name)
			}
		}
	}
	keepProviderSecrets(next.Providers, old.Providers)
	next.DefaultProvider = strings.TrimSpace(next.DefaultProvider)
	next.DefaultModel = strings.TrimSpace(next.DefaultModel)
	if (next.DefaultProvider == "") != (next.DefaultModel == "") {
		return errors.New("全局默认提供商与模型须成对指定")
	}
	if next.DefaultProvider != "" && next.FindModel(next.DefaultProvider, next.DefaultModel) == nil {
		return errors.New("全局默认模型必须在已配置提供商的模型列表中")
	}
	if backup := next.BackupModel; backup != nil {
		backup.ProviderID = strings.TrimSpace(backup.ProviderID)
		backup.ModelID = strings.TrimSpace(backup.ModelID)
		if next.FindModel(backup.ProviderID, backup.ModelID) == nil {
			return errors.New("备用模型必须在已配置提供商的模型列表中")
		}
		if backup.ProviderID == next.DefaultProvider && backup.ModelID == next.DefaultModel {
			return errors.New("备用模型须与全局默认模型不同")
		}
	}
	return nil
}

func (a *API) testProvider(w http.ResponseWriter, r *http.Request, _ authInfo) {
	var in struct {
		ProviderID string `json:"provider_id"`
		Protocol   string `json:"protocol"`
		Endpoint   string `json:"endpoint"`
		Key        string `json:"api_key"`
	}
	if a.decode(w, r, &in) != nil {
		a.problem(w, r, 400, "invalid_request", "测试参数格式无效", nil)
		return
	}
	in.ProviderID = strings.TrimSpace(in.ProviderID)
	in.Protocol = strings.TrimSpace(in.Protocol)
	in.Endpoint = strings.TrimSpace(in.Endpoint)
	in.Key = strings.TrimSpace(in.Key)
	if in.Protocol == "" {
		in.Protocol = "responses"
	}
	if !validModelProtocol(in.Protocol) {
		a.problem(w, r, 400, "invalid_settings", "协议类型仅支持 responses、chat_completions、anthropic 或 gemini", nil)
		return
	}
	normalized, err := provider.NormalizeEndpoint(in.Endpoint, in.Protocol)
	if err != nil {
		a.problem(w, r, 400, "invalid_settings", err.Error(), nil)
		return
	}
	if in.Key == "" && in.ProviderID != "" {
		a.settings.mu.Lock()
		for _, p := range a.settings.current.Providers {
			if p.ID == in.ProviderID && p.Endpoint == normalized {
				in.Key = p.Key
				break
			}
		}
		a.settings.mu.Unlock()
	}
	res, err := provider.ProbeModels(r.Context(), normalized, in.Protocol, in.Key)
	if err != nil {
		a.problem(w, r, 400, "provider_test_failed", err.Error(), nil)
		return
	}
	jsonOut(w, 200, struct {
		OK bool `json:"ok"`
		provider.ProbeModelsResult
	}{OK: true, ProbeModelsResult: res})
}

func validModelProtocol(protocol string) bool {
	switch protocol {
	case "responses", "chat_completions", "anthropic", "gemini":
		return true
	default:
		return false
	}
}

func toMCPServerConfig(srv appsettings.MCPServer) mcp.ServerConfig {
	return mcp.ServerConfig{
		ID:               srv.ID,
		Name:             srv.Name,
		Enabled:          srv.Enabled,
		Transport:        srv.Transport,
		Command:          srv.Command,
		Args:             srv.Args,
		Env:              srv.Env,
		URL:              srv.URL,
		Headers:          srv.Headers,
		SkipConfirmation: srv.SkipConfirmation,
	}
}

func (a *ApplicationSettings) MCPServers() []mcp.ServerConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	servers := make([]mcp.ServerConfig, 0, len(a.current.MCPServers))
	for _, srv := range a.current.MCPServers {
		servers = append(servers, toMCPServerConfig(srv))
	}
	return servers
}

func (a *ApplicationSettings) InstallMCP(ctx context.Context, task store.Task, cfg mcp.ServerConfig) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.notice == settingsUnavailable {
		return errors.New(settingsUnavailable)
	}
	if slices.ContainsFunc(a.current.MCPServers, func(srv appsettings.MCPServer) bool { return srv.ID == cfg.ID }) {
		return errors.New("MCP 服务 ID 已存在，请使用已注册的服务或换一个 ID")
	}
	if len(a.current.MCPServers) >= 64 {
		return errors.New("MCP 服务已达 64 个，请先移除一个再安装")
	}
	next := a.current
	next.MCPServers = append(slices.Clone(next.MCPServers), appsettings.MCPServer{
		ID: cfg.ID, Name: cfg.Name, Enabled: true, Transport: cfg.Transport,
		Command: cfg.Command, Args: cfg.Args, Env: cfg.Env, URL: cfg.URL, Headers: cfg.Headers,
	})
	next.Providers = slices.Clone(next.Providers)
	next.Revision++
	if err := a.vault.SaveMCPInstallation(ctx, next, task, cfg.ID); err != nil {
		if errors.Is(err, store.ErrExtensionIDInUse) {
			return err
		}
		return errors.New("无法保存 MCP 服务及当前 Bot 的绑定")
	}
	a.current = next
	return nil
}

func mergeRedactedSecrets(next, old map[string]string) map[string]string {
	if len(next) == 0 {
		return nil
	}
	out := make(map[string]string, len(next))
	for k, v := range next {
		if v == "" && old != nil {
			if prev, ok := old[k]; ok {
				v = prev
			}
		}
		out[k] = v
	}
	return out
}

func (a *API) normalizeMCPServers(next *appsettings.Settings, old appsettings.Settings) error {
	if len(next.MCPServers) > 64 {
		return errors.New("MCP 服务数量过多（最多 64 个）")
	}
	oldByID := make(map[string]appsettings.MCPServer, len(old.MCPServers))
	for _, srv := range old.MCPServers {
		oldByID[srv.ID] = srv
	}
	seenIDs := make(map[string]bool, len(next.MCPServers))
	for i := range next.MCPServers {
		srv := &next.MCPServers[i]
		srv.HasEnv = false
		srv.HasHeaders = false
		if strings.TrimSpace(srv.ID) == "" {
			srv.ID = store.ID()
		}
		if prev, ok := oldByID[srv.ID]; ok {
			srv.Env = mergeRedactedSecrets(srv.Env, prev.Env)
			srv.Headers = mergeRedactedSecrets(srv.Headers, prev.Headers)
		}
		cfg := toMCPServerConfig(*srv)
		if err := mcp.NormalizeAndValidate(&cfg); err != nil {
			return err
		}
		if seenIDs[cfg.ID] {
			return errors.New("MCP 服务 ID 重复")
		}
		seenIDs[cfg.ID] = true
		srv.ID = cfg.ID
		srv.Name = cfg.Name
		srv.Transport = cfg.Transport
		srv.Command = cfg.Command
		srv.Args = cfg.Args
		srv.Env = cfg.Env
		srv.URL = cfg.URL
		srv.Headers = cfg.Headers
	}
	return nil
}

func (a *API) testMCPServer(w http.ResponseWriter, r *http.Request, _ authInfo) {
	var in appsettings.MCPServer
	if decodeLimit(w, r, &in, a.limits().StandardJSONMaxBytes) != nil {
		a.problem(w, r, 400, "invalid_request", "MCP 测试参数格式无效", nil)
		return
	}
	if strings.TrimSpace(in.ID) == "" {
		in.ID = "test"
	} else {
		a.settings.mu.Lock()
		for _, prev := range a.settings.current.MCPServers {
			if prev.ID == in.ID {
				in.Env = mergeRedactedSecrets(in.Env, prev.Env)
				in.Headers = mergeRedactedSecrets(in.Headers, prev.Headers)
				break
			}
		}
		a.settings.mu.Unlock()
	}
	cfg := toMCPServerConfig(in)
	if err := mcp.NormalizeAndValidate(&cfg); err != nil {
		a.problem(w, r, 400, "invalid_settings", err.Error(), nil)
		return
	}
	tools, latency, err := mcp.TestServer(r.Context(), cfg)
	if err != nil {
		a.problem(w, r, 400, "mcp_test_failed", err.Error(), nil)
		return
	}
	jsonOut(w, 200, map[string]any{
		"ok":         true,
		"tools":      tools,
		"latency_ms": latency,
	})
}

func (a *API) appSettings(w http.ResponseWriter, r *http.Request, info authInfo) {
	s := a.settings
	s.mu.Lock()
	defer s.mu.Unlock()
	respond := func() {
		jsonOut(w, 200, struct {
			Settings           appsettings.Settings     `json:"settings"`
			Session            map[string]any           `json:"session"`
			HTTPS              bool                     `json:"https"`
			Linux              bool                     `json:"linux"`
			AutoStartSupported bool                     `json:"auto_start_supported"`
			Notice             string                   `json:"notice,omitempty"`
			RemoteAccess       appsettings.RemoteAccess `json:"remote_access"`
			RemoteAccessError  string                   `json:"remote_access_error,omitempty"`
		}{
			Settings: s.current.Public(), Session: a.sessionInfo(info.csrf),
			HTTPS: a.isHTTPSRequest(r), Linux: runtime.GOOS == "linux", AutoStartSupported: s.autoStart != nil,
			Notice: s.notice, RemoteAccess: a.remoteAccessConfig(s.current), RemoteAccessError: a.access.listenError,
		})
	}
	if r.Method == http.MethodGet {
		respond()
		return
	}
	var next appsettings.Settings
	if a.decode(w, r, &next) != nil {
		a.problem(w, r, 400, "invalid_request", "应用设置格式无效", nil)
		return
	}
	old := s.current
	if next.Revision != old.Revision {
		a.problem(w, r, 409, "settings_changed", "设置已在另一窗口更改，请重新打开后编辑", nil)
		return
	}
	// Clients that omit system preferences keep the saved values.
	if next.AutoStart == nil {
		next.AutoStart = old.AutoStart
	}
	if next.TokenUsage == nil {
		next.TokenUsage = old.TokenUsage
	}
	if next.SystemLog == nil {
		next.SystemLog = old.SystemLog
	}
	var oldTS tailscale.Config
	if old.Tailscale != nil {
		oldTS = old.Tailscale.Clone()
	} else {
		oldTS = tailscale.Config{Mode: tailscale.ModeOff}
	}
	if next.Tailscale == nil {
		if old.Tailscale != nil {
			cloned := old.Tailscale.Clone()
			next.Tailscale = &cloned
		}
	} else {
		tsIn := next.Tailscale.Clone()
		tailscale.MergeSecrets(&tsIn, old.Tailscale)
		tsNorm, err := tailscale.NormalizeAndValidate(tsIn)
		if err != nil {
			a.problem(w, r, 400, "invalid_settings", err.Error(), nil)
			return
		}
		if s.tailscale != nil && s.tailscale.ConfigManaged() {
			if !tailscale.EqualConfig(tsNorm, oldTS) {
				a.problem(w, r, 400, "tailscale_config_managed", "Tailscale 当前由启动配置文件托管，如需在网页调整请先移除配置文件中的 tailscale 字段", nil)
				return
			}
			next.Tailscale = old.Tailscale
		} else {
			next.Tailscale = &tsNorm
		}
	}
	if next.RemoteAccess == nil {
		next.RemoteAccess = old.RemoteAccess
	} else {
		if a.access.server == nil {
			a.problem(w, r, 400, "remote_access_unavailable", "当前实例不支持修改访问策略", nil)
			return
		}
		config, err := next.RemoteAccess.Normalize()
		if err != nil {
			a.problem(w, r, 400, "invalid_settings", err.Error(), nil)
			return
		}
		if config.LocalOnly && len(localAccessOrigins(a.access.server.Addr)) == 0 {
			a.problem(w, r, 400, "invalid_settings", "请先通过启动配置将主监听设为回环地址，再启用仅本机访问", nil)
			return
		}
		next.RemoteAccess = &config
	}
	if err := a.normalizeProviders(&next, old); err != nil {
		a.problem(w, r, 400, "invalid_settings", err.Error(), nil)
		return
	}
	if err := a.normalizeMCPServers(&next, old); err != nil {
		a.problem(w, r, 400, "invalid_settings", err.Error(), nil)
		return
	}
	next.UpdateChannel = strings.TrimSpace(next.UpdateChannel)
	if next.UpdateChannel != "" && next.UpdateChannel != updater.ChannelStable && next.UpdateChannel != updater.ChannelBeta {
		a.problem(w, r, 400, "invalid_settings", "更新渠道仅支持 stable 或 beta", nil)
		return
	}
	mirror, err := updater.ValidateMirrorURL(next.UpdateMirrorURL)
	if err != nil {
		a.problem(w, r, 400, "invalid_settings", err.Error(), nil)
		return
	}
	next.UpdateMirrorURL = mirror
	opt, err := s.options(next)
	if err != nil {
		a.problem(w, r, 400, "invalid_settings", err.Error(), nil)
		return
	}
	oldAccess, nextAccess := a.remoteAccessConfig(old), a.remoteAccessConfig(next)
	accessChanged := a.access.server != nil && (oldAccess.LocalOnly != nextAccess.LocalOnly ||
		oldAccess.RequireHTTPS != nextAccess.RequireHTTPS || oldAccess.Listen != nextAccess.Listen ||
		!slices.Equal(oldAccess.Origins, nextAccess.Origins))
	var listener net.Listener
	if accessChanged {
		listener, err = a.prepareRemoteListener(nextAccess)
		if err != nil {
			a.problem(w, r, 400, "remote_access_apply_error", err.Error(), nil)
			return
		}
		defer func() {
			if listener != nil && listener != a.access.listener {
				_ = listener.Close()
			}
		}()
	}
	targetTS := a.activeTailscale(next)
	tailscaleChanged := !tailscale.EqualConfig(a.activeTailscale(old), targetTS)
	a.passwordMu.Lock()
	defer a.passwordMu.Unlock()
	if _, err = a.db.Session(info.owner); err != nil {
		a.problem(w, r, 401, "unauthorized", "会话已失效，请重新登录", nil)
		return
	}
	next.Revision++
	if err = a.tasks.ApplySettings(opt, func() error {
		if err := s.saveWithSystemPreferences(next, old); err != nil {
			return err
		}
		if tailscaleChanged && s.tailscale != nil {
			if applyErr := s.tailscale.ApplyForRequest(targetTS, tailscale.IsTSNetRequest(r)); applyErr != nil {
				if rollbackErr := s.saveWithSystemPreferences(old, next); rollbackErr != nil {
					slog.Warn("回滚应用设置失败", "error", rollbackErr)
				}
				return fmt.Errorf("%w：%w", errTailscaleApply, applyErr)
			}
		}
		if accessChanged {
			a.activateRemoteAccess(nextAccess, listener)
			a.access.listenError = ""
		}
		s.activate(next)
		s.notice = ""
		return nil
	}); err != nil {
		switch {
		case errors.Is(err, errAutoStartUnavailable):
			a.problem(w, r, 400, "auto_start_unavailable", errAutoStartUnavailable.Error(), nil)
		case errors.Is(err, errTailscaleApply):
			a.problem(w, r, 400, "tailscale_apply_error", strings.TrimPrefix(err.Error(), errTailscaleApply.Error()+"："), nil)
		case errors.Is(err, errAutoStartUpdate):
			a.problem(w, r, 500, "auto_start_error", errAutoStartUpdate.Error(), nil)
		case errors.Is(err, systemlog.ErrUnavailable):
			a.problem(w, r, 500, "system_log_error", systemlog.ErrUnavailable.Error(), nil)
		default:
			a.problem(w, r, 500, "storage_error", "无法保存应用设置", nil)
		}
		return
	}
	if next.AutoStartEnabled() != old.AutoStartEnabled() || next.TokenUsageEnabled() != old.TokenUsageEnabled() || next.SystemLogEnabled() != old.SystemLogEnabled() {
		slog.Info("系统管理设置已更新", "auto_start", next.AutoStartEnabled(), "token_usage", next.TokenUsageEnabled(), "system_log", next.SystemLogEnabled())
	}
	if s.updater != nil {
		s.updater.UpdatePreferences(next.UpdatePrefs())
	}
	respond()
}

func (a *API) tailscaleStatus(w http.ResponseWriter, r *http.Request, _ authInfo) {
	if a.settings == nil {
		a.problem(w, r, 404, "not_found", "未启用应用设置", nil)
		return
	}
	a.settings.mu.Lock()
	mgr := a.settings.tailscale
	localOrigin := a.origin
	a.settings.mu.Unlock()
	if mgr == nil {
		jsonOut(w, 200, tailscale.Status{
			Mode:     tailscale.ModeOff,
			State:    "disabled",
			Summary:  "当前未初始化 Tailscale 管理器，可检查运行参数。",
			LocalURL: localOrigin,
		})
		return
	}
	jsonOut(w, 200, mgr.Status())
}

func (a *API) tailscaleLogout(w http.ResponseWriter, r *http.Request, _ authInfo) {
	if a.settings == nil {
		a.problem(w, r, 404, "not_found", "未启用应用设置", nil)
		return
	}
	a.settings.mu.Lock()
	mgr := a.settings.tailscale
	a.settings.mu.Unlock()
	if mgr == nil {
		a.problem(w, r, 400, "tailscale_unavailable", "Tailscale 管理器未就绪", nil)
		return
	}
	if err := mgr.LogoutTSNetForRequest(r.Context(), tailscale.IsTSNetRequest(r)); err != nil {
		a.problem(w, r, 500, "tailscale_logout_error", err.Error(), nil)
		return
	}
	jsonOut(w, 200, mgr.Status())
}
