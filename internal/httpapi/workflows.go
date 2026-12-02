package httpapi

import (
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"botora/internal/botid"
	"botora/internal/store"
	"botora/internal/workspace"
	"botora/internal/xpost"
)

func (a *API) workflowRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /api/bots/{bot}/memory", a.auth(a.memory))
	m.HandleFunc("PUT /api/bots/{bot}/memory", a.auth(a.memory))
	m.HandleFunc("DELETE /api/bots/{bot}/memory", a.auth(a.memory))
	m.HandleFunc("GET /api/routines", a.auth(a.allRoutines))
	m.HandleFunc("GET /api/bots/{bot}/routines", a.auth(a.routines))
	m.HandleFunc("GET /api/bots/{bot}/routines/{routine}/runs", a.auth(a.routineRuns))
	m.HandleFunc("PATCH /api/bots/{bot}/routines/{routine}", a.auth(a.routine))
	m.HandleFunc("DELETE /api/bots/{bot}/routines/{routine}", a.auth(a.routine))
	m.HandleFunc("POST /api/tasks/{id}/handoff", a.auth(a.handoff))
	m.HandleFunc("POST /api/bots/{bot}/browser-profile", a.auth(a.profile))
	m.HandleFunc("POST /api/bots/{bot}/patches", a.auth(a.patchTask))
	m.HandleFunc("GET /api/tasks/{id}/patch", a.auth(a.downloadPatch))
	m.HandleFunc("POST /api/bots/{bot}/desktop", a.auth(a.desktopTask))
	m.HandleFunc("GET /api/tasks/{id}/note", a.auth(a.downloadNote))
	m.HandleFunc("POST /api/tasks/{id}/teaching", a.auth(a.teach))
	m.HandleFunc("POST /api/bots/{bot}/lessons", a.auth(a.startLesson))
	m.HandleFunc("GET /api/bots/{bot}/lessons", a.auth(a.savedLessons))
	m.HandleFunc("POST /api/tasks/{id}/lesson-test", a.auth(a.testLesson))
	a.memoryRoutes(m)
	a.evolutionRoutes(m)
	a.playbookRoutes(m)
	a.ruleAndExtensionRoutes(m)
	m.HandleFunc("GET /api/tasks/{id}/publications", a.auth(a.publications))
	m.HandleFunc("POST /api/tasks/{id}/publications", a.auth(a.publications))
	m.HandleFunc("PATCH /api/publications/{id}", a.auth(a.publication("edit")))
	m.HandleFunc("POST /api/publications/{id}/approve", a.auth(a.publication("approve")))
	m.HandleFunc("POST /api/publications/{id}/verify", a.auth(a.publication("verify")))
}

func (a *API) browserLogin(w http.ResponseWriter, r *http.Request, _ authInfo) {
	bot := r.PathValue("bot")
	if !a.requireBot(w, r, bot) {
		return
	}
	var in struct {
		Key string `json:"client_request_id"`
	}
	if decode(w, r, &in) != nil || !validText(in.Key, 80) {
		a.problem(w, r, 400, "invalid_request", "只需提供有效的请求编号；登录网址由部署配置指定", nil)
		return
	}
	entry := a.tasks.BrowserLoginURL()
	if entry == "" {
		a.problem(w, r, 409, "profile_disabled", "未配置获准的人工登录站点", nil)
		return
	}
	t, err := a.db.SubmitBrowserLogin(bot, in.Key, entry)
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	jsonOut(w, 202, t)
}

func (a *API) downloadPatch(w http.ResponseWriter, r *http.Request, _ authInfo) {
	id := r.PathValue("id")
	p, err := a.db.WorkPatch(id)
	if err != nil {
		a.fail(w, r, err, id)
		return
	}
	if p.Diff == "" {
		a.problem(w, r, 404, "not_ready", "还没有可下载的补丁", nil)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="botora.patch"`)
	_, _ = io.WriteString(w, p.Diff)
}

func (a *API) patchTask(w http.ResponseWriter, r *http.Request, _ authInfo) {
	var in struct {
		Key  string `json:"client_request_id"`
		Path string `json:"path"`
		Goal string `json:"goal"`
	}
	bot := r.PathValue("bot")
	if !a.requireBot(w, r, bot) {
		return
	}
	if decode(w, r, &in) != nil || !workspace.ValidPath(in.Path) || !validText(strings.TrimSpace(in.Goal), 1000) || len(in.Key) < 1 || len(in.Key) > 128 {
		a.problem(w, r, 400, "invalid_request", "请填写工作区文件的相对路径、修改目标与请求编号", nil)
		return
	}
	if !a.tasks.WorkspaceEnabled() {
		a.problem(w, r, 409, "patch_disabled", "未启用工作区补丁或正式模型", nil)
		return
	}
	t, err := a.db.SubmitPatch(bot, in.Key, strings.TrimSpace(in.Goal), in.Path)
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	jsonOut(w, 202, t)
}

func (a *API) profile(w http.ResponseWriter, r *http.Request, _ authInfo) {
	var in struct {
		Key string `json:"client_request_id"`
	}
	bot := r.PathValue("bot")
	if !a.requireBot(w, r, bot) {
		return
	}
	if decode(w, r, &in) != nil || !validText(in.Key, 80) {
		a.problem(w, r, 400, "invalid_request", "需要有效的请求编号", nil)
		return
	}
	if !a.tasks.ProfilesEnabled() {
		a.problem(w, r, 409, "profile_disabled", "未启用 GitHub 人工登录会话", nil)
		return
	}
	t, err := a.db.SubmitProfile(bot, in.Key)
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	jsonOut(w, 202, t)
}

func validText(text string, max int) bool {
	return text != "" && utf8.RuneCountInString(text) <= max && !strings.ContainsRune(text, 0)
}

func (a *API) memory(w http.ResponseWriter, r *http.Request, _ authInfo) {
	bot := r.PathValue("bot")
	if !a.requireBot(w, r, bot) {
		return
	}
	if r.Method == http.MethodDelete {
		if err := a.db.DeleteMemory(bot); err != nil {
			a.chatError(w, r, err)
			return
		}
		a.tasks.SyncLegacyBotMemory(r.Context(), bot, "")
		w.WriteHeader(204)
		return
	}
	var text string
	var err error
	if r.Method == http.MethodPut {
		var in struct {
			Text *string `json:"text"`
		}
		if decode(w, r, &in) != nil || in.Text == nil {
			a.problem(w, r, 400, "invalid_request", "请填写记忆；空文字表示清除", nil)
			return
		}
		text = strings.TrimSpace(*in.Text)
		if text != "" && !validText(text, 1200) {
			a.problem(w, r, 400, "invalid_request", "记忆不超过 1200 字符", nil)
			return
		}
		text, err = a.db.SaveMemory(bot, text)
		if err == nil {
			a.tasks.SyncLegacyBotMemory(r.Context(), bot, text)
		}
	} else {
		text, err = a.db.Memory(bot)
	}
	if err != nil {
		a.chatError(w, r, err)
		return
	}
	jsonOut(w, 200, map[string]string{"text": text})
}

func (a *API) allRoutines(w http.ResponseWriter, r *http.Request, _ authInfo) {
	list, err := a.db.AllRoutines()
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	jsonOut(w, 200, list)
}

func (a *API) routines(w http.ResponseWriter, r *http.Request, _ authInfo) {
	bot := r.PathValue("bot")
	if !a.requireBot(w, r, bot) {
		return
	}
	list, err := a.db.Routines(bot)
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	jsonOut(w, 200, list)
}

func (a *API) routineRuns(w http.ResponseWriter, r *http.Request, _ authInfo) {
	bot := r.PathValue("bot")
	if !a.requireBot(w, r, bot) {
		return
	}
	var before int64
	if cursor := r.URL.Query().Get("before"); cursor != "" {
		var err error
		before, err = strconv.ParseInt(cursor, 10, 64)
		if err != nil || before <= 0 {
			a.problem(w, r, 400, "invalid_cursor", "执行历史的时间游标无效", nil)
			return
		}
	}
	runs, err := a.db.RoutineRuns(bot, r.PathValue("routine"), before)
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	jsonOut(w, 200, runs)
}

func (a *API) routine(w http.ResponseWriter, r *http.Request, _ authInfo) {
	bot, id := r.PathValue("bot"), r.PathValue("routine")
	if !a.requireBot(w, r, bot) {
		return
	}
	if r.Method == http.MethodDelete {
		if err := a.db.DeleteRoutine(bot, id); err != nil {
			a.fail(w, r, err, "")
			return
		}
		w.WriteHeader(204)
		return
	}
	var in struct {
		Enabled *bool `json:"enabled"`
	}
	if decode(w, r, &in) != nil || in.Enabled == nil {
		a.problem(w, r, 400, "invalid_request", "需要指定启用或暂停", nil)
		return
	}
	item, err := a.db.ToggleRoutine(bot, id, *in.Enabled, time.Now())
	if errors.Is(err, store.ErrSchedule) {
		a.problem(w, r, 400, "invalid_schedule", err.Error(), nil)
		return
	}
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	jsonOut(w, 200, item)
}

func (a *API) handoff(w http.ResponseWriter, r *http.Request, _ authInfo) {
	var in struct {
		Bot  string `json:"bot_id"`
		Goal string `json:"goal"`
	}
	if decode(w, r, &in) != nil || !botid.Valid(in.Bot) || !validText(strings.TrimSpace(in.Goal), 1000) {
		a.problem(w, r, 400, "invalid_request", "请选择目标 Bot 并填写交接目标", nil)
		return
	}
	if !a.requireBot(w, r, in.Bot) {
		return
	}
	if !a.tasks.ChatEnabled() {
		a.problem(w, r, 409, "chat_disabled", "正式模型未配置", nil)
		return
	}
	t, err := a.db.Handoff(r.PathValue("id"), in.Bot, strings.TrimSpace(in.Goal))
	if err != nil {
		a.fail(w, r, err, r.PathValue("id"))
		return
	}
	jsonOut(w, 202, t)
}

func (a *API) publications(w http.ResponseWriter, r *http.Request, _ authInfo) {
	id := r.PathValue("id")
	if r.Method == http.MethodGet {
		list, err := a.db.Publications(id)
		if err != nil {
			a.fail(w, r, err, "")
			return
		}
		jsonOut(w, 200, list)
		return
	}
	var in struct {
		Text string `json:"text"`
	}
	if decode(w, r, &in) != nil || !validText(strings.TrimSpace(in.Text), 280) {
		a.problem(w, r, 400, "invalid_request", "请输入 1–280 个字符的草稿，X 仍会校验实际长度", nil)
		return
	}
	account := a.tasks.XAccount()
	if account == "" {
		a.problem(w, r, 409, "x_disabled", "未配置 X 发布账号", nil)
		return
	}
	p, err := a.db.DraftPublication(id, account, strings.TrimSpace(in.Text))
	if err != nil {
		a.fail(w, r, err, id)
		return
	}
	jsonOut(w, 201, p)
}

func (a *API) publication(action string) authenticated {
	return func(w http.ResponseWriter, r *http.Request, info authInfo) {
		var in struct {
			Version int    `json:"version"`
			Text    string `json:"text"`
			Account string `json:"account_id"`
			Post    string `json:"post_id"`
		}
		if decode(w, r, &in) != nil || in.Version < 1 {
			a.problem(w, r, 400, "invalid_request", "需要当前草稿版本", nil)
			return
		}
		id := r.PathValue("id")
		var p store.Publication
		var err error
		switch action {
		case "edit":
			if !validText(strings.TrimSpace(in.Text), 280) {
				a.problem(w, r, 400, "invalid_request", "请输入 1–280 个字符的草稿", nil)
				return
			}
			p, err = a.db.EditPublication(id, in.Version, strings.TrimSpace(in.Text))
		case "approve":
			a.passwordMu.Lock()
			defer a.passwordMu.Unlock()
			if in.Account == "" || in.Account != a.tasks.XAccount() {
				a.problem(w, r, 409, "x_disabled", "确认的账号与服务配置不一致", nil)
				return
			}
			p, err = a.tasks.ApproveX(info.owner, id, in.Version, in.Account)
		case "verify":
			if !xpost.ValidID(in.Post) {
				a.problem(w, r, 400, "invalid_request", "需要有效的 X 帖子 ID", nil)
				return
			}
			p, err = a.db.Publication(id)
			if err == nil {
				if p.Version != in.Version {
					err = store.ErrConflict
				} else {
					p, err = a.tasks.VerifyX(r.Context(), p, in.Post)
				}
			}
		}
		if err != nil {
			a.fail(w, r, err, "")
			return
		}
		jsonOut(w, 200, p)
	}
}
