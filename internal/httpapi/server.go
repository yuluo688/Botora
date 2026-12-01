package httpapi

import (
	"embed"
	"io/fs"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"botora/internal/store"
	"botora/internal/tasks"
	"botora/internal/updater"
)

//go:embed all:ui
var assets embed.FS

const cookie = "botora_session"

type API struct {
	db            *store.Store
	tasks         *tasks.Service
	origin        string
	loginMu       sync.Mutex
	loginAttempts map[netip.Addr]time.Time
	loginSlots    chan struct{}
	loginIPHeader string
	passwordMu    sync.Mutex
	nextChange    time.Time
	setupToken    string
	settings      *ApplicationSettings
	updater       *updater.Manager
}

func New(db *store.Store, svc *tasks.Service, origin string) http.Handler {
	return NewWithHook(db, svc, origin, nil)
}

func NewWithHook(db *store.Store, svc *tasks.Service, origin string, hook *GitHubHook) http.Handler {
	return newAPI(&API{db: db, tasks: svc, origin: origin}, hook)
}

func NewApplication(db *store.Store, svc *tasks.Service, origin, setupToken string, settings *ApplicationSettings, options ...ApplicationOptions) http.Handler {
	var upd *updater.Manager
	if settings != nil {
		settings.mu.Lock()
		upd = settings.updater
		settings.mu.Unlock()
	}
	a := &API{db: db, tasks: svc, origin: origin, setupToken: setupToken, settings: settings, updater: upd}
	if len(options) > 0 {
		a.loginIPHeader = options[0].LoginClientIPHeader
	}
	return newAPI(a, nil)
}

type ApplicationOptions struct {
	LoginClientIPHeader string
}

func newAPI(a *API, hook *GitHubHook) http.Handler {
	a.loginAttempts = make(map[netip.Addr]time.Time)
	a.loginSlots = make(chan struct{}, 2)
	m := http.NewServeMux()
	a.authRoutes(m)
	a.botChatRoutes(m)
	a.workspaceRoutes(m)
	a.groupAndTaskRoutes(m)
	a.workflowRoutes(m)
	a.settingsRoutes(m, hook)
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
		w.Header().Set("Content-Security-Policy", "default-src 'self'; img-src 'self' blob: data:; connect-src 'self'; style-src 'self'; object-src 'none'; frame-ancestors 'none'; base-uri 'none'")
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/" {
			w.Header().Set("Cache-Control", "no-store")
		} else if strings.HasPrefix(r.URL.Path, "/assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		m.ServeHTTP(w, r)
	})
}

func (a *API) authRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /api/session", a.login)
	m.HandleFunc("GET /api/session", a.auth(a.session))
	m.HandleFunc("DELETE /api/session", a.auth(a.logout))
	m.HandleFunc("GET /api/setup", a.setupStatus)
	m.HandleFunc("POST /api/setup", a.setup)
	m.HandleFunc("PUT /api/password", a.auth(a.changePassword))
}

func (a *API) botChatRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /api/bots", a.auth(a.bots))
	m.HandleFunc("POST /api/bots", a.auth(a.createBot))
	m.HandleFunc("PATCH /api/bots/{bot}", a.auth(a.updateBot))
	m.HandleFunc("PATCH /api/bots/{bot}/ui", a.auth(a.botUI))
	m.HandleFunc("DELETE /api/bots/{bot}", a.auth(a.archiveBot))
	m.HandleFunc("DELETE /api/bots/{bot}/messages/{task}/{role}", a.auth(a.deleteChatMessage))
	m.HandleFunc("GET /api/bots/{bot}/conversation", a.auth(a.conversation))
	m.HandleFunc("GET /api/bots/{bot}/tasks", a.auth(a.botHistory))
	m.HandleFunc("POST /api/bots/{bot}/messages", a.auth(a.submitMessage))
	m.HandleFunc("POST /api/bots/{bot}/tasks", a.auth(a.submit))
	m.HandleFunc("POST /api/chat-images", a.auth(a.uploadChatImage))
	m.HandleFunc("GET /api/chat-images/{id}", a.auth(a.getChatImage))
	m.HandleFunc("POST /api/chat-files", a.auth(a.uploadChatFile))
	m.HandleFunc("GET /api/chat-files/{id}", a.auth(a.getChatFile))
}

func (a *API) workspaceRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /api/bots/{bot}/workspace", a.auth(a.workspace))
	m.HandleFunc("POST /api/bots/{bot}/workspace/login", a.auth(a.browserLogin))
	m.HandleFunc("POST /api/bots/{bot}/workspace/takeover", a.auth(a.action("takeover")))
	m.HandleFunc("POST /api/bots/{bot}/workspace/release", a.auth(a.action("release")))
	m.HandleFunc("POST /api/bots/{bot}/workspace/authorize-login-read", a.auth(a.action("authorize-login-read")))
	m.HandleFunc("POST /api/bots/{bot}/workspace/restore", a.auth(a.restoreWorkspace))
	m.HandleFunc("GET /api/bots/{bot}/workspace/control", a.auth(a.control))
	m.HandleFunc("GET /api/files", a.auth(a.allWorkspaceFiles))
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
	m.HandleFunc("POST /api/groups", a.auth(a.createGroup))
	m.HandleFunc("PATCH /api/groups/{group}", a.auth(a.updateGroup))
	m.HandleFunc("PATCH /api/groups/{group}/ui", a.auth(a.groupUI))
	m.HandleFunc("DELETE /api/groups/{group}", a.auth(a.archiveGroup))
	m.HandleFunc("GET /api/groups/{group}/conversation", a.auth(a.groupConversation))
	m.HandleFunc("POST /api/groups/{group}/messages", a.auth(a.submitGroupMessage))
	m.HandleFunc("POST /api/groups/{group}/stop", a.auth(a.stopGroupRun))
	m.HandleFunc("POST /api/groups/{group}/continue", a.auth(a.continueGroupRun))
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

func (a *API) settingsRoutes(m *http.ServeMux, hook *GitHubHook) {
	if a.settings != nil {
		m.HandleFunc("GET /api/settings", a.auth(a.appSettings))
		m.HandleFunc("PUT /api/settings", a.auth(a.appSettings))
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
		m.HandleFunc("POST /api/settings/mcp/test", a.auth(a.testMCPServer))
		m.HandleFunc("GET /api/skills", a.auth(a.listSkills))
		m.HandleFunc("POST /api/skills", a.auth(a.saveSkill))
		m.HandleFunc("PUT /api/skills/{id}", a.auth(a.saveSkill))
		m.HandleFunc("DELETE /api/skills/{id}", a.auth(a.deleteSkill))
		a.skillDraftRoutes(m)
		m.HandleFunc("POST /api/hooks/github", func(w http.ResponseWriter, r *http.Request) {
			hook := a.settings.hook.Load()
			if hook == nil {
				a.problem(w, r, 404, "not_found", "GitHub 触发未启用", nil)
				return
			}
			a.github(hook)(w, r)
		})
	} else if hook != nil {
		m.HandleFunc("POST /api/hooks/github", a.github(hook))
	}
}
