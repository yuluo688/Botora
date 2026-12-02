package httpapi

import (
	"net/http"
	"strings"

	"botora/internal/browser"
)

func (a *API) playbookRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /api/bots/{bot}/playbooks", a.auth(a.listPlaybooks))
	m.HandleFunc("POST /api/bots/{bot}/playbooks", a.auth(a.savePlaybook))
}

func (a *API) listPlaybooks(w http.ResponseWriter, r *http.Request, _ authInfo) {
	bot := r.PathValue("bot")
	if !a.requireBot(w, r, bot) {
		return
	}
	ps := a.tasks.Playbooks()
	if ps == nil {
		jsonOut(w, 200, map[string]any{"items": []browser.Playbook{}})
		return
	}
	items, err := ps.ListPlaybooks(r.Context(), bot)
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	if items == nil {
		items = []browser.Playbook{}
	}
	jsonOut(w, 200, map[string]any{"items": items})
}

func (a *API) savePlaybook(w http.ResponseWriter, r *http.Request, _ authInfo) {
	bot := r.PathValue("bot")
	if !a.requireBot(w, r, bot) {
		return
	}
	ps := a.tasks.Playbooks()
	if ps == nil {
		a.problem(w, r, 503, "playbooks_unavailable", "浏览器路径记忆存储未初始化", nil)
		return
	}
	var in browser.Playbook
	if decode(w, r, &in) != nil || strings.TrimSpace(in.Name) == "" {
		a.problem(w, r, 400, "invalid_request", "请填写路径脚本名称", nil)
		return
	}
	in.BotID = bot
	saved, err := ps.SavePlaybook(r.Context(), in)
	if err != nil {
		a.problem(w, r, 400, "invalid_request", err.Error(), nil)
		return
	}
	jsonOut(w, 201, saved)
}
