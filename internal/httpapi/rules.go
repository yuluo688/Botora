package httpapi

import (
	"net/http"
	"strings"
	"time"

	"botora/internal/bus"
	"botora/internal/extensions"
	"botora/internal/rules"
)

func (a *API) ruleAndExtensionRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /api/rules", a.auth(a.listRules))
	m.HandleFunc("POST /api/rules", a.auth(a.saveRule))
	m.HandleFunc("DELETE /api/rules/{id}", a.auth(a.deleteRule))
	m.HandleFunc("GET /api/rules/{id}/logs", a.auth(a.ruleLogs))
	m.HandleFunc("GET /api/rules/audit", a.auth(a.auditRules))
	m.HandleFunc("GET /api/bus/events", a.auth(a.recentBusEvents))
	m.HandleFunc("GET /api/extensions", a.auth(a.listExtensions))
	m.HandleFunc("POST /api/extensions", a.auth(a.saveExtension))
	m.HandleFunc("DELETE /api/extensions/{id}", a.auth(a.deleteExtension))
}

func (a *API) listRules(w http.ResponseWriter, r *http.Request, _ authInfo) {
	eng := a.tasks.Rules()
	if eng == nil {
		jsonOut(w, 200, map[string]any{"items": []rules.Rule{}})
		return
	}
	items, err := eng.ListRules(r.Context())
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	botFilter := strings.TrimSpace(r.URL.Query().Get("bot_id"))
	if botFilter != "" {
		var filtered []rules.Rule
		for _, it := range items {
			if it.BotID == "" || it.BotID == botFilter {
				filtered = append(filtered, it)
			}
		}
		items = filtered
	}
	if items == nil {
		items = []rules.Rule{}
	}
	jsonOut(w, 200, map[string]any{"items": items})
}

func (a *API) saveRule(w http.ResponseWriter, r *http.Request, _ authInfo) {
	eng := a.tasks.Rules()
	if eng == nil {
		a.problem(w, r, 503, "rules_unavailable", "事件规则引擎未初始化", nil)
		return
	}
	var in rules.Rule
	if a.decode(w, r, &in) != nil {
		a.problem(w, r, 400, "invalid_request", "规则配置 JSON 格式无效", nil)
		return
	}
	if in.BotID != "" && !a.requireBot(w, r, in.BotID) {
		return
	}
	saved, err := eng.SaveRule(r.Context(), in)
	if err != nil {
		a.problem(w, r, 400, "invalid_rule", err.Error(), nil)
		return
	}
	jsonOut(w, 201, saved)
}

func (a *API) deleteRule(w http.ResponseWriter, r *http.Request, _ authInfo) {
	eng := a.tasks.Rules()
	if eng == nil {
		w.WriteHeader(204)
		return
	}
	if err := eng.DeleteRule(r.Context(), r.PathValue("id")); err != nil {
		a.fail(w, r, err, "")
		return
	}
	w.WriteHeader(204)
}

func (a *API) ruleLogs(w http.ResponseWriter, r *http.Request, _ authInfo) {
	eng := a.tasks.Rules()
	if eng == nil {
		jsonOut(w, 200, map[string]any{"items": []rules.RuleLog{}})
		return
	}
	logs, err := eng.RuleLogs(r.Context(), r.PathValue("id"), 50)
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	if logs == nil {
		logs = []rules.RuleLog{}
	}
	jsonOut(w, 200, map[string]any{"items": logs})
}

func (a *API) auditRules(w http.ResponseWriter, r *http.Request, _ authInfo) {
	eng := a.tasks.Rules()
	if eng == nil {
		jsonOut(w, 200, map[string]any{"items": []rules.RuleAudit{}})
		return
	}
	audits, err := eng.AuditRules(r.Context(), 7*24*time.Hour)
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	if audits == nil {
		audits = []rules.RuleAudit{}
	}
	jsonOut(w, 200, map[string]any{"items": audits})
}

func (a *API) recentBusEvents(w http.ResponseWriter, _ *http.Request, _ authInfo) {
	b := a.tasks.Bus()
	if b == nil {
		jsonOut(w, 200, map[string]any{"items": []bus.Event{}, "stats": bus.Stats{}})
		return
	}
	items := b.Recent(50)
	if items == nil {
		items = []bus.Event{}
	}
	jsonOut(w, 200, map[string]any{"items": items, "stats": b.Stats()})
}

func (a *API) listExtensions(w http.ResponseWriter, r *http.Request, _ authInfo) {
	reg := a.tasks.Extensions()
	if reg == nil {
		jsonOut(w, 200, map[string]any{"items": []extensions.Manifest{}})
		return
	}
	items, err := reg.List(r.Context())
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	if items == nil {
		items = []extensions.Manifest{}
	}
	jsonOut(w, 200, map[string]any{"items": items})
}

func (a *API) saveExtension(w http.ResponseWriter, r *http.Request, _ authInfo) {
	reg := a.tasks.Extensions()
	if reg == nil {
		a.problem(w, r, 503, "extensions_unavailable", "扩展注册表未初始化", nil)
		return
	}
	var in extensions.Manifest
	if a.decode(w, r, &in) != nil {
		a.problem(w, r, 400, "invalid_request", "扩展清单 JSON 格式无效", nil)
		return
	}
	saved, err := reg.Upsert(r.Context(), in)
	if err != nil {
		a.problem(w, r, 400, "invalid_extension", err.Error(), nil)
		return
	}
	jsonOut(w, 201, saved)
}

func (a *API) deleteExtension(w http.ResponseWriter, r *http.Request, _ authInfo) {
	reg := a.tasks.Extensions()
	if reg == nil {
		w.WriteHeader(204)
		return
	}
	if err := reg.Delete(r.Context(), r.PathValue("id")); err != nil {
		a.fail(w, r, err, "")
		return
	}
	w.WriteHeader(204)
}
