package httpapi

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"

	"botora/internal/store"
	"botora/internal/tasks"
)

func (a *API) bots(w http.ResponseWriter, r *http.Request, _ authInfo) {
	b, err := a.db.Bots()
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	jsonOut(w, 200, b)
}

func (a *API) submit(w http.ResponseWriter, r *http.Request, _ authInfo) {
	var in struct {
		Goal string   `json:"goal"`
		Key  string   `json:"client_request_id"`
		Caps []string `json:"capabilities"`
	}
	bot := r.PathValue("bot")
	if !a.requireBot(w, r, bot) {
		return
	}
	if decode(w, r, &in) != nil {
		a.problem(w, r, 400, "invalid_request", "任务格式无效", nil)
		return
	}
	in.Goal = strings.TrimSpace(in.Goal)
	in.Key = strings.TrimSpace(in.Key)
	if in.Key == "" || len(in.Key) > 128 || len(in.Caps) > 1 || (len(in.Caps) == 1 && in.Caps[0] != "browser") {
		a.problem(w, r, 400, "invalid_request", "请输入请求编号；当前仅支持浏览器任务", nil)
		return
	}
	if in.Goal == "" || len(in.Goal) > 4096 {
		a.problem(w, r, 400, "invalid_request", "内置测试需要填写目标", nil)
		return
	}
	t, err := a.db.Submit(bot, in.Key, in.Goal)
	if err != nil {
		a.fail(w, r, err, t.ID)
		return
	}
	jsonOut(w, 202, t)
}

func (a *API) task(w http.ResponseWriter, r *http.Request, _ authInfo) {
	id := r.PathValue("id")
	t, err := a.db.Task(id)
	if err != nil {
		a.fail(w, r, err, id)
		return
	}
	e, err := a.db.Events(id, 0)
	if err != nil {
		a.fail(w, r, err, id)
		return
	}
	actions := []string{}
	var reply string
	var authorizedRead bool
	var attachments []store.TaskAttachmentInfo
	if t.IsChat() && (t.State == "succeeded" || t.State == "failed") {
		reply, err = a.db.ChatReply(id)
		if err != nil {
			a.fail(w, r, err, id)
			return
		}
		attachments, err = a.db.TaskAttachmentInfos(r.Context(), t.BotID, id)
		if err != nil {
			a.fail(w, r, err, id)
			return
		}
		authorizedRead, err = a.db.IsAuthorizedRead(id)
		if err != nil {
			a.fail(w, r, err, id)
			return
		}
	}
	browse, err := a.db.BrowseReceipt(id)
	if err != nil {
		a.fail(w, r, err, id)
		return
	}
	screenshot, err := a.db.ScreenshotInfo(id)
	if err != nil {
		a.fail(w, r, err, id)
		return
	}
	lesson, err := a.db.Lesson(id)
	if err != nil {
		a.fail(w, r, err, id)
		return
	}
	var patch *store.WorkPatch
	var noteSHA string
	if t.Kind == store.KindPatch {
		value, err := a.db.WorkPatch(id)
		if err != nil {
			a.fail(w, r, err, id)
			return
		}
		patch = &value
	}
	if (t.Kind == store.KindDesktop && t.State == "succeeded") || (t.Kind == store.KindChat && (t.State == "succeeded" || t.State == "failed")) {
		note, err := a.db.DesktopNote(id)
		if err != nil && !(t.Kind == store.KindChat && errors.Is(err, sql.ErrNoRows)) {
			a.fail(w, r, err, id)
			return
		}
		noteSHA = note.SHA256
	}
	parent, child, err := a.db.HandoffLinks(id)
	if err != nil {
		a.fail(w, r, err, id)
		return
	}
	switch t.State {
	case "running":
		if t.Kind == store.KindFixture || ((t.Automate || t.Kind == store.KindChat) && a.tasks.BrowserReady(t.ID)) {
			actions = append(actions, "takeover")
		}
		actions = append(actions, "cancel")
	case "waiting_user":
		if t.Kind != store.KindDesktop || a.tasks.DesktopEnabled() {
			actions = append(actions, "takeover")
		}
		actions = append(actions, "cancel")
	case "manual":
		actions = append(actions, "takeover", "release", "cancel")
	case "queued", "pausing", "interrupted":
		actions = append(actions, "cancel")
	}
	authorizedSource := ""
	if authorizedRead && t.State == "succeeded" {
		authorizedSource = store.AuthorizedSource(reply)
	}
	inputImages, _ := a.db.TaskInputImageInfos(id)
	inputFiles, _ := a.db.TaskInputFileInfos(id)
	exchanges, _ := a.db.BotExchanges(id)
	var tokenUsage *store.TokenUsageTotals
	if a.tasks.TokenUsageEnabled() {
		usage, err := a.db.TaskTokenUsage(r.Context(), id)
		if err != nil {
			a.fail(w, r, err, id)
			return
		}
		if usage.Responses > 0 {
			tokenUsage = &usage
		}
	}
	var canDraftSkill bool
	if a.settings != nil && t.State == "succeeded" {
		_, err := a.db.SkillDraftSource(r.Context(), id)
		if errors.Is(err, sql.ErrNoRows) {
			_, err = a.db.SkillDraft(r.Context(), id)
		}
		canDraftSkill = err == nil
	}
	jsonOut(w, 200, struct {
		store.Task
		Events           []store.Event              `json:"recent_events"`
		Actions          []string                   `json:"allowed_actions"`
		Parent           string                     `json:"handoff_parent,omitempty"`
		Child            string                     `json:"handoff_child,omitempty"`
		Patch            *store.WorkPatch           `json:"work_patch,omitempty"`
		Browse           string                     `json:"browse_artifact_url,omitempty"`
		Evidence         string                     `json:"browse_evidence,omitempty"`
		Screenshot       *store.ScreenshotInfo      `json:"screenshot,omitempty"`
		Reply            string                     `json:"reply,omitempty"`
		Attachments      []store.TaskAttachmentInfo `json:"attachments,omitempty"`
		Lesson           []store.LessonStep         `json:"lesson,omitempty"`
		CanTeach         bool                       `json:"can_teach,omitempty"`
		NoteSHA          string                     `json:"note_sha256,omitempty"`
		AuthorizedRead   bool                       `json:"authorized_read,omitempty"`
		AuthorizedSource string                     `json:"authorized_source_url,omitempty"`
		InputImages      []store.ChatImageInfo      `json:"input_images,omitempty"`
		InputFiles       []store.ChatInputFileInfo  `json:"input_files,omitempty"`
		Exchanges        []store.BotExchange        `json:"exchanges,omitempty"`
		TokenUsage       *store.TokenUsageTotals    `json:"token_usage,omitempty"`
		CanDraftSkill    bool                       `json:"can_draft_skill,omitempty"`
	}{t, e, actions, parent, child, patch, browse.URL, browse.Evidence, screenshot, reply, attachments, lesson, len(lesson) == 0 && a.tasks.CanTeach(id), noteSHA, authorizedRead, authorizedSource, inputImages, inputFiles, exchanges, tokenUsage, canDraftSkill})
}

func (a *API) action(kind string) authenticated {
	return func(w http.ResponseWriter, r *http.Request, auth authInfo) {
		var in struct {
			Version       int    `json:"version"`
			TaskID        string `json:"task_id"`
			SavedRevision string `json:"saved_revision"`
		}
		if decode(w, r, &in) != nil {
			a.problem(w, r, 400, "invalid_request", "操作格式无效", nil)
			return
		}
		id := r.PathValue("id")
		bot := r.PathValue("bot")
		if bot != "" {
			if !a.requireBot(w, r, bot) {
				return
			}
			id = in.TaskID
		}
		if in.SavedRevision != "" {
			if kind == "authorize-login-read" || bot == "" || len(in.SavedRevision) != 48 || id != "" || in.Version != 0 {
				a.problem(w, r, 400, "invalid_request", "需要当前保存的工作区版本", nil)
				return
			}
			a.savedWorkspaceAction(w, r, kind, bot, in.SavedRevision, auth.owner)
			return
		}
		if in.Version < 1 {
			a.problem(w, r, 400, "invalid_request", "需要当前任务版本", nil)
			return
		}
		task, err := a.db.Task(id)
		if err != nil {
			a.fail(w, r, err, id)
			return
		}
		if bot != "" && task.BotID != bot {
			a.fail(w, r, sql.ErrNoRows, "")
			return
		}
		var t store.Task
		var token string
		switch kind {
		case "takeover":
			t, token, err = a.tasks.TakeoverBot(bot, id, in.Version, auth.owner)
		case "release":
			t, err = a.tasks.ReleaseBot(bot, id, in.Version, auth.owner)
		case "authorize-login-read":
			t, err = a.tasks.AuthorizeLoginRead(bot, id, in.Version, auth.owner)
		case "cancel":
			t, err = a.tasks.Cancel(id, in.Version)
		}
		if err != nil {
			a.fail(w, r, err, id)
			return
		}
		jsonOut(w, 200, struct {
			store.Task
			Token string `json:"token,omitempty"`
		}{t, token})
	}
}

func (a *API) workspace(w http.ResponseWriter, r *http.Request, info authInfo) {
	bot := r.PathValue("bot")
	if a.requireBot(w, r, bot) {
		view, err := a.tasks.Workspace(bot, info.owner)
		if err != nil {
			a.fail(w, r, err, "")
			return
		}
		jsonOut(w, 200, view)
	}
}

func (a *API) restoreWorkspace(w http.ResponseWriter, r *http.Request, _ authInfo) {
	bot := r.PathValue("bot")
	if !a.requireBot(w, r, bot) {
		return
	}
	var input struct {
		Revision string `json:"revision"`
		Confirm  bool   `json:"confirm"`
	}
	if decode(w, r, &input) != nil || len(input.Revision) != 48 || !input.Confirm {
		a.problem(w, r, 400, "invalid_request", "请确认重新打开浏览器标签", nil)
		return
	}
	if err := a.tasks.RestoreWorkspace(r.Context(), bot, input.Revision); err != nil {
		a.fail(w, r, err, "")
		return
	}
	jsonOut(w, 200, map[string]bool{"restored": true})
}

func (a *API) savedWorkspaceAction(w http.ResponseWriter, r *http.Request, kind, bot, revision, owner string) {
	if a.tasks == nil {
		a.fail(w, r, tasks.ErrControl, "")
		return
	}
	var token string
	var err error
	switch kind {
	case "takeover":
		token, err = a.tasks.TakeoverSavedWorkspace(r.Context(), bot, revision, owner)
	case "release":
		err = a.tasks.ReleaseSavedWorkspace(r.Context(), bot, revision, owner)
	}
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	jsonOut(w, 200, struct {
		Token string `json:"token,omitempty"`
	}{token})
}
