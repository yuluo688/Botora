package httpapi

import (
	"net/http"
	"strconv"
)

func (a *API) tokenUsage(w http.ResponseWriter, r *http.Request, _ authInfo) {
	if !a.tasks.TokenUsageEnabled() {
		a.problem(w, r, 403, "token_usage_disabled", "Token 用量统计已关闭", nil)
		return
	}
	var since int64
	if q := r.URL.Query().Get("since"); q != "" {
		var err error
		since, err = strconv.ParseInt(q, 10, 64)
		if err != nil || since < 0 {
			a.problem(w, r, 400, "invalid_request", "用量统计的起始时间无效", nil)
			return
		}
	}
	report, err := a.db.TokenUsage(r.Context(), since)
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	jsonOut(w, 200, report)
}
