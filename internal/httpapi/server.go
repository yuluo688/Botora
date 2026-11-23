package httpapi

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"bothub/internal/browser"
	"bothub/internal/store"
	"bothub/internal/tasks"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"golang.org/x/crypto/bcrypt"
)

//go:embed all:ui
var assets embed.FS

const cookie = "bothub_session"

type API struct {
	db         *store.Store
	tasks      *tasks.Service
	origin     string
	loginMu    sync.Mutex
	nextLogin  time.Time
	passwordMu sync.Mutex
	nextChange time.Time
	setupToken string
	settings   *ApplicationSettings
}

func New(db *store.Store, svc *tasks.Service, origin string) http.Handler {
	return NewWithHook(db, svc, origin, nil)
}

func NewWithHook(db *store.Store, svc *tasks.Service, origin string, hook *GitHubHook) http.Handler {
	return newAPI(&API{db: db, tasks: svc, origin: origin}, hook)
}

func NewApplication(db *store.Store, svc *tasks.Service, origin, setupToken string, settings *ApplicationSettings) http.Handler {
	return newAPI(&API{db: db, tasks: svc, origin: origin, setupToken: setupToken, settings: settings}, nil)
}

func newAPI(a *API, hook *GitHubHook) http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("POST /api/session", a.login)
	m.HandleFunc("GET /api/session", a.auth(a.session))
	m.HandleFunc("DELETE /api/session", a.auth(a.logout))
	m.HandleFunc("GET /api/setup", a.setupStatus)
	m.HandleFunc("POST /api/setup", a.setup)
	m.HandleFunc("PUT /api/password", a.auth(a.changePassword))
	m.HandleFunc("GET /api/bots", a.auth(a.bots))
	m.HandleFunc("POST /api/bots", a.auth(a.createBot))
	m.HandleFunc("PATCH /api/bots/{bot}", a.auth(a.updateBot))
	m.HandleFunc("PATCH /api/bots/{bot}/ui", a.auth(a.botUI))
	m.HandleFunc("DELETE /api/bots/{bot}", a.auth(a.archiveBot))
	m.HandleFunc("POST /api/bots/{bot}/restore", a.auth(a.restoreBot))
	m.HandleFunc("GET /api/bots/removed", a.auth(a.archivedBots))
	m.HandleFunc("DELETE /api/bots/{bot}/messages/{task}/{role}", a.auth(a.deleteChatMessage))
	m.HandleFunc("GET /api/bots/{bot}/conversation", a.auth(a.conversation))
	m.HandleFunc("GET /api/bots/{bot}/tasks", a.auth(a.botHistory))
	m.HandleFunc("POST /api/bots/{bot}/messages", a.auth(a.submitMessage))
	m.HandleFunc("POST /api/bots/{bot}/tasks", a.auth(a.submit))
	m.HandleFunc("GET /api/bots/{bot}/workspace", a.auth(a.workspace))
	m.HandleFunc("POST /api/bots/{bot}/workspace/login", a.auth(a.browserLogin))
	m.HandleFunc("POST /api/bots/{bot}/workspace/takeover", a.auth(a.action("takeover")))
	m.HandleFunc("POST /api/bots/{bot}/workspace/release", a.auth(a.action("release")))
	m.HandleFunc("POST /api/bots/{bot}/workspace/authorize-login-read", a.auth(a.action("authorize-login-read")))
	m.HandleFunc("POST /api/bots/{bot}/workspace/clear", a.auth(a.action("clear")))
	m.HandleFunc("POST /api/bots/{bot}/workspace/restore", a.auth(a.restoreWorkspace))
	m.HandleFunc("GET /api/bots/{bot}/workspace/control", a.auth(a.control))
	m.HandleFunc("GET /api/bots/{bot}/files", a.auth(a.workspaceFiles))
	m.HandleFunc("POST /api/bots/{bot}/files", a.auth(a.uploadWorkspaceFile))
	m.HandleFunc("POST /api/bots/{bot}/files/directories", a.auth(a.createWorkspaceDirectory))
	m.HandleFunc("GET /api/bots/{bot}/files/text", a.auth(a.readWorkspaceText))
	m.HandleFunc("POST /api/bots/{bot}/files/text-copy", a.auth(a.saveWorkspaceTextCopy))
	m.HandleFunc("GET /api/bots/{bot}/files/download", a.auth(a.workspaceFileDownload))
	m.HandleFunc("GET /api/tasks/{id}", a.auth(a.task))
	m.HandleFunc("GET /api/tasks/{id}/screen", a.auth(a.screen))
	m.HandleFunc("GET /api/bots/{bot}/tasks/{id}/screenshot", a.auth(a.publicScreenshot))
	m.HandleFunc("GET /api/bots/{bot}/tasks/{id}/attachment", a.auth(a.chatAttachment))
	m.HandleFunc("GET /api/bots/{bot}/tasks/{id}/attachments/{index}", a.auth(a.chatAttachmentIndexed))
	m.HandleFunc("POST /api/tasks/{id}/cancel", a.auth(a.action("cancel")))
	m.HandleFunc("POST /api/tasks/{id}/takeover", a.auth(a.action("takeover")))
	m.HandleFunc("POST /api/tasks/{id}/release", a.auth(a.action("release")))
	m.HandleFunc("GET /api/tasks/{id}/control", a.auth(a.control))
	m.HandleFunc("GET /api/events", a.auth(a.events))
	m.HandleFunc("GET /api/runtime", a.auth(a.runtime))
	a.workflowRoutes(m)
	if a.settings != nil {
		m.HandleFunc("GET /api/settings", a.auth(a.appSettings))
		m.HandleFunc("PUT /api/settings", a.auth(a.appSettings))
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
		}
		m.ServeHTTP(w, r)
	})
}

func PasswordMinimum(origin string) int {
	// HTTP origins are restricted by config to a loopback listener.
	if strings.HasPrefix(origin, "http://") {
		return 8
	}
	return 14
}

func HashPassword(password, origin string) (string, error) {
	minimum := PasswordMinimum(origin)
	if len([]rune(password)) < minimum || len(password) > 72 {
		return "", fmt.Errorf("密码至少 %d 个字符，且不超过 72 字节", minimum)
	}
	b, err := bcrypt.GenerateFromPassword([]byte(password), 12)
	return string(b), err
}

func digest(value string) string { h := sha256.Sum256([]byte(value)); return hex.EncodeToString(h[:]) }
func jsonOut(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func decode(w http.ResponseWriter, r *http.Request, dst any) error {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		return err
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New("expected exactly one object")
	}
	return nil
}

func (a *API) problem(w http.ResponseWriter, _ *http.Request, status int, code, message string, extra map[string]any) {
	if extra == nil {
		extra = map[string]any{}
	}
	extra["code"] = code
	extra["message"] = message
	extra["request_id"] = store.ID()
	jsonOut(w, status, extra)
}

type authInfo struct{ owner, csrf string }
type authenticated func(http.ResponseWriter, *http.Request, authInfo)

func (a *API) auth(next authenticated) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(cookie)
		if err != nil || len(c.Value) != 48 {
			a.problem(w, r, 401, "unauthorized", "请先登录", nil)
			return
		}
		id := digest(c.Value)
		csrf, err := a.db.Session(id)
		if err != nil {
			a.problem(w, r, 401, "unauthorized", "会话已失效，请重新登录", nil)
			return
		}
		if r.Method != http.MethodGet && (r.Header.Get("Origin") != a.origin || subtle.ConstantTimeCompare([]byte(csrf), []byte(r.Header.Get("X-CSRF-Token"))) != 1) {
			a.problem(w, r, 403, "forbidden", "请求来源或防伪令牌无效", nil)
			return
		}
		next(w, r, authInfo{id, csrf})
	}
}

func (a *API) login(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != a.origin {
		a.problem(w, r, 403, "forbidden", "请求来源无效", nil)
		return
	}
	var in struct {
		Password    string `json:"password"`
		NewPassword string `json:"new_password"`
		Confirm     string `json:"confirm_password"`
	}
	if decode(w, r, &in) != nil || len(in.Password) > 72 || len(in.Password) == 0 {
		a.problem(w, r, 400, "invalid_request", "请输入有效密码", nil)
		return
	}
	a.loginMu.Lock()
	if time.Now().Before(a.nextLogin) {
		a.loginMu.Unlock()
		w.Header().Set("Retry-After", "2")
		a.problem(w, r, 429, "rate_limit", "请稍后再尝试登录", nil)
		return
	}
	a.nextLogin = time.Now().Add(2 * time.Second)
	a.loginMu.Unlock()
	a.passwordMu.Lock()
	defer a.passwordMu.Unlock()
	hash, err := a.db.Password()
	if err != nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte(in.Password)) != nil {
		a.problem(w, r, 401, "invalid_login", "密码错误或尚未设置管理员密码", nil)
		return
	}
	if minimum := PasswordMinimum(a.origin); len([]rune(in.Password)) < minimum {
		if in.NewPassword == "" {
			a.problem(w, r, 403, "password_upgrade_required", fmt.Sprintf("HTTPS 访问需要至少 %d 个字符的密码，请在此网页更新", minimum), nil)
			return
		}
		if !a.replacePassword(w, r, in.NewPassword, in.Confirm) {
			return
		}
	}
	a.issueSession(w, r, 200)
}

func (a *API) issueSession(w http.ResponseWriter, r *http.Request, status int) {
	token, csrf := store.ID(), store.ID()
	const duration = 12 * time.Hour
	if err := a.db.AddSession(digest(token), csrf, time.Now().Add(duration).Unix()); err != nil {
		a.problem(w, r, 500, "storage_error", "暂时无法登录", nil)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: cookie, Value: token, Path: "/", HttpOnly: true, Secure: strings.HasPrefix(a.origin, "https:"), SameSite: http.SameSiteStrictMode, MaxAge: int(duration.Seconds())})
	jsonOut(w, status, a.sessionInfo(csrf))
}

func (a *API) session(w http.ResponseWriter, _ *http.Request, info authInfo) {
	jsonOut(w, 200, a.sessionInfo(info.csrf))
}
func (a *API) sessionInfo(csrf string) map[string]any {
	return map[string]any{"csrf": csrf, "settings": a.settings != nil, "password_minimum": PasswordMinimum(a.origin),
		"chat": a.tasks.ChatEnabled(), "chat_open": a.tasks.ChatOpenEnabled(), "x_account_id": a.tasks.XAccount(), "github_login": a.tasks.ProfilesEnabled(), "workspace_patches": a.tasks.WorkspaceEnabled(), "desktop_editor": a.tasks.DesktopEnabled(), "browser_login_url": a.tasks.BrowserLoginURL()}
}
func (a *API) logout(w http.ResponseWriter, r *http.Request, info authInfo) {
	if err := a.db.DeleteSession(info.owner); err != nil {
		a.problem(w, r, 500, "storage_error", "注销失败，请重试", nil)
		return
	}
	if a.tasks != nil {
		a.tasks.RevokeOwner(info.owner)
	}
	http.SetCookie(w, &http.Cookie{Name: cookie, Path: "/", HttpOnly: true, Secure: strings.HasPrefix(a.origin, "https:"), SameSite: http.SameSiteStrictMode, MaxAge: -1})
	w.WriteHeader(204)
}

func (a *API) bots(w http.ResponseWriter, r *http.Request, _ authInfo) {
	b, err := a.db.Bots()
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	jsonOut(w, 200, b)
}

func (a *API) submit(w http.ResponseWriter, r *http.Request, _ authInfo) {
	var in struct {
		Goal     string   `json:"goal"`
		Key      string   `json:"client_request_id"`
		Caps     []string `json:"capabilities"`
		Site     string   `json:"site"`
		Tabs     int      `json:"tabs"`
		Automate bool     `json:"automate"`
	}
	bot := r.PathValue("bot")
	if !a.requireBot(w, r, bot) {
		return
	}
	if decode(w, r, &in) != nil {
		a.problem(w, r, 400, "invalid_request", "任务格式无效", nil)
		return
	}
	in.Goal = strings.TrimSpace(in.Goal)
	in.Key = strings.TrimSpace(in.Key)
	if in.Key == "" || len(in.Key) > 128 || len(in.Caps) > 1 || (len(in.Caps) == 1 && in.Caps[0] != "browser") {
		a.problem(w, r, 400, "invalid_request", "请输入请求编号；当前仅支持浏览器任务", nil)
		return
	}
	if in.Automate || in.Site != "" || in.Tabs != 0 {
		a.problem(w, r, 410, "site_preview_removed", "旧站点预览已移除，请在聊天中发送公开网址", nil)
		return
	}
	if in.Goal == "" || len(in.Goal) > 4096 {
		a.problem(w, r, 400, "invalid_request", "内置测试需要填写目标", nil)
		return
	}
	t, err := a.db.Submit(bot, in.Key, in.Goal)
	if err != nil {
		a.fail(w, r, err, t.ID)
		return
	}
	jsonOut(w, 202, t)
}

func (a *API) task(w http.ResponseWriter, r *http.Request, _ authInfo) {
	id := r.PathValue("id")
	t, err := a.db.Task(id)
	if err != nil {
		a.fail(w, r, err, id)
		return
	}
	e, err := a.db.Events(id, 0)
	if err != nil {
		a.fail(w, r, err, id)
		return
	}
	actions := []string{}
	var reply string
	var authorizedRead bool
	if t.IsChat() && (t.State == "succeeded" || t.State == "failed") {
		reply, err = a.db.ChatReply(id)
		if err != nil {
			a.fail(w, r, err, id)
			return
		}
		authorizedRead, err = a.db.IsAuthorizedRead(id)
		if err != nil {
			a.fail(w, r, err, id)
			return
		}
	}
	browse, err := a.db.BrowseReceipt(id)
	if err != nil {
		a.fail(w, r, err, id)
		return
	}
	screenshot, err := a.db.ScreenshotInfo(id)
	if err != nil {
		a.fail(w, r, err, id)
		return
	}
	lesson, err := a.db.Lesson(id)
	if err != nil {
		a.fail(w, r, err, id)
		return
	}
	var patch *store.WorkPatch
	var noteSHA string
	if t.Kind == store.KindPatch {
		value, err := a.db.WorkPatch(id)
		if err != nil {
			a.fail(w, r, err, id)
			return
		}
		patch = &value
	}
	if (t.Kind == store.KindDesktop && t.State == "succeeded") || (t.Kind == store.KindChat && (t.State == "succeeded" || t.State == "failed")) {
		note, err := a.db.DesktopNote(id)
		if err != nil && !(t.Kind == store.KindChat && errors.Is(err, sql.ErrNoRows)) {
			a.fail(w, r, err, id)
			return
		}
		noteSHA = note.SHA256
	}
	parent, child, err := a.db.HandoffLinks(id)
	if err != nil {
		a.fail(w, r, err, id)
		return
	}
	switch t.State {
	case "running":
		if t.Kind == store.KindFixture || ((t.Automate || t.Kind == store.KindChat) && a.tasks.BrowserReady(t.ID)) {
			actions = append(actions, "takeover")
		}
		actions = append(actions, "cancel")
	case "waiting_user":
		if t.Kind != store.KindDesktop || a.tasks.DesktopEnabled() {
			actions = append(actions, "takeover")
		}
		actions = append(actions, "cancel")
	case "manual":
		actions = append(actions, "takeover", "release", "cancel")
	case "queued", "pausing", "interrupted":
		actions = append(actions, "cancel")
	}
	authorizedSource := ""
	if authorizedRead && t.State == "succeeded" {
		authorizedSource = store.AuthorizedSource(reply)
	}
	jsonOut(w, 200, struct {
		store.Task
		Events           []store.Event         `json:"recent_events"`
		Actions          []string              `json:"allowed_actions"`
		Parent           string                `json:"handoff_parent,omitempty"`
		Child            string                `json:"handoff_child,omitempty"`
		Patch            *store.WorkPatch      `json:"work_patch,omitempty"`
		Browse           string                `json:"browse_artifact_url,omitempty"`
		Evidence         string                `json:"browse_evidence,omitempty"`
		Screenshot       *store.ScreenshotInfo `json:"screenshot,omitempty"`
		Reply            string                `json:"reply,omitempty"`
		Lesson           []store.LessonStep    `json:"lesson,omitempty"`
		CanTeach         bool                  `json:"can_teach,omitempty"`
		NoteSHA          string                `json:"note_sha256,omitempty"`
		AuthorizedRead   bool                  `json:"authorized_read,omitempty"`
		AuthorizedSource string                `json:"authorized_source_url,omitempty"`
	}{t, e, actions, parent, child, patch, browse.URL, browse.Evidence, screenshot, reply, lesson, len(lesson) == 0 && a.tasks.CanTeach(id), noteSHA, authorizedRead, authorizedSource})
}

func (a *API) action(kind string) authenticated {
	return func(w http.ResponseWriter, r *http.Request, auth authInfo) {
		var in struct {
			Version       int    `json:"version"`
			TaskID        string `json:"task_id"`
			SavedRevision string `json:"saved_revision"`
		}
		if decode(w, r, &in) != nil {
			a.problem(w, r, 400, "invalid_request", "操作格式无效", nil)
			return
		}
		id := r.PathValue("id")
		bot := r.PathValue("bot")
		if bot != "" {
			if !a.requireBot(w, r, bot) {
				return
			}
			id = in.TaskID
		}
		if in.SavedRevision != "" || kind == "clear" {
			if kind == "authorize-login-read" || bot == "" || len(in.SavedRevision) != 48 || id != "" || in.Version != 0 {
				a.problem(w, r, 400, "invalid_request", "需要当前保存的工作区版本", nil)
				return
			}
			a.savedWorkspaceAction(w, r, kind, bot, in.SavedRevision, auth.owner)
			return
		}
		if in.Version < 1 {
			a.problem(w, r, 400, "invalid_request", "需要当前任务版本", nil)
			return
		}
		task, err := a.db.Task(id)
		if err != nil {
			a.fail(w, r, err, id)
			return
		}
		if bot != "" && task.BotID != bot {
			a.fail(w, r, sql.ErrNoRows, "")
			return
		}
		var t store.Task
		var token string
		switch kind {
		case "takeover":
			t, token, err = a.tasks.TakeoverBot(bot, id, in.Version, auth.owner)
		case "release":
			t, err = a.tasks.ReleaseBot(bot, id, in.Version, auth.owner)
		case "authorize-login-read":
			t, err = a.tasks.AuthorizeLoginRead(bot, id, in.Version, auth.owner)
		case "cancel":
			t, err = a.tasks.Cancel(id, in.Version)
		}
		if err != nil {
			a.fail(w, r, err, id)
			return
		}
		jsonOut(w, 200, struct {
			store.Task
			Token string `json:"token,omitempty"`
		}{t, token})
	}
}

func (a *API) workspace(w http.ResponseWriter, r *http.Request, info authInfo) {
	bot := r.PathValue("bot")
	if a.requireBot(w, r, bot) {
		view, err := a.tasks.Workspace(bot, info.owner)
		if err != nil {
			a.fail(w, r, err, "")
			return
		}
		jsonOut(w, 200, view)
	}
}

func (a *API) restoreWorkspace(w http.ResponseWriter, r *http.Request, _ authInfo) {
	bot := r.PathValue("bot")
	if !a.requireBot(w, r, bot) {
		return
	}
	var input struct {
		Revision string `json:"revision"`
		Confirm  bool   `json:"confirm"`
	}
	if decode(w, r, &input) != nil || len(input.Revision) != 48 || !input.Confirm {
		a.problem(w, r, 400, "invalid_request", "请确认重新打开浏览器标签", nil)
		return
	}
	if err := a.tasks.RestoreWorkspace(r.Context(), bot, input.Revision); err != nil {
		a.fail(w, r, err, "")
		return
	}
	jsonOut(w, 200, map[string]bool{"restored": true})
}

func (a *API) savedWorkspaceAction(w http.ResponseWriter, r *http.Request, kind, bot, revision, owner string) {
	if a.tasks == nil {
		a.fail(w, r, tasks.ErrControl, "")
		return
	}
	var token string
	var err error
	switch kind {
	case "takeover":
		token, err = a.tasks.TakeoverSavedWorkspace(r.Context(), bot, revision, owner)
	case "release":
		err = a.tasks.ReleaseSavedWorkspace(r.Context(), bot, revision, owner)
	case "clear":
		err = a.tasks.ClearSavedWorkspace(bot, revision)
	}
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	jsonOut(w, 200, struct {
		Token string `json:"token,omitempty"`
	}{token})
}

func (a *API) fail(w http.ResponseWriter, r *http.Request, err error, id string) {
	var busy tasks.Busy
	switch {
	case errors.Is(err, sql.ErrNoRows):
		a.problem(w, r, 404, "not_found", "任务不存在", nil)
	case errors.As(err, &busy):
		a.problem(w, r, 409, "busy", err.Error(), map[string]any{"bot_id": busy.BotID})
	case errors.Is(err, store.ErrQueueFull), errors.Is(err, store.ErrRoutineLimit), errors.Is(err, tasks.ErrBrowserCapacity):
		a.problem(w, r, 409, "capacity", err.Error(), nil)
	case errors.Is(err, store.ErrConflict), errors.Is(err, tasks.ErrControl):
		var extra map[string]any
		if id != "" {
			if t, lookupErr := a.db.Task(id); lookupErr == nil {
				extra = map[string]any{"task": t}
			}
		}
		a.problem(w, r, 409, "conflict", err.Error(), extra)
	case errors.Is(err, tasks.ErrWorkspaceUnavailable):
		a.problem(w, r, 409, "workspace_unavailable", err.Error(), nil)
	default:
		a.problem(w, r, 500, "internal_error", "操作失败，请查看状态后重试", nil)
	}
}

func (a *API) events(w http.ResponseWriter, r *http.Request, info authInfo) {
	const interval = 500 * time.Millisecond
	last, _ := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(200)
	rc := http.NewResponseController(w)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	heartbeat := time.NewTicker(10 * time.Second)
	defer heartbeat.Stop()
	write := func(data string) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(3 * time.Second))
		_, err := io.WriteString(w, data)
		return err == nil && rc.Flush() == nil
	}
	if !write(": connected\n\n") {
		return
	}
	for {
		events, err := a.db.Events("", last)
		if err != nil {
			return
		}
		for _, e := range events {
			b, _ := json.Marshal(e)
			if !write(fmt.Sprintf("id: %d\ndata: %s\n\n", e.ID, b)) {
				return
			}
			last = e.ID
		}
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
		case <-heartbeat.C:
			if _, err = a.db.Session(info.owner); err != nil || !write(": ok\n\n") {
				return
			}
		}
	}
}

func (a *API) control(w http.ResponseWriter, r *http.Request, info authInfo) {
	if r.Header.Get("Origin") != a.origin {
		a.problem(w, r, 403, "forbidden", "控制通道来源无效", nil)
		return
	}
	bot := r.PathValue("bot")
	if bot != "" && !a.requireBot(w, r, bot) {
		return
	}
	// Exact Origin was checked above; this also permits reverse-proxy Host overrides.
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(4096)
	var first struct {
		Token         string `json:"token"`
		TaskID        string `json:"task_id"`
		SavedRevision string `json:"saved_revision"`
	}
	authCtx, stop := context.WithTimeout(r.Context(), 4*time.Second)
	err = wsjson.Read(authCtx, conn, &first)
	stop()
	if err != nil {
		return
	}
	id := r.PathValue("id")
	if bot != "" {
		id = first.TaskID
	}
	var c *tasks.Control
	if first.SavedRevision == "" {
		c, err = a.tasks.ConnectBot(r.Context(), bot, id, info.owner, first.Token)
	} else if bot != "" && id == "" {
		c, err = a.tasks.ConnectSavedWorkspace(r.Context(), bot, first.SavedRevision, info.owner, first.Token)
	} else {
		err = tasks.ErrControl
	}
	if err != nil {
		_ = conn.Close(websocket.StatusPolicyViolation, "control unavailable")
		return
	}
	defer a.tasks.Disconnect(c)
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	write := func(v any) error {
		out, done := context.WithTimeout(ctx, 2*time.Second)
		defer done()
		return wsjson.Write(out, conn, v)
	}
	type inputResult struct {
		Seq            uint64 `json:"ack"`
		Notice         string `json:"notice,omitempty"`
		PageID         string `json:"selected_page,omitempty"`
		PublicFrame    bool   `json:"public_frame,omitempty"`
		InteractiveWeb bool   `json:"interactive_web,omitempty"`
	}
	type webUpdate struct {
		Web browser.ManualState `json:"web"`
	}
	type tabUpdate struct {
		Pages []tasks.WorkspacePage `json:"workspace_pages"`
	}
	type controlInput struct {
		browser.Input
		PageID string `json:"page_id"`
	}
	inputs := make(chan controlInput, 8)
	go func() {
		defer cancel()
		for {
			var in controlInput
			if err := wsjson.Read(ctx, conn, &in); err != nil {
				return
			}
			if _, err := a.db.Session(info.owner); err != nil {
				return
			}
			select {
			case inputs <- in:
			case <-ctx.Done():
				return
			case <-c.Done():
				return
			}
		}
	}()
	if bot != "" && write(inputResult{PageID: c.PageID(), PublicFrame: c.PublicFrame(), InteractiveWeb: c.InteractiveWeb()}) != nil {
		return
	}
	heartbeat := time.NewTicker(10 * time.Second)
	defer heartbeat.Stop()
	ui := time.NewTicker(140 * time.Millisecond)
	defer ui.Stop()
	tabTicker := time.NewTicker(time.Second)
	defer tabTicker.Stop()
	var lastTabs string
	updateTabs := func() error {
		if bot == "" {
			return nil
		}
		pages, err := a.tasks.RefreshControlTabs(c)
		if errors.Is(err, tasks.ErrControl) {
			return err
		}
		if err != nil || pages == nil {
			return nil
		}
		encoded, err := json.Marshal(pages)
		if err != nil || string(encoded) == lastTabs {
			return err
		}
		lastTabs = string(encoded)
		return write(tabUpdate{Pages: pages})
	}
	var lastWeb browser.ManualState
	updateWeb := func(force bool) error {
		if !c.InteractiveWeb() {
			return nil
		}
		state := c.WebState()
		if !force && lastWeb == state {
			return nil
		}
		lastWeb = state
		return write(webUpdate{Web: state})
	}
	if updateWeb(true) != nil {
		return
	}
	if updateTabs() != nil {
		return
	}
	frameDelivered := false
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.Done():
			return
		case <-c.CastDone():
			return
		case <-ui.C:
			if updateWeb(false) != nil {
				return
			}
		case <-tabTicker.C:
			if updateTabs() != nil {
				return
			}
		case <-heartbeat.C:
			if _, err := a.db.Session(info.owner); err != nil {
				return
			}
		case in := <-inputs:
			result := inputResult{Seq: in.Seq}
			var err error
			if bot != "" && (in.Kind == "select_page" || in.Kind == "close_page") {
				if in.Kind == "close_page" {
					err = a.tasks.CloseControlPage(c, in.Seq, in.PageID)
				} else {
					err = a.tasks.SelectControlPage(c, in.Seq, in.PageID)
				}
				result.PageID = c.PageID()
				result.PublicFrame = c.PublicFrame()
				result.InteractiveWeb = c.InteractiveWeb()
				if err != nil {
					result.Notice = "页面操作未完成：标签可能已关闭或是最后一个标签"
				}
			} else {
				err = a.tasks.Input(c, in.Input)
				if err != nil {
					result.Notice = "输入未确认或画面已变化，请检查页面后再操作"
				}
			}
			if errors.Is(err, tasks.ErrControl) {
				return
			}
			if result.Notice == "" && (in.Kind == "move" || in.Kind == "scroll" || in.Kind == "hover") {
				continue // High frequency gestures don't need individual receipts.
			}
			if write(result) != nil {
				return
			}
			if result.PageID != "" && updateWeb(true) != nil {
				return
			}
			if in.Kind == "close_page" && updateTabs() != nil {
				return
			}
		case frame := <-c.Frames():
			if write(frame) != nil {
				return
			}
			if !frameDelivered {
				a.tasks.ControlFrameDelivered(c)
				frameDelivered = true
			}
		}
	}
}
