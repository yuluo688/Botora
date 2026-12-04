package httpapi

import "net/http"

func (a *API) runtime(w http.ResponseWriter, r *http.Request, _ authInfo) {
	usage := a.tasks.Usage()
	states, err := a.db.TaskCounts()
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	jsonOut(w, http.StatusOK, map[string]any{"limits_and_usage": usage, "task_states": states})
}
