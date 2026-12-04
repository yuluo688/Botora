package httpapi

import (
	"database/sql"
	"errors"
	"net/http"

	"botora/internal/i18n"
	"botora/internal/store"
	"botora/internal/tasks"
)

func (a *API) bots(w http.ResponseWriter, r *http.Request, _ authInfo) {
	b, err := a.db.Bots()
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	localizeBots(i18n.FromRequest(r), b)
	jsonOut(w, 200, b)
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
	filteredEvents := make([]store.Event, 0, len(e))
	for _, ev := range e {
		if ev.Type == "message_quote" {
			continue
		}
		filteredEvents = append(filteredEvents, ev)
	}
	e = filteredEvents
	actions := []string{}
	var reply string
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
	switch t.State {
	case "running":
		if (t.Automate || t.Kind == store.KindChat) && a.tasks.BrowserReady(t.ID) {
			actions = append(actions, "takeover")
		}
		actions = append(actions, "cancel")
	case "waiting_user":
		actions = append(actions, "takeover", "cancel")
	case "manual":
		actions = append(actions, "takeover", "release", "cancel")
	case "queued", "pausing", "interrupted":
		actions = append(actions, "cancel")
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
	loc := i18n.FromRequest(r)
	localizeTask(loc, &t)
	localizeEvents(loc, e)
	jsonOut(w, 200, struct {
		store.Task
		Events        []store.Event              `json:"recent_events"`
		Actions       []string                   `json:"allowed_actions"`
		Browse        string                     `json:"browse_artifact_url,omitempty"`
		Evidence      string                     `json:"browse_evidence,omitempty"`
		Screenshot    *store.ScreenshotInfo      `json:"screenshot,omitempty"`
		Reply         string                     `json:"reply,omitempty"`
		Attachments   []store.TaskAttachmentInfo `json:"attachments,omitempty"`
		InputImages   []store.ChatImageInfo      `json:"input_images,omitempty"`
		InputFiles    []store.ChatInputFileInfo  `json:"input_files,omitempty"`
		Exchanges     []store.BotExchange        `json:"exchanges,omitempty"`
		TokenUsage    *store.TokenUsageTotals    `json:"token_usage,omitempty"`
		CanDraftSkill bool                       `json:"can_draft_skill,omitempty"`
	}{t, e, actions, browse.URL, browse.Evidence, screenshot, reply, attachments, inputImages, inputFiles, exchanges, tokenUsage, canDraftSkill})
}

func (a *API) action(kind string) authenticated {
	return func(w http.ResponseWriter, r *http.Request, auth authInfo) {
		var in struct {
			Version       int    `json:"version"`
			TaskID        string `json:"task_id"`
			SavedRevision string `json:"saved_revision"`
		}
		if a.decode(w, r, &in) != nil {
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
			if bot == "" || len(in.SavedRevision) != 48 || id != "" || in.Version != 0 {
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
		case "cancel":
			t, err = a.tasks.Cancel(id, in.Version)
		}
		if err != nil {
			a.fail(w, r, err, id)
			return
		}
		localizeTask(i18n.FromRequest(r), &t)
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
		localizeWorkspaceView(i18n.FromRequest(r), &view)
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
	if a.decode(w, r, &input) != nil || len(input.Revision) != 48 || !input.Confirm {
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
