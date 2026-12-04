package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"botora/internal/store"
)

func validText(text string, max int) bool {
	return text != "" && utf8.RuneCountInString(text) <= max && !strings.ContainsRune(text, 0)
}

func (a *API) workflowRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /api/routines", a.auth(a.allRoutines))
	m.HandleFunc("GET /api/bots/{bot}/routines", a.auth(a.routines))
	m.HandleFunc("GET /api/bots/{bot}/routines/{routine}/runs", a.auth(a.routineRuns))
	m.HandleFunc("PATCH /api/bots/{bot}/routines/{routine}", a.auth(a.routine))
	m.HandleFunc("DELETE /api/bots/{bot}/routines/{routine}", a.auth(a.routine))
	a.memoryRoutes(m)
	a.evolutionRoutes(m)
	a.ruleAndExtensionRoutes(m)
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
	if a.decode(w, r, &in) != nil || in.Enabled == nil {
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
