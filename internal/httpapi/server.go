package httpapi

import (
	"embed"
	"io/fs"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"botora/internal/appsettings"
	"botora/internal/i18n"
	"botora/internal/store"
	"botora/internal/tailscale"
	"botora/internal/tasks"
	"botora/internal/updater"
)

//go:embed all:ui
var assets embed.FS

const cookie = "botora_session"

type API struct {
	db               *store.Store
	tasks            *tasks.Service
	origin           string
	originMu         sync.RWMutex
	baseOrigins      []string
	dynamicOrigins   []string
	allowedOriginSet map[string]struct{}
	loginMu          sync.Mutex
	loginAttempts    map[netip.Addr]time.Time
	loginSlots       chan struct{}
	loginIPHeader    string
	passwordMu       sync.Mutex
	nextChange       time.Time
	setupToken       string
	settings         *ApplicationSettings
	updater          *updater.Manager
	access           accessRuntime
	onLocaleChange   func(i18n.Locale)
}

func NewApplication(db *store.Store, svc *tasks.Service, origin, setupToken string, settings *ApplicationSettings, options ...ApplicationOptions) http.Handler {
	var upd *updater.Manager
	var tsMgr *tailscale.Manager
	if settings != nil {
		settings.mu.Lock()
		upd = settings.updater
		tsMgr = settings.tailscale
		settings.mu.Unlock()
	}
	a := &API{db: db, tasks: svc, origin: origin, setupToken: setupToken, settings: settings, updater: upd}
	var extraOrigins []string
	if len(options) > 0 {
		a.loginIPHeader = options[0].LoginClientIPHeader
		extraOrigins = options[0].AllowedOrigins
		if options[0].Tailscale != nil {
			tsMgr = options[0].Tailscale
		}
		a.access.server = options[0].Server
		a.access.startupTS = options[0].StartupTailscale
		a.access.startupAccess = options[0].StartupRemoteAccess
		a.onLocaleChange = options[0].OnLocaleChange
	}
	base := make([]string, 0, 1+len(extraOrigins))
	if origin != "" {
		if norm, err := tailscale.NormalizeOrigin(origin); err == nil {
			base = append(base, norm)
		} else {
			base = append(base, origin)
		}
	}
	for _, raw := range extraOrigins {
		if norm, err := tailscale.NormalizeOrigin(raw); err == nil {
			base = append(base, norm)
		}
	}
	if a.access.server != nil {
		base = append(base, localAccessOrigins(a.access.server.Addr)...)
	}
	a.baseOrigins = tailscale.DedupeStrings(base)
	a.rebuildOrigins()
	if tsMgr != nil {
		tsMgr.SetOnChange(func(snap tailscale.RuntimeSnapshot) {
			a.setDynamicOrigins(snap.AllowedOrigins)
			if a.settings != nil {
				a.settings.SetTailscaleRuntime(snap)
			}
		})
	}
	handler := newAPI(a)
	if a.access.server != nil {
		a.access.server.Handler = handler
		a.startRemoteAccess()
		if tsMgr != nil {
			tsMgr.SetHandler(handler)
			tsMgr.ApplyStartup(a.activeTailscale(a.settings.current))
		}
	}
	return handler
}

type ApplicationOptions struct {
	LoginClientIPHeader string
	AllowedOrigins      []string
	Tailscale           *tailscale.Manager
	StartupTailscale    *tailscale.Config
	StartupRemoteAccess *appsettings.RemoteAccess
	Server              *http.Server
	OnLocaleChange      func(i18n.Locale)
}

func (a *API) rebuildOrigins() {
	set := make(map[string]struct{})
	policy := a.access.config
	for _, origins := range [][]string{a.baseOrigins, a.dynamicOrigins, policy.AllowedOrigins()} {
		for _, origin := range origins {
			if origin == "" || ((policy.LocalOnly || (policy.RequireHTTPS && strings.HasPrefix(origin, "http://"))) && !loopbackOrigin(origin)) {
				continue
			}
			set[origin] = struct{}{}
		}
	}
	a.allowedOriginSet = set
}

func (a *API) setDynamicOrigins(origins []string) {
	a.originMu.Lock()
	a.dynamicOrigins = append([]string(nil), origins...)
	a.rebuildOrigins()
	a.originMu.Unlock()
}

func (a *API) isAllowedOrigin(raw string) bool {
	if raw == "" {
		return false
	}
	a.originMu.RLock()
	_, ok := a.allowedOriginSet[raw]
	a.originMu.RUnlock()
	if ok {
		return true
	}
	if norm, err := tailscale.NormalizeOrigin(raw); err == nil && norm != raw {
		a.originMu.RLock()
		_, ok = a.allowedOriginSet[norm]
		a.originMu.RUnlock()
		return ok
	}
	return false
}

func (a *API) isAllowedRequestOrigin(r *http.Request) bool {
	a.originMu.RLock()
	unlistedHosts := a.access.unlistedHosts
	a.originMu.RUnlock()
	raw := r.Header.Get("Origin")
	if !unlistedHosts {
		return a.isAllowedOrigin(raw)
	}
	origin, err := tailscale.NormalizeOrigin(raw)
	return err == nil && origin == a.requestOrigin(r)
}

func (a *API) isHTTPSRequest(r *http.Request) bool {
	if r == nil {
		return strings.HasPrefix(a.origin, "https:")
	}
	if r.TLS != nil {
		return true
	}
	return !tailscale.IsTSNetRequest(r) && loopbackPeer(r) &&
		strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func (a *API) isDirectLoopbackHTTP(r *http.Request) bool {
	if r == nil || r.TLS != nil || !unproxiedLoopback(r) || !strings.HasPrefix(a.origin, "http://") {
		return false
	}
	origin := a.requestOrigin(r)
	return loopbackOrigin(origin) && a.isAllowedOrigin(origin)
}

func newAPI(a *API) http.Handler {
	a.loginAttempts = make(map[netip.Addr]time.Time)
	a.loginSlots = make(chan struct{}, 2)
	m := http.NewServeMux()
	a.authRoutes(m)
	a.botChatRoutes(m)
	a.workspaceRoutes(m)
	a.groupAndTaskRoutes(m)
	a.workflowRoutes(m)
	a.settingsRoutes(m)
	m.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		a.problem(w, r, 404, "not_found", "接口不存在", nil)
	})
	if _, err := fs.Stat(assets, "ui/dist/index.html"); err != nil {
		m.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "Vue 面板尚未构建：请在 web 目录运行 npm ci 和 npm run build，再重新编译 Go。", 503)
		})
	} else {
		ui, _ := fs.Sub(assets, "ui/dist")
		m.Handle("/", http.FileServerFS(ui))
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' blob: data:; media-src 'self' blob:; connect-src 'self'; style-src 'self'; object-src 'none'; frame-ancestors 'none'; base-uri 'none'")
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/" {
			w.Header().Set("Cache-Control", "no-store")
		} else if strings.HasPrefix(r.URL.Path, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		if a.access.server != nil {
			a.serveWithAccessPolicy(w, r, m)
		} else {
			m.ServeHTTP(w, r)
		}
	})
}

func (a *API) authRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /api/session", a.login)
	m.HandleFunc("GET /api/session", a.auth(a.session))
	m.HandleFunc("DELETE /api/session", a.auth(a.logout))
	m.HandleFunc("GET /api/limits", a.auth(a.getLimits))
	m.HandleFunc("GET /api/setup", a.setupStatus)
	m.HandleFunc("POST /api/setup", a.setup)
	m.HandleFunc("PUT /api/password", a.auth(a.changePassword))
	m.HandleFunc("PUT /api/locale", a.auth(a.updateLocale))
}

func (a *API) botChatRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /api/bots", a.auth(a.bots))
	m.HandleFunc("PUT /api/bots/order", a.auth(a.reorderBots))
	m.HandleFunc("POST /api/bots", a.auth(a.createBot))
	m.HandleFunc("PATCH /api/bots/{bot}", a.auth(a.updateBot))
	m.HandleFunc("PATCH /api/bots/{bot}/ui", a.auth(a.botUI))
	m.HandleFunc("DELETE /api/bots/{bot}", a.auth(a.archiveBot))
	m.HandleFunc("DELETE /api/bots/{bot}/messages/{task}/queued", a.auth(a.deleteQueuedChatMessage))
	m.HandleFunc("DELETE /api/bots/{bot}/messages/{task}/{role}", a.auth(a.deleteChatMessage))
	m.HandleFunc("POST /api/bots/{bot}/messages/{task}/regenerate", a.auth(a.regenerateChatMessage))
	m.HandleFunc("POST /api/bots/{bot}/messages/{task}/send-now", a.auth(a.sendQueuedMessageNow))
	m.HandleFunc("POST /api/bots/{bot}/messages/{task}/dequeue", a.auth(a.dequeueChatMessage))
	m.HandleFunc("GET /api/bots/{bot}/conversation", a.auth(a.conversation))
	m.HandleFunc("GET /api/bots/{bot}/tasks", a.auth(a.botHistory))
	m.HandleFunc("POST /api/bots/{bot}/messages", a.auth(a.submitMessage))
	m.HandleFunc("POST /api/chat-images", a.auth(a.uploadChatImage))
	m.HandleFunc("GET /api/chat-images/{id}", a.auth(a.getChatImage))
	m.HandleFunc("POST /api/avatars", a.auth(a.uploadAvatarImage))
	m.HandleFunc("GET /api/avatars/{id}", a.auth(a.getAvatarImage))
	m.HandleFunc("POST /api/chat-files", a.auth(a.uploadChatFile))
	m.HandleFunc("GET /api/chat-files/{id}", a.auth(a.getChatFile))
}

func (a *API) workspaceRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /api/bots/{bot}/workspace", a.auth(a.workspace))
	m.HandleFunc("POST /api/bots/{bot}/workspace/takeover", a.auth(a.action("takeover")))
	m.HandleFunc("POST /api/bots/{bot}/workspace/release", a.auth(a.action("release")))
	m.HandleFunc("POST /api/bots/{bot}/workspace/restore", a.auth(a.restoreWorkspace))
	m.HandleFunc("GET /api/bots/{bot}/workspace/control", a.auth(a.control))
	m.HandleFunc("GET /api/all-files", a.auth(a.allUnifiedFiles))
	m.HandleFunc("GET /api/bots/{bot}/files", a.auth(a.workspaceFiles))
	m.HandleFunc("POST /api/bots/{bot}/files", a.auth(a.uploadWorkspaceFile))
	m.HandleFunc("POST /api/bots/{bot}/files/directories", a.auth(a.createWorkspaceDirectory))
	m.HandleFunc("GET /api/bots/{bot}/files/text", a.auth(a.readWorkspaceText))
	m.HandleFunc("POST /api/bots/{bot}/files/text-copy", a.auth(a.saveWorkspaceTextCopy))
	m.HandleFunc("GET /api/bots/{bot}/files/download", a.auth(a.workspaceFileDownload))
}

func (a *API) groupAndTaskRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /api/tasks/{id}", a.auth(a.task))
	m.HandleFunc("GET /api/tasks/{id}/screen", a.auth(a.screen))
	m.HandleFunc("GET /api/bots/{bot}/tasks/{id}/screenshot", a.auth(a.publicScreenshot))
	m.HandleFunc("GET /api/bots/{bot}/tasks/{id}/attachment", a.auth(a.chatAttachment))
	m.HandleFunc("GET /api/bots/{bot}/tasks/{id}/attachments/{index}", a.auth(a.chatAttachmentIndexed))
	m.HandleFunc("GET /api/groups", a.auth(a.groups))
	m.HandleFunc("PUT /api/groups/order", a.auth(a.reorderGroups))
	m.HandleFunc("POST /api/groups", a.auth(a.createGroup))
	m.HandleFunc("PATCH /api/groups/{group}", a.auth(a.updateGroup))
	m.HandleFunc("PATCH /api/groups/{group}/ui", a.auth(a.groupUI))
	m.HandleFunc("DELETE /api/groups/{group}", a.auth(a.archiveGroup))
	m.HandleFunc("GET /api/groups/{group}/conversation", a.auth(a.groupConversation))
	m.HandleFunc("POST /api/groups/{group}/messages", a.auth(a.submitGroupMessage))
	m.HandleFunc("POST /api/groups/{group}/stop", a.auth(a.stopGroupRun))
	m.HandleFunc("POST /api/groups/{group}/continue", a.auth(a.continueGroupRun))
	m.HandleFunc("POST /api/groups/{group}/messages/{msg}/send-now", a.auth(a.sendQueuedGroupMessageNow))
	m.HandleFunc("POST /api/groups/{group}/messages/{msg}/dequeue", a.auth(a.dequeueGroupMessage))
	m.HandleFunc("DELETE /api/groups/{group}/messages/{msg}/queued", a.auth(a.deleteQueuedGroupMessage))
	m.HandleFunc("DELETE /api/groups/{group}/messages/{msg}", a.auth(a.deleteGroupMessage))
	m.HandleFunc("POST /api/tasks/{id}/cancel", a.auth(a.action("cancel")))
	m.HandleFunc("POST /api/tasks/{id}/input", a.auth(a.submitTaskInput))
	m.HandleFunc("POST /api/tasks/{id}/takeover", a.auth(a.action("takeover")))
	m.HandleFunc("POST /api/tasks/{id}/release", a.auth(a.action("release")))
	m.HandleFunc("GET /api/tasks/{id}/control", a.auth(a.control))
	m.HandleFunc("GET /api/events", a.auth(a.events))
	m.HandleFunc("GET /api/runtime", a.auth(a.runtime))
	m.HandleFunc("GET /api/token-usage", a.auth(a.tokenUsage))
	m.HandleFunc("GET /api/system/update", a.auth(a.systemUpdateStatus))
	m.HandleFunc("POST /api/system/update/check", a.auth(a.systemUpdateCheck))
	m.HandleFunc("POST /api/system/update/download", a.auth(a.systemUpdateDownload))
	m.HandleFunc("POST /api/system/update/apply", a.auth(a.systemUpdateApply))
	m.HandleFunc("DELETE /api/system/update/apply", a.auth(a.systemUpdateCancelWait))
}

func (a *API) settingsRoutes(m *http.ServeMux) {
	if a.settings != nil {
		m.HandleFunc("GET /api/settings", a.auth(a.appSettings))
		m.HandleFunc("PUT /api/settings", a.auth(a.appSettings))
		m.HandleFunc("GET /api/settings/tailscale", a.auth(a.tailscaleStatus))
		m.HandleFunc("POST /api/settings/tailscale/logout", a.auth(a.tailscaleLogout))
		m.HandleFunc("GET /api/settings/system-log", a.auth(a.downloadSystemLog))
		m.HandleFunc("GET /api/settings/password-vault", a.auth(a.websiteLogins))
		m.HandleFunc("POST /api/settings/password-vault", a.auth(a.saveWebsiteLogin))
		m.HandleFunc("PUT /api/settings/password-vault/{id}", a.auth(a.saveWebsiteLogin))
		m.HandleFunc("DELETE /api/settings/password-vault/{id}", a.auth(a.deleteWebsiteLogin))
		m.HandleFunc("GET /api/settings/password-vault/personal", a.auth(a.personalVaultEntries))
		m.HandleFunc("POST /api/settings/password-vault/personal", a.auth(a.savePersonalVaultEntry))
		m.HandleFunc("GET /api/settings/password-vault/personal/{id}", a.auth(a.personalVaultEntry))
		m.HandleFunc("PUT /api/settings/password-vault/personal/{id}", a.auth(a.savePersonalVaultEntry))
		m.HandleFunc("DELETE /api/settings/password-vault/personal/{id}", a.auth(a.deletePersonalVaultEntry))
		m.HandleFunc("POST /api/settings/provider/test", a.auth(a.testProvider))
		m.HandleFunc("GET /api/settings/chatgpt-oauth", a.auth(a.chatgptOAuthState))
		m.HandleFunc("POST /api/settings/chatgpt-oauth/welcome-ack", a.auth(a.chatgptOAuthWelcomeAck))
		m.HandleFunc("POST /api/settings/chatgpt-oauth/flows", a.auth(a.chatgptOAuthStartFlow))
		m.HandleFunc("GET /api/settings/chatgpt-oauth/flows/{id}", a.auth(a.chatgptOAuthFlowStatus))
		m.HandleFunc("POST /api/settings/chatgpt-oauth/flows/{id}/callback", a.auth(a.chatgptOAuthCompleteFlowCallback))
		m.HandleFunc("DELETE /api/settings/chatgpt-oauth/flows/{id}", a.auth(a.chatgptOAuthCancelFlow))
		m.HandleFunc("POST /api/settings/chatgpt-oauth/accounts/{id}/models", a.auth(a.chatgptOAuthDiscoverModels))
		m.HandleFunc("PATCH /api/settings/chatgpt-oauth/accounts/{id}", a.auth(a.chatgptOAuthRenameAccount))
		m.HandleFunc("POST /api/settings/chatgpt-oauth/accounts/{id}/logout", a.auth(a.chatgptOAuthLogoutAccount))
		m.HandleFunc("DELETE /api/settings/chatgpt-oauth/accounts/{id}", a.auth(a.chatgptOAuthRemoveAccount))
		m.HandleFunc("POST /api/settings/mcp/test", a.auth(a.testMCPServer))
		m.HandleFunc("GET /api/skills", a.auth(a.listSkills))
		m.HandleFunc("POST /api/skills", a.auth(a.saveSkill))
		m.HandleFunc("PUT /api/skills/{id}", a.auth(a.saveSkill))
		m.HandleFunc("DELETE /api/skills/{id}", a.auth(a.deleteSkill))
		a.skillDraftRoutes(m)
	}
}
