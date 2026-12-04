package httpapi

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"botora/internal/skill"
	"botora/internal/store"
	"botora/internal/tasks"
	"botora/internal/workspace"
)

type skillDraftView struct {
	Draft    store.SkillDraft            `json:"draft"`
	Versions []store.SkillVersionSummary `json:"versions"`
	Diff     string                      `json:"diff"`
}

func (a *API) skillDraftRoutes(m *http.ServeMux) {
	m.HandleFunc("POST /api/tasks/{id}/skill-draft", a.auth(a.createSkillDraft))
	m.HandleFunc("GET /api/skill-drafts", a.auth(a.listSkillDrafts))
	m.HandleFunc("GET /api/skill-drafts/{id}", a.auth(a.getSkillDraft))
	m.HandleFunc("PUT /api/skill-drafts/{id}", a.auth(a.saveSkillDraft))
	m.HandleFunc("POST /api/skill-drafts/{id}/trial", a.auth(a.trialSkillDraft))
	m.HandleFunc("POST /api/skill-drafts/{id}/publish", a.auth(a.publishSkillDraft))
	m.HandleFunc("GET /api/skill-drafts/{id}/versions/{version}", a.auth(a.getSkillVersion))
	m.HandleFunc("PUT /api/skill-drafts/{id}/bindings/{bot}", a.auth(a.bindSkillVersion))
}

func (a *API) listSkillDrafts(w http.ResponseWriter, r *http.Request, _ authInfo) {
	items, err := a.db.SkillDrafts(r.Context())
	if err != nil {
		a.skillDraftError(w, r, err)
		return
	}
	jsonOut(w, 200, items)
}

func (a *API) createSkillDraft(w http.ResponseWriter, r *http.Request, _ authInfo) {
	ctx, id := r.Context(), r.PathValue("id")
	draft, err := a.db.SkillDraft(ctx, id)
	if err == nil {
		a.writeSkillDraft(w, r, draft)
		return
	}
	if !errors.Is(err, sql.ErrNoRows) {
		a.skillDraftError(w, r, err)
		return
	}
	source, err := a.db.SkillDraftSource(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		a.problem(w, r, 409, "skill_source_unavailable", "只能从可读取的已完成任务起草 Skill", nil)
		return
	}
	if err != nil {
		a.skillDraftError(w, r, err)
		return
	}
	markdown, err := a.tasks.DraftSkill(ctx, id, source)
	if err != nil {
		a.skillDraftError(w, r, err)
		return
	}
	item, markdown, err := skill.ParseDraftWithLimit(id, markdown, a.limits().SkillMaxBytes)
	if err != nil {
		a.skillDraftError(w, r, tasks.SkillModelError{Message: err.Error()})
		return
	}
	draft, err = a.db.CreateSkillDraft(ctx, id, item.Name, markdown)
	if err != nil {
		a.skillDraftError(w, r, err)
		return
	}
	a.writeSkillDraft(w, r, draft)
}

func (a *API) getSkillDraft(w http.ResponseWriter, r *http.Request, _ authInfo) {
	draft, err := a.db.SkillDraft(r.Context(), r.PathValue("id"))
	if err != nil {
		a.skillDraftError(w, r, err)
		return
	}
	a.writeSkillDraft(w, r, draft)
}

func (a *API) saveSkillDraft(w http.ResponseWriter, r *http.Request, _ authInfo) {
	var in struct {
		Revision int                  `json:"revision"`
		Markdown string               `json:"markdown"`
		Examples []store.SkillExample `json:"examples"`
	}
	l := a.limits()
	if err := decodeLimit(w, r, &in, l.SkillJSONMaxBytes()); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			a.problem(w, r, 413, "file_too_large", "Skill 草稿请求体过大", nil)
			return
		}
		a.problem(w, r, 400, "invalid_request", "草稿格式无效，最多保存 16 个样例", nil)
		return
	}
	if in.Revision < 1 || len(in.Examples) > 16 {
		a.problem(w, r, 400, "invalid_request", "草稿格式无效，最多保存 16 个样例", nil)
		return
	}
	if in.Examples == nil {
		in.Examples = []store.SkillExample{}
	}
	for i := range in.Examples {
		ex := &in.Examples[i]
		ex.Name = strings.TrimSpace(ex.Name)
		ex.Input = strings.TrimSpace(strings.ReplaceAll(ex.Input, "\r\n", "\n"))
		ex.Expected = strings.TrimSpace(strings.ReplaceAll(ex.Expected, "\r\n", "\n"))
		if !validText(ex.Name, 80) || ex.Input == "" || len(ex.Input) > 8192 || len(ex.Expected) > 8192 ||
			!workspace.ValidContentWithLimit(ex.Input, 8192) || !workspace.ValidContentWithLimit(ex.Expected, 8192) {
			a.problem(w, r, 400, "invalid_example", "请填写样例名称和输入，输入及预期结果各不超过 8 KiB", nil)
			return
		}
	}
	id := r.PathValue("id")
	item, markdown, err := skill.ParseDraftWithLimit(id, in.Markdown, l.SkillMaxBytes)
	if err != nil {
		a.problem(w, r, 400, "invalid_skill", err.Error(), nil)
		return
	}
	draft, err := a.db.SaveSkillDraft(r.Context(), id, in.Revision, item.Name, markdown, in.Examples)
	if err != nil {
		a.skillDraftError(w, r, err)
		return
	}
	a.writeSkillDraft(w, r, draft)
}

func (a *API) trialSkillDraft(w http.ResponseWriter, r *http.Request, _ authInfo) {
	var in struct {
		Revision int    `json:"revision"`
		BotID    string `json:"bot_id"`
		Example  *int   `json:"example"`
	}
	if a.decode(w, r, &in) != nil || in.Revision < 1 || in.BotID == "" || in.Example == nil || *in.Example < 0 {
		a.problem(w, r, 400, "invalid_request", "请选择试跑 Bot 和已保存的样例", nil)
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	draft, err := a.db.SkillDraft(ctx, id)
	if err != nil {
		a.skillDraftError(w, r, err)
		return
	}
	if draft.Revision != in.Revision {
		a.skillDraftError(w, r, store.ErrSkillDraftChanged)
		return
	}
	if *in.Example >= len(draft.Examples) {
		a.problem(w, r, 400, "invalid_example", "该样例不存在，请重新选择", nil)
		return
	}
	example := draft.Examples[*in.Example]
	output, err := a.tasks.RunSkillExample(ctx, in.BotID, draft.Markdown, example.Input)
	if err != nil {
		a.skillDraftError(w, r, err)
		return
	}
	jsonOut(w, 200, map[string]string{"output": output, "expected": example.Expected})
}

func (a *API) publishSkillDraft(w http.ResponseWriter, r *http.Request, _ authInfo) {
	var in struct {
		Revision int                  `json:"revision"`
		Targets  []store.SkillBinding `json:"targets"`
	}
	if a.decode(w, r, &in) != nil || in.Revision < 1 || len(in.Targets) == 0 {
		a.problem(w, r, 400, "invalid_request", "请选择要发布到的 Bot", nil)
		return
	}
	draft, err := a.db.PublishSkillDraft(r.Context(), r.PathValue("id"), in.Revision, in.Targets)
	if err != nil {
		a.skillDraftError(w, r, err)
		return
	}
	a.writeSkillDraft(w, r, draft)
}

func (a *API) getSkillVersion(w http.ResponseWriter, r *http.Request, _ authInfo) {
	version, err := strconv.Atoi(r.PathValue("version"))
	if err != nil || version < 1 {
		a.skillDraftError(w, r, sql.ErrNoRows)
		return
	}
	item, err := a.db.SkillVersion(r.Context(), r.PathValue("id"), version)
	if err != nil {
		a.skillDraftError(w, r, err)
		return
	}
	jsonOut(w, 200, item)
}

func (a *API) bindSkillVersion(w http.ResponseWriter, r *http.Request, _ authInfo) {
	var in struct {
		Current *int `json:"current"`
		Version *int `json:"version"`
	}
	if a.decode(w, r, &in) != nil || in.Current == nil || in.Version == nil || *in.Current < 0 || *in.Version < 0 {
		a.problem(w, r, 400, "invalid_request", "请选择要使用的 Skill 版本", nil)
		return
	}
	current := store.SkillBinding{BotID: r.PathValue("bot"), Version: *in.Current}
	draft, err := a.db.SetSkillBinding(r.Context(), r.PathValue("id"), current, *in.Version)
	if err != nil {
		a.skillDraftError(w, r, err)
		return
	}
	a.writeSkillDraft(w, r, draft)
}

func (a *API) writeSkillDraft(w http.ResponseWriter, r *http.Request, draft store.SkillDraft) {
	ctx := r.Context()
	versions, err := a.db.SkillVersions(ctx, draft.TaskID, draft.LatestVersion)
	if err != nil {
		a.skillDraftError(w, r, err)
		return
	}
	var base string
	if draft.LatestVersion > 0 {
		latest, err := a.db.SkillVersion(ctx, draft.TaskID, draft.LatestVersion)
		if err != nil {
			a.skillDraftError(w, r, err)
			return
		}
		base = latest.Markdown
	}
	var diff string
	if base != draft.Markdown {
		diff, err = workspace.Diff("SKILL.md", base, draft.Markdown)
		if err != nil {
			a.skillDraftError(w, r, err)
			return
		}
	}
	jsonOut(w, 200, skillDraftView{Draft: draft, Versions: versions, Diff: diff})
}

func (a *API) skillDraftError(w http.ResponseWriter, r *http.Request, err error) {
	var modelErr tasks.SkillModelError
	switch {
	case errors.Is(err, sql.ErrNoRows):
		a.problem(w, r, 404, "not_found", "Skill 草稿或版本不存在", nil)
	case errors.Is(err, store.ErrSkillDraftChanged), errors.Is(err, store.ErrSkillBindingChanged):
		a.problem(w, r, 409, "skill_changed", err.Error(), nil)
	case errors.Is(err, store.ErrSkillTargetUnavailable), errors.Is(err, tasks.ErrSkillModelUnavailable):
		a.problem(w, r, 409, "skill_conflict", err.Error(), nil)
	case errors.As(err, &modelErr):
		a.problem(w, r, 502, "skill_model_error", modelErr.Message, nil)
	default:
		a.fail(w, r, err, "")
	}
}
