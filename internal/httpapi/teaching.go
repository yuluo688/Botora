package httpapi

import (
	"net/http"

	"botora/internal/sites"
	"botora/internal/tasks"
)

func (a *API) savedLessons(w http.ResponseWriter, r *http.Request, _ authInfo) {
	bot := r.PathValue("bot")
	if !a.requireBot(w, r, bot) {
		return
	}
	list, err := a.db.SavedLessons(bot)
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	jsonOut(w, 200, list)
}

func (a *API) startLesson(w http.ResponseWriter, r *http.Request, _ authInfo) {
	bot := r.PathValue("bot")
	var in struct {
		Key  string `json:"client_request_id"`
		Site string `json:"site"`
	}
	if !a.requireBot(w, r, bot) {
		return
	}
	if decode(w, r, &in) != nil || !validText(in.Key, 80) {
		a.problem(w, r, 400, "invalid_request", "需要有效的请求编号", nil)
		return
	}
	site, ok := sites.PublicWeb(in.Site)
	if !ok {
		a.problem(w, r, 400, "invalid_site", "请输入公开 HTTPS 网址", nil)
		return
	}
	if !a.tasks.ChatOpenEnabled() {
		a.problem(w, r, 409, "browser_unavailable", "当前实例没有可用的浏览器", nil)
		return
	}
	job, err := a.db.StartLesson(bot, in.Key, site.URL)
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	jsonOut(w, 202, job)
}

func (a *API) teach(w http.ResponseWriter, r *http.Request, auth authInfo) {
	var in struct {
		Version int    `json:"version"`
		Action  string `json:"action"`
		Target  string `json:"target"`
		Token   string `json:"token"`
	}
	if decode(w, r, &in) != nil || in.Version < 1 || len(in.Token) != 48 || (in.Action == "open") != (in.Target != "") || len(in.Target) > 512 {
		a.problem(w, r, 400, "invalid_request", "示教动作或当前任务版本无效", nil)
		return
	}
	switch in.Action {
	case "status", "start", "open", "up", "down", "save", "discard":
	default:
		a.problem(w, r, 400, "invalid_request", "仅支持明确的公开浏览示教动作", nil)
		return
	}
	if a.tasks == nil {
		a.fail(w, r, tasks.ErrControl, "")
		return
	}
	id := r.PathValue("id")
	p, err := a.tasks.Teach(r.Context(), id, auth.owner, in.Token, in.Version, in.Action, in.Target)
	if err != nil {
		a.fail(w, r, err, id)
		return
	}
	jsonOut(w, 200, p)
}

func (a *API) testLesson(w http.ResponseWriter, r *http.Request, _ authInfo) {
	var in struct {
		Key string `json:"client_request_id"`
	}
	if decode(w, r, &in) != nil || !validText(in.Key, 80) {
		a.problem(w, r, 400, "invalid_request", "需要有效的请求编号", nil)
		return
	}
	if !a.tasks.ChatOpenEnabled() {
		a.problem(w, r, 409, "browser_unavailable", "当前实例没有可用的浏览器", nil)
		return
	}
	job, err := a.db.TestLesson(r.PathValue("id"), in.Key)
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	jsonOut(w, 202, job)
}
