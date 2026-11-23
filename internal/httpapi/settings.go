package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"bothub/internal/appsettings"
	"bothub/internal/browser"
	"bothub/internal/desktop"
	"bothub/internal/fixture"
	"bothub/internal/provider"
	"bothub/internal/sites"
	"bothub/internal/store"
	"bothub/internal/tasks"
	"bothub/internal/xpost"
	"github.com/cloudwego/eino/components/model"
)

type ApplicationSettings struct {
	mu                sync.Mutex
	vault             appsettings.Vault
	db                *store.Store
	origin, dir       string
	current           appsettings.Settings
	hook              atomic.Pointer[GitHubHook]
	profiles          *browser.Profiles
	loginProfiles     *browser.Profiles
	workspaceProfiles *browser.Profiles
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

const desktopUnavailable = "已配置的隔离编辑器当前不可用。"

func NewApplicationSettings(db *store.Store, dir, origin string, initial appsettings.Settings, profiles *browser.Profiles) (*ApplicationSettings, tasks.Options, error) {
	a := &ApplicationSettings{db: db, vault: appsettings.NewVault(db, dir), origin: origin, dir: dir, profiles: profiles}
	saved, exists, err := a.vault.Load()
	if err != nil {
		return nil, tasks.Options{}, fmt.Errorf("读取本机应用设置失败：%w", err)
	}
	if !exists {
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
	a.activate(saved, hook)
	return a, opt, nil
}

func (a *ApplicationSettings) activate(s appsettings.Settings, hook *GitHubHook) {
	a.current = s
	a.hook.Store(hook)
}

func configuredModel(m *appsettings.Model) (model.ToolCallingChatModel, error) {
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
	cfg := provider.Config{Endpoint: m.Endpoint, Model: m.Name, Protocol: protocol, APIKey: m.Key, Timeout: 45 * time.Second, IncludeEncryptedReasoning: m.Reason, ContextTokens: m.ContextTokens, ReasoningEffort: m.Effort}
	if protocol == "chat_completions" {
		return provider.NewChatCompletions(cfg)
	}
	return provider.NewResponses(cfg)
}

func (a *ApplicationSettings) options(s appsettings.Settings) (tasks.Options, *GitHubHook, error) {
	var opt tasks.Options
	var err error
	if opt.ProductionModel, err = configuredModel(s.Model); err != nil {
		return opt, nil, fmt.Errorf("对话模型：%w", err)
	}
	if opt.FixtureModel, err = configuredModel(s.Diagnostic); err != nil {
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

func (a *API) appSettings(w http.ResponseWriter, r *http.Request, info authInfo) {
	s := a.settings
	s.mu.Lock()
	defer s.mu.Unlock()
	respond := func() {
		jsonOut(w, 200, struct {
			Settings appsettings.Settings `json:"settings"`
			Session  map[string]any       `json:"session"`
			HTTPS    bool                 `json:"https"`
			Linux    bool                 `json:"linux"`
			Notice   string               `json:"notice,omitempty"`
		}{s.current.Public(), a.sessionInfo(info.csrf), strings.HasPrefix(a.origin, "https://"), runtime.GOOS == "linux", s.notice})
	}
	if r.Method == http.MethodGet {
		respond()
		return
	}
	var next appsettings.Settings
	if decode(w, r, &next) != nil {
		a.problem(w, r, 400, "invalid_request", "应用设置格式无效", nil)
		return
	}
	old := s.current
	if next.Revision != old.Revision {
		a.problem(w, r, 409, "settings_changed", "设置已在另一窗口更改，请重新打开后编辑", nil)
		return
	}
	if next.Model != nil {
		endpoint, err := provider.NormalizeEndpoint(next.Model.Endpoint, next.Model.Protocol)
		if err != nil {
			a.problem(w, r, 400, "invalid_settings", "对话模型："+err.Error(), nil)
			return
		}
		next.Model.Endpoint = endpoint
		if len(next.Model.Models) > 32 {
			a.problem(w, r, 400, "invalid_settings", "模型列表最多 32 项", nil)
			return
		}
		seen := map[string]bool{}
		for i, name := range next.Model.Models {
			name = strings.TrimSpace(name)
			if !validText(name, 256) || seen[name] {
				a.problem(w, r, 400, "invalid_settings", "模型列表包含无效或重复的 ID", nil)
				return
			}
			next.Model.Models[i], seen[name] = name, true
		}
		if len(seen) > 0 && !seen[strings.TrimSpace(next.Model.Name)] {
			a.problem(w, r, 400, "invalid_settings", "当前模型必须在模型列表中", nil)
			return
		}
	}
	keepModelSecret(next.Model, old.Model)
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
	if next.PreviewProxy == "" {
		next.PreviewProxy = old.PreviewProxy // retained for backup/rollback only
	}
	next.Browse = next.Browse || old.Browse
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
		if err := s.vault.Save(next, next.XAccount != old.XAccount || next.XToken != old.XToken); err != nil {
			return err
		}
		s.activate(next, hook)
		s.notice = notice
		return nil
	}); err != nil {
		a.problem(w, r, 500, "storage_error", "无法保存应用设置", nil)
		return
	}
	respond()
}
