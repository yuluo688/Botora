package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"botora/internal/evolution"
	"botora/internal/i18n"
)

func (a *API) evolutionRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /api/evolution/telemetry", a.auth(a.evolutionTelemetry))
	m.HandleFunc("POST /api/evolution/evolve", a.auth(a.triggerEvolution))
	m.HandleFunc("POST /api/evolution/sweep", a.auth(a.sweepEvolutionLifecycle))
	m.HandleFunc("POST /api/skills/{id}/scan", a.auth(a.scanSkill))
	m.HandleFunc("POST /api/skills/{id}/verify", a.auth(a.verifySkill))
	m.HandleFunc("POST /api/skills/{id}/lock", a.auth(a.lockSkill))
}

func (a *API) evolutionTelemetry(w http.ResponseWriter, r *http.Request, _ authInfo) {
	eng := a.tasks.Evolution()
	if eng == nil {
		jsonOut(w, 200, map[string]any{"items": []evolution.SkillTelemetry{}})
		return
	}
	items, err := eng.ListTelemetry(r.Context())
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	if items == nil {
		items = []evolution.SkillTelemetry{}
	}
	jsonOut(w, 200, map[string]any{"items": items})
}

func (a *API) scanSkill(w http.ResponseWriter, r *http.Request, _ authInfo) {
	id := r.PathValue("id")
	if a.settings == nil || a.settings.skills == nil {
		a.problem(w, r, 503, "skills_unavailable", "未启用 Skill 存储", nil)
		return
	}
	item, err := a.settings.skills.GetItem(id)
	if err != nil {
		a.fail(w, r, err, "找不到指定 Skill")
		return
	}
	jsonOut(w, 200, evolution.ScanSkill(item.Name, item.Description, item.Content))
}

func (a *API) verifySkill(w http.ResponseWriter, r *http.Request, _ authInfo) {
	id := r.PathValue("id")
	var in struct {
		BotID          string   `json:"bot_id"`
		SampleInput    string   `json:"sample_input"`
		ExpectContains []string `json:"expect_contains"`
	}
	if a.decode(w, r, &in) != nil {
		a.problem(w, r, 400, "invalid_request", "请求参数格式无效", nil)
		return
	}
	if strings.TrimSpace(in.BotID) != "" && !a.requireBot(w, r, in.BotID) {
		return
	}
	rep, err := a.tasks.VerifyBotSkill(r.Context(), in.BotID, id, in.SampleInput, in.ExpectContains)
	switch {
	case errors.Is(err, evolution.ErrSampleExpectation):
		a.problem(w, r, http.StatusBadRequest, "invalid_sample", err.Error(), nil)
	case errors.Is(err, evolution.ErrVerifierUnavailable), errors.Is(err, evolution.ErrSampleModelUnavailable):
		a.problem(w, r, http.StatusServiceUnavailable, "verification_unavailable", err.Error(), nil)
	case err != nil:
		a.fail(w, r, err, "无法验证 Skill")
	default:
		jsonOut(w, 200, rep)
	}
}

func (a *API) lockSkill(w http.ResponseWriter, r *http.Request, _ authInfo) {
	id := r.PathValue("id")
	eng := a.tasks.Evolution()
	if eng == nil {
		a.problem(w, r, 503, "evolution_unavailable", "进化引擎未初始化", nil)
		return
	}
	var in struct {
		Locked bool `json:"locked"`
	}
	if a.decode(w, r, &in) != nil {
		a.problem(w, r, 400, "invalid_request", "请求参数格式无效", nil)
		return
	}
	if err := eng.SetUserLocked(r.Context(), id, in.Locked); err != nil {
		a.fail(w, r, err, "")
		return
	}
	jsonOut(w, 200, map[string]any{"skill_id": id, "user_locked": in.Locked})
}

func (a *API) triggerEvolution(w http.ResponseWriter, r *http.Request, _ authInfo) {
	eng := a.tasks.Evolution()
	if eng == nil {
		a.problem(w, r, 503, "evolution_unavailable", "进化引擎未初始化", nil)
		return
	}
	var in struct {
		BotID    string `json:"bot_id"`
		MinCases int    `json:"min_cases"`
	}
	if a.decode(w, r, &in) != nil || strings.TrimSpace(in.BotID) == "" {
		a.problem(w, r, 400, "invalid_request", "请指定目标 bot_id", nil)
		return
	}
	if !a.requireBot(w, r, in.BotID) {
		return
	}
	saved, scan, found, err := a.tasks.EvolveBotSkills(r.Context(), in.BotID, in.MinCases)
	if !found && err == nil {
		jsonOut(w, 200, map[string]any{"evolved": false, "reason": i18n.Tr(i18n.FromRequest(r), "暂无达到聚类阈值的待演化轨迹")})
		return
	}
	if err != nil {
		a.problem(w, r, 400, "evolution_failed", err.Error(), map[string]any{"scan": scan})
		return
	}
	jsonOut(w, 201, map[string]any{"evolved": true, "skill": saved, "scan": scan})
}

func (a *API) sweepEvolutionLifecycle(w http.ResponseWriter, r *http.Request, _ authInfo) {
	eng := a.tasks.Evolution()
	if eng == nil {
		jsonOut(w, 200, map[string]int{"swept": 0})
		return
	}
	n, err := eng.SweepLifecycle(r.Context(), 30)
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	jsonOut(w, 200, map[string]int{"swept": n})
}
