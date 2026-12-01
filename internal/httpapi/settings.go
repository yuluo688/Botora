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
	"sync/atomic"
	"time"

	"botora/internal/appsettings"
	"botora/internal/browser"
	"botora/internal/desktop"
	"botora/internal/fixture"
	"botora/internal/mcp"
	"botora/internal/provider"
	"botora/internal/sites"
	"botora/internal/skill"
	"botora/internal/store"
	"botora/internal/systemlog"
	"botora/internal/tasks"
	"botora/internal/updater"
	"botora/internal/xpost"
	"github.com/cloudwego/eino/components/model"
)

type ApplicationSettings struct {
	mu                sync.Mutex
	vault             appsettings.Vault
	websiteVault      *appsettings.WebsiteVault
	db                *store.Store
	skills            *skill.Store
	origin, dir       string
	current           appsettings.Settings
	hook              atomic.Pointer[GitHubHook]
	updater           *updater.Manager
	autoStart         func(bool) error
	systemLog         *systemlog.File
	profiles          *browser.Profiles
	loginProfiles     *browser.Profiles
	workspaceProfiles *browser.Profiles
	desktopVideoIP    net.IP
	desktopTURN       *cloudflareTURN
	loginURL          string
	loginRead         string
	loginText         string
	loginPath         string
	loginJSON         string
	notice            string
}

func (a *ApplicationSettings) EnableWorkspaceProfiles(p *browser.Profiles, opt *tasks.Options) {
	a.workspaceProfiles = p
	opt.WorkspaceProfiles = p
}

func (a *ApplicationSettings) SetUpdater(u *updater.Manager) {
	a.mu.Lock()
	a.updater = u
	a.mu.Unlock()
}

func (a *ApplicationSettings) UpdatePreferences() updater.Preferences {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.current.UpdatePrefs()
}

// EnableBrowserLogin is called before serving, from local deployment config.
// It is deliberately not mutable via chat or the remote settings form.
func (a *ApplicationSettings) EnableBrowserLogin(ctx context.Context, exe, entry, read, selector, path, data string, shared *browser.Manager, opt *tasks.Options) error {
	site, ok := sites.LoginEntry(entry)
	if !ok {
		return errors.New("无效的人工登录入口")
	}
	if path != "" || data != "" {
		if read != "" || !sites.LoginReadSelector(selector) || !sites.LoginReadPrefix(path) || (data != "" && !sites.LoginReadPrefix(data)) {
			return errors.New("无效的动态登录续跑范围")
		}
	} else if read != "" || selector != "" {
		readSite, ok := sites.LoginRead(site.URL, read)
		if !ok || !sites.LoginReadSelector(selector) {
			return errors.New("无效的人工登录续跑范围")
		}
		read = readSite.URL
	}
	proxy, stop, err := fixture.StartPublicWeb(site.Name)
	if err != nil {
		return err
	}
	profiles, err := browser.NewLoginProfiles(ctx, a.dir, exe, proxy, site.Name, shared)
	if err != nil {
		stop()
		return err
	}
	context.AfterFunc(ctx, stop)
	a.loginProfiles, a.loginURL = profiles, site.URL
	a.loginRead, a.loginText = read, selector
	a.loginPath, a.loginJSON = path, data
	opt.LoginProfiles, opt.LoginURL = profiles, site.URL
	opt.LoginReadURL, opt.LoginReadSelector = read, selector
	opt.LoginReadPath, opt.LoginReadJSON = path, data
	return nil
}

const (
	desktopUnavailable  = "已配置的隔离编辑器当前不可用。"
	settingsUnavailable = "无法读取已保存的应用设置，请重新配置模型 API 和其他所需设置。"
)

func NewApplicationSettings(db *store.Store, dir, origin string, initial appsettings.Settings, profiles *browser.Profiles) (*ApplicationSettings, tasks.Options, error) {
	skills, err := skill.NewStore(dir)
	if err != nil {
		return nil, tasks.Options{}, fmt.Errorf("初始化 Skill 存储目录失败：%w", err)
	}
	a := &ApplicationSettings{db: db, vault: appsettings.NewVault(db, dir), skills: skills, origin: origin, dir: dir, profiles: profiles, systemLog: systemlog.New(dir)}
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
	active := saved
	// A removed Linux image/Podman, or a restored backup now served only on
	// loopback, must not lock the administrator out of the Web settings.
	if !strings.HasPrefix(origin, "https://") && active.GitHubRepo != "" {
		active.GitHubRepo, active.GitHubBot, active.GitHubSecret = "", "", ""
	}
	opt, hook, err := a.options(active)
	if err != nil {
		return nil, tasks.Options{}, err
	}
	if err := configureDesktop(&opt, saved.DesktopImage); err != nil {
		a.notice = desktopUnavailable
	}
	if err := a.systemLog.Configure(saved.SystemLogEnabled(), nil); err != nil {
		slog.Warn("无法开启系统日志", "error", err)
	}
	a.activate(saved, hook)
	return a, opt, nil
}

func (a *ApplicationSettings) activate(s appsettings.Settings, hook *GitHubHook) {
	a.current = s
	a.hook.Store(hook)
}

func configuredModel(m *appsettings.Model, providerID, providerName string) (model.ToolCallingChatModel, error) {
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
		ContextTokens: m.ContextTokens, ReasoningEffort: m.Effort, Timeout: 150 * time.Second}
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

func (a *ApplicationSettings) options(s appsettings.Settings) (tasks.Options, *GitHubHook, error) {
	var opt tasks.Options
	vaultCopy := a.vault
	opt.Vault = &vaultCopy
	opt.WebsiteVault = a.websiteVault
	var err error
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
				}, p.ID, p.Name)
				if err != nil {
					label := p.Name
					if label == "" {
						label = p.ID
					}
					return opt, nil, fmt.Errorf("提供商 %s：%w", label, err)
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
	if opt.FixtureModel, err = configuredModel(s.Diagnostic, "", "诊断模型"); err != nil {
		return opt, nil, fmt.Errorf("诊断模型：%w", err)
	}
	if s.GitHubLogin {
		opt.Profiles = a.profiles
	}
	opt.LoginProfiles, opt.LoginURL = a.loginProfiles, a.loginURL
	opt.WorkspaceProfiles = a.workspaceProfiles
	opt.LoginReadURL, opt.LoginReadSelector = a.loginRead, a.loginText
	opt.LoginReadPath, opt.LoginReadJSON = a.loginPath, a.loginJSON
	if s.Patches {
		opt.Workspace = a.dir
	}
	opt.Skills = a.skills
	opt.MCPCatalog = a
	if s.XAccount != "" {
		if len(s.XToken) > 2048 {
			return opt, nil, errors.New("X 访问令牌过长")
		}
		if opt.X, err = xpost.New(s.XAccount, s.XToken); err != nil {
			return opt, nil, err
		}
	}
	var hook *GitHubHook
	if s.GitHubRepo != "" || s.GitHubBot != "" {
		if len(s.GitHubSecret) > 2048 || opt.ProductionModel == nil {
			return opt, nil, errors.New("GitHub 事件需要启用对话模型以及有效的签名密钥")
		}
		if hook, err = NewGitHubHook(s.GitHubRepo, s.GitHubBot, s.GitHubSecret, a.origin); err != nil {
			return opt, nil, err
		}
		if err = a.db.BotExists(s.GitHubBot); err != nil {
			return opt, nil, errors.New("GitHub 事件接收 Bot 不存在")
		}
	}
	return opt, hook, nil
}

func configureDesktop(opt *tasks.Options, image string) error {
	if image == "" {
		return nil
	}
	if opt.ProductionModel == nil {
		return errors.New("隔离编辑器需要先启用对话模型")
	}
	var err error
	opt.Desktop, err = desktop.New(image)
	return err
}

func keepModelSecret(next, current *appsettings.Model) {
	if next == nil {
		return
	}
	next.Endpoint, next.Name, next.Key = strings.TrimSpace(next.Endpoint), strings.TrimSpace(next.Name), strings.TrimSpace(next.Key)
	// Do not forward a previously saved credential to a newly entered URL.
	if next.Key == "" && current != nil && next.Endpoint == current.Endpoint {
		next.Key = current.Key
	}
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
	if decode(w, r, &in) != nil {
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
	if decodeLimit(w, r, &in, 64<<10) != nil {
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
			Settings           appsettings.Settings `json:"settings"`
			Session            map[string]any       `json:"session"`
			HTTPS              bool                 `json:"https"`
			Linux              bool                 `json:"linux"`
			AutoStartSupported bool                 `json:"auto_start_supported"`
			Notice             string               `json:"notice,omitempty"`
		}{s.current.Public(), a.sessionInfo(info.csrf), strings.HasPrefix(a.origin, "https://"), runtime.GOOS == "linux", s.autoStart != nil, s.notice})
	}
	if r.Method == http.MethodGet {
		respond()
		return
	}
	var next appsettings.Settings
	if decodeLimit(w, r, &next, 256<<10) != nil {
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
	if err := a.normalizeProviders(&next, old); err != nil {
		a.problem(w, r, 400, "invalid_settings", err.Error(), nil)
		return
	}
	if err := a.normalizeMCPServers(&next, old); err != nil {
		a.problem(w, r, 400, "invalid_settings", err.Error(), nil)
		return
	}
	keepModelSecret(next.Diagnostic, old.Diagnostic)
	next.XAccount, next.XToken = strings.TrimSpace(next.XAccount), strings.TrimSpace(next.XToken)
	if next.XAccount == "" {
		next.XToken = ""
	} else if next.XAccount == old.XAccount && next.XToken == "" {
		next.XToken = old.XToken
	}
	next.GitHubRepo, next.GitHubBot = strings.TrimSpace(next.GitHubRepo), strings.TrimSpace(next.GitHubBot)
	if next.GitHubRepo == "" && next.GitHubBot == "" {
		next.GitHubSecret = ""
	} else if next.GitHubRepo == old.GitHubRepo && next.GitHubSecret == "" {
		next.GitHubSecret = old.GitHubSecret
	}
	next.DesktopImage = strings.TrimSpace(next.DesktopImage)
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
	if !strings.HasPrefix(a.origin, "https://") {
		// Keep disabled HTTPS-only settings on a loopback restore, but don't
		// accept a new Webhook configuration over plain HTTP.
		if next.GitHubRepo != old.GitHubRepo || next.GitHubBot != old.GitHubBot || next.GitHubSecret != old.GitHubSecret {
			a.problem(w, r, 400, "invalid_settings", "GitHub 推送事件需要 HTTPS", nil)
			return
		}
	}
	active := next
	if !strings.HasPrefix(a.origin, "https://") {
		active.GitHubRepo, active.GitHubBot, active.GitHubSecret = "", "", ""
	}
	opt, hook, err := s.options(active)
	if err != nil {
		a.problem(w, r, 400, "invalid_settings", err.Error(), nil)
		return
	}
	// A legacy image that is unavailable must not block saving the model.
	notice := ""
	if err := configureDesktop(&opt, next.DesktopImage); err != nil {
		if next.DesktopImage != old.DesktopImage {
			a.problem(w, r, 400, "invalid_settings", err.Error(), nil)
			return
		}
		notice = desktopUnavailable
	}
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
		s.activate(next, hook)
		s.notice = notice
		return nil
	}); err != nil {
		switch {
		case errors.Is(err, errAutoStartUnavailable):
			a.problem(w, r, 400, "auto_start_unavailable", errAutoStartUnavailable.Error(), nil)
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
