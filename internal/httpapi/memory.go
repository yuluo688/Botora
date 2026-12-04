package httpapi

import (
	"net/http"
	"strings"

	"botora/internal/memory"
)

func (a *API) memoryRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /api/bots/{bot}/memories", a.auth(a.botMemories))
	m.HandleFunc("POST /api/bots/{bot}/memories", a.auth(a.createBotMemory))
	m.HandleFunc("POST /api/bots/{bot}/memories/sweep", a.auth(a.sweepBotMemories))
	m.HandleFunc("GET /api/groups/{group}/memories", a.auth(a.groupMemories))
	m.HandleFunc("POST /api/groups/{group}/memories", a.auth(a.createGroupMemory))
	m.HandleFunc("PATCH /api/memories/{id}", a.auth(a.updateMemoryItem))
	m.HandleFunc("DELETE /api/memories/{id}", a.auth(a.deleteMemoryItem))
	m.HandleFunc("GET /api/memories/{id}/history", a.auth(a.memoryItemHistory))
}

func (a *API) botMemories(w http.ResponseWriter, r *http.Request, _ authInfo) {
	bot := r.PathValue("bot")
	if !a.requireBot(w, r, bot) {
		return
	}
	ms := a.tasks.Memory()
	if ms == nil {
		jsonOut(w, 200, map[string]any{"items": []memory.Memory{}})
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	kind := strings.TrimSpace(r.URL.Query().Get("kind"))
	includeArchived := r.URL.Query().Get("archived") == "1"
	req := memory.SearchQuery{
		Query:           q,
		BotID:           bot,
		Scopes:          []string{memory.ScopeBot},
		IncludeArchived: includeArchived,
		Limit:           100,
	}
	if kind != "" {
		req.Kinds = []string{kind}
	}
	var (
		items []memory.Memory
		err   error
	)
	if q != "" {
		items, err = ms.Search(r.Context(), req)
	} else {
		items, err = ms.List(r.Context(), req)
	}
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	if items == nil {
		items = []memory.Memory{}
	}
	jsonOut(w, 200, map[string]any{"items": items})
}

func (a *API) createBotMemory(w http.ResponseWriter, r *http.Request, _ authInfo) {
	bot := r.PathValue("bot")
	if !a.requireBot(w, r, bot) {
		return
	}
	ms := a.tasks.Memory()
	if ms == nil {
		a.problem(w, r, 503, "memory_unavailable", "记忆引擎未初始化", nil)
		return
	}
	var in struct {
		Content    string  `json:"content"`
		Kind       string  `json:"kind"`
		Keywords   string  `json:"keywords"`
		Importance float64 `json:"importance"`
		Pinned     bool    `json:"pinned"`
	}
	if a.decode(w, r, &in) != nil || strings.TrimSpace(in.Content) == "" {
		a.problem(w, r, 400, "invalid_request", "请填写记忆正文", nil)
		return
	}
	saved, err := ms.Save(r.Context(), memory.Memory{
		BotID:      bot,
		Scope:      memory.ScopeBot,
		Kind:       in.Kind,
		Content:    in.Content,
		Keywords:   in.Keywords,
		Importance: in.Importance,
		Pinned:     in.Pinned,
		SourceType: memory.SourceManual,
		TrustLevel: memory.TrustTrusted,
	})
	if err != nil {
		a.problem(w, r, 400, "invalid_request", err.Error(), nil)
		return
	}
	jsonOut(w, 201, saved)
}

func (a *API) sweepBotMemories(w http.ResponseWriter, r *http.Request, _ authInfo) {
	bot := r.PathValue("bot")
	if !a.requireBot(w, r, bot) {
		return
	}
	ms := a.tasks.Memory()
	if ms == nil {
		jsonOut(w, 200, map[string]int{"archived": 0})
		return
	}
	n, err := ms.SweepDecay(r.Context(), 45)
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	jsonOut(w, 200, map[string]int{"archived": n})
}

func (a *API) groupMemories(w http.ResponseWriter, r *http.Request, _ authInfo) {
	groupID := r.PathValue("group")
	if _, err := a.db.Group(groupID); err != nil {
		a.fail(w, r, err, "找不到该群聊")
		return
	}
	ms := a.tasks.Memory()
	if ms == nil {
		jsonOut(w, 200, map[string]any{"items": []memory.Memory{}})
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	req := memory.SearchQuery{
		Query:   q,
		GroupID: groupID,
		Scopes:  []string{memory.ScopeGroup},
		Limit:   100,
	}
	var (
		items []memory.Memory
		err   error
	)
	if q != "" {
		items, err = ms.Search(r.Context(), req)
	} else {
		items, err = ms.List(r.Context(), req)
	}
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	if items == nil {
		items = []memory.Memory{}
	}
	jsonOut(w, 200, map[string]any{"items": items})
}

func (a *API) createGroupMemory(w http.ResponseWriter, r *http.Request, _ authInfo) {
	groupID := r.PathValue("group")
	if _, err := a.db.Group(groupID); err != nil {
		a.fail(w, r, err, "找不到该群聊")
		return
	}
	ms := a.tasks.Memory()
	if ms == nil {
		a.problem(w, r, 503, "memory_unavailable", "记忆引擎未初始化", nil)
		return
	}
	var in struct {
		Content    string  `json:"content"`
		Kind       string  `json:"kind"`
		Keywords   string  `json:"keywords"`
		Importance float64 `json:"importance"`
		Pinned     bool    `json:"pinned"`
	}
	if a.decode(w, r, &in) != nil || strings.TrimSpace(in.Content) == "" {
		a.problem(w, r, 400, "invalid_request", "请填写群共享记忆正文", nil)
		return
	}
	saved, err := ms.Save(r.Context(), memory.Memory{
		GroupID:    groupID,
		Scope:      memory.ScopeGroup,
		Kind:       in.Kind,
		Content:    in.Content,
		Keywords:   in.Keywords,
		Importance: in.Importance,
		Pinned:     in.Pinned,
		SourceType: memory.SourceManual,
		TrustLevel: memory.TrustTrusted,
	})
	if err != nil {
		a.problem(w, r, 400, "invalid_request", err.Error(), nil)
		return
	}
	jsonOut(w, 201, saved)
}

func (a *API) updateMemoryItem(w http.ResponseWriter, r *http.Request, _ authInfo) {
	id := r.PathValue("id")
	ms := a.tasks.Memory()
	if ms == nil {
		a.problem(w, r, 503, "memory_unavailable", "记忆引擎未初始化", nil)
		return
	}
	var in struct {
		Content *string `json:"content"`
		Kind    string  `json:"kind"`
		Pinned  *bool   `json:"pinned"`
		Action  string  `json:"action"`
	}
	if a.decode(w, r, &in) != nil {
		a.problem(w, r, 400, "invalid_request", "请求参数格式无效", nil)
		return
	}
	if in.Pinned != nil {
		if err := ms.SetPinned(r.Context(), id, *in.Pinned); err != nil {
			a.fail(w, r, err, "找不到指定记忆")
			return
		}
	}
	if in.Content != nil && strings.TrimSpace(*in.Content) != "" {
		updated, err := ms.UpdateContent(r.Context(), id, *in.Content, in.Kind, "user", "人工编辑")
		if err != nil {
			a.problem(w, r, 400, "invalid_request", err.Error(), nil)
			return
		}
		jsonOut(w, 200, updated)
		return
	}
	switch in.Action {
	case "archive":
		if err := ms.Archive(r.Context(), id, "user", "人工归档"); err != nil {
			a.fail(w, r, err, "找不到指定记忆")
			return
		}
	case "restore":
		if err := ms.Restore(r.Context(), id, "user"); err != nil {
			a.fail(w, r, err, "找不到指定记忆")
			return
		}
	}
	item, err := ms.Get(r.Context(), id)
	if err != nil {
		a.fail(w, r, err, "找不到指定记忆")
		return
	}
	jsonOut(w, 200, item)
}

func (a *API) deleteMemoryItem(w http.ResponseWriter, r *http.Request, _ authInfo) {
	id := r.PathValue("id")
	ms := a.tasks.Memory()
	if ms == nil {
		w.WriteHeader(204)
		return
	}
	if err := ms.Delete(r.Context(), id, "user", "人工删除"); err != nil {
		a.fail(w, r, err, "找不到指定记忆")
		return
	}
	w.WriteHeader(204)
}

func (a *API) memoryItemHistory(w http.ResponseWriter, r *http.Request, _ authInfo) {
	id := r.PathValue("id")
	ms := a.tasks.Memory()
	if ms == nil {
		jsonOut(w, 200, map[string]any{"items": []memory.HistoryEntry{}})
		return
	}
	hist, err := ms.History(r.Context(), id, 50)
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	if hist == nil {
		hist = []memory.HistoryEntry{}
	}
	jsonOut(w, 200, map[string]any{"items": hist})
}
