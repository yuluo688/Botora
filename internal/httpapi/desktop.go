package httpapi

import (
	"io"
	"net/http"
	"strings"
)

func (a *API) desktopTask(w http.ResponseWriter, r *http.Request, _ authInfo) {
	bot := r.PathValue("bot")
	if !a.requireBot(w, r, bot) {
		return
	}
	var in struct {
		Key  string `json:"client_request_id"`
		Goal string `json:"goal"`
	}
	if decode(w, r, &in) != nil || !validText(in.Key, 80) || !validText(strings.TrimSpace(in.Goal), 1000) {
		a.problem(w, r, 400, "invalid_request", "请输入请求编号与纯文本草稿目标", nil)
		return
	}
	if !a.tasks.DesktopEnabled() {
		a.problem(w, r, 409, "desktop_disabled", "本实例未启用 Linux 隔离编辑器", nil)
		return
	}
	t, err := a.db.SubmitDesktop(bot, in.Key, strings.TrimSpace(in.Goal))
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	jsonOut(w, 202, t)
}

func (a *API) downloadNote(w http.ResponseWriter, r *http.Request, _ authInfo) {
	n, err := a.db.DesktopNote(r.PathValue("id"))
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="botora-note.txt"`)
	_, _ = io.WriteString(w, n.Text)
}
