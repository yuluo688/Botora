package httpapi

import (
	"errors"
	"net/http"
	"os"
	"strings"

	"botora/internal/skill"
)

func (a *API) skillStore() (*skill.Store, error) {
	if a.settings != nil && a.settings.skills != nil {
		return a.settings.skills, nil
	}
	if a.db == nil || a.db.DataDir() == "" {
		return nil, errors.New("Skill 存储目录不可用")
	}
	return skill.NewStoreWithLimit(a.db.DataDir(), a.limits().SkillMaxBytes)
}

func (a *API) listSkills(w http.ResponseWriter, r *http.Request, _ authInfo) {
	st, err := a.skillStore()
	if err != nil {
		a.problem(w, r, 500, "storage_error", err.Error(), nil)
		return
	}
	items, err := st.ListItems()
	if err != nil {
		a.problem(w, r, 500, "storage_error", "无法读取 Skill 列表", nil)
		return
	}
	jsonOut(w, 200, map[string]any{"skills": items})
}

func (a *API) saveSkill(w http.ResponseWriter, r *http.Request, _ authInfo) {
	st, err := a.skillStore()
	if err != nil {
		a.problem(w, r, 500, "storage_error", err.Error(), nil)
		return
	}
	var in skill.Item
	if err := decodeLimit(w, r, &in, a.limits().SkillJSONMaxBytes()); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			a.problem(w, r, 413, "file_too_large", "Skill 内容超过大小限制", nil)
			return
		}
		a.problem(w, r, 400, "invalid_request", "Skill 参数格式无效", nil)
		return
	}
	if pathID := strings.TrimSpace(r.PathValue("id")); pathID != "" {
		in.ID = pathID
	}
	saved, err := st.SaveItem(in)
	if err != nil {
		a.problem(w, r, 400, "invalid_skill", err.Error(), nil)
		return
	}
	jsonOut(w, 200, saved)
}

func (a *API) deleteSkill(w http.ResponseWriter, r *http.Request, _ authInfo) {
	st, err := a.skillStore()
	if err != nil {
		a.problem(w, r, 500, "storage_error", err.Error(), nil)
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	err = st.DeleteItem(id)
	if errors.Is(err, os.ErrNotExist) {
		a.problem(w, r, 404, "not_found", "Skill 不存在", nil)
		return
	}
	if err != nil {
		a.problem(w, r, 400, "invalid_skill", err.Error(), nil)
		return
	}
	jsonOut(w, 200, map[string]bool{"deleted": true})
}
