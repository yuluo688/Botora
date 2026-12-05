package httpapi

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"botora/internal/botid"
	"botora/internal/browser"
	"botora/internal/i18n"
	"botora/internal/limits"
	"botora/internal/skill"
	"botora/internal/store"
)

type botFields struct {
	Name            string               `json:"name"`
	Role            string               `json:"role"`
	Appearance      *store.BotAppearance `json:"appearance,omitempty"`
	ModelProviderID *string              `json:"model_provider_id,omitempty"`
	ModelID         *string              `json:"model_id,omitempty"`
	ReasoningEffort *string              `json:"reasoning_effort,omitempty"`
	MCPServers      *[]string            `json:"mcp_servers,omitempty"`
	Skills          *[]string            `json:"skills,omitempty"`
	HostControl     *string              `json:"host_control,omitempty"`
}

func validIDList(list *[]string, isSkill bool) bool {
	if list == nil {
		return true
	}
	if len(*list) > 64 {
		return false
	}
	cleaned := make([]string, 0, len(*list))
	seen := make(map[string]bool, len(*list))
	for _, raw := range *list {
		v := strings.TrimSpace(raw)
		if v == "" || seen[v] {
			continue
		}
		if isSkill && !skill.ValidID(v) {
			return false
		}
		if !validText(v, 80) {
			return false
		}
		seen[v] = true
		cleaned = append(cleaned, v)
	}
	*list = cleaned
	return true
}

func (in *botFields) valid() bool {
	in.Name, in.Role = strings.TrimSpace(in.Name), strings.TrimSpace(in.Role)
	if !(in.Name != "" && utf8.RuneCountInString(in.Name) <= 40 && utf8.RuneCountInString(in.Role) <= 500 && !strings.ContainsAny(in.Name, "\r\n\x00") && !strings.ContainsRune(in.Role, 0)) {
		return false
	}
	if in.ModelProviderID != nil || in.ModelID != nil {
		if in.ModelProviderID == nil || in.ModelID == nil {
			return false
		}
		p, m := strings.TrimSpace(*in.ModelProviderID), strings.TrimSpace(*in.ModelID)
		*in.ModelProviderID, *in.ModelID = p, m
		if (p == "") != (m == "") {
			return false
		}
		if p != "" && (!validText(p, 128) || !validText(m, 256)) {
			return false
		}
	}
	if in.ReasoningEffort != nil {
		effort := strings.TrimSpace(*in.ReasoningEffort)
		*in.ReasoningEffort = effort
		if !store.ValidReasoningEffort(effort) {
			return false
		}
	}
	if in.HostControl != nil {
		hc := strings.TrimSpace(*in.HostControl)
		*in.HostControl = hc
		if !store.ValidHostControl(hc) {
			return false
		}
	}
	if in.Appearance != nil {
		in.Appearance.ImageID = strings.TrimSpace(in.Appearance.ImageID)
	}
	return (in.Appearance == nil || in.Appearance.Valid()) && validIDList(in.MCPServers, false) && validIDList(in.Skills, true)
}

func (in botFields) config() store.BotConfigUpdate {
	return store.BotConfigUpdate{
		Appearance: in.Appearance, ModelProviderID: in.ModelProviderID, ModelID: in.ModelID,
		ReasoningEffort: in.ReasoningEffort, MCPServers: in.MCPServers, Skills: in.Skills, HostControl: in.HostControl,
	}
}

func (a *API) createBot(w http.ResponseWriter, r *http.Request, info authInfo) {
	var in struct {
		botFields
		Key string `json:"client_request_id"`
	}
	if a.decode(w, r, &in) != nil || !in.valid() || !validText(strings.TrimSpace(in.Key), 80) {
		a.problem(w, r, 400, "invalid_request", "请填写 Bot 名称（1–40 字符）、分工（最多 500 字符）和请求编号", nil)
		return
	}
	key := strings.TrimSpace(in.Key)
	req := store.BotCreation{Key: key, Name: in.Name, RequestedRole: in.Role, Config: in.config(), Owner: info.owner}
	if existing, found, err := a.db.FindBotRequest(req); err != nil {
		a.chatError(w, r, err)
		return
	} else if found {
		jsonOut(w, 201, existing)
		return
	}

	var providerID, modelID string
	if in.ModelProviderID != nil && in.ModelID != nil {
		providerID, modelID = *in.ModelProviderID, *in.ModelID
	}
	loc := i18n.FromRequest(r)
	effectiveRole, welcome := in.Role, ""
	if a.tasks != nil {
		effectiveRole, welcome = a.tasks.PrepareBotProfile(i18n.WithLocale(r.Context(), loc), in.Name, in.Role, providerID, modelID)
	} else {
		if effectiveRole == "" {
			effectiveRole = store.GenerateDefaultRoleForLocale(in.Name, loc)
		}
		welcome = store.DefaultBotWelcomeForLocale(in.Name, effectiveRole, loc)
	}

	req.Role, req.Welcome = effectiveRole, welcome
	b, _, err := a.db.CreateBotWithRequest(req)
	if err != nil {
		a.chatError(w, r, err)
		return
	}
	jsonOut(w, 201, b)
}

func (a *API) updateBot(w http.ResponseWriter, r *http.Request, info authInfo) {
	var in botFields
	if a.decode(w, r, &in) != nil {
		a.problem(w, r, 400, "invalid_request", "Bot 设置格式无效", nil)
		return
	}
	if !in.valid() {
		a.problem(w, r, 400, "invalid_request", "Bot 名称需为 1–40 个字符，分工不超过 500 个字符", nil)
		return
	}
	patch := in.config()
	patch.Name, patch.Role, patch.Owner = &in.Name, &in.Role, info.owner
	b, err := a.db.UpdateBotConfig(r.PathValue("bot"), patch)
	if err != nil {
		a.chatError(w, r, err)
		return
	}
	jsonOut(w, 200, b)
}

func (a *API) conversation(w http.ResponseWriter, r *http.Request, _ authInfo) {
	var before int64
	if q := r.URL.Query().Get("before"); q != "" {
		var err error
		if before, err = strconv.ParseInt(q, 10, 64); err != nil || before < 1 {
			a.problem(w, r, 400, "invalid_request", "无效的历史消息位置", nil)
			return
		}
	}
	c, err := a.db.Conversation(r.PathValue("bot"), before)
	if err != nil {
		a.chatError(w, r, err)
		return
	}
	localizeConversation(i18n.FromRequest(r), &c)
	jsonOut(w, 200, c)
}

func (a *API) botHistory(w http.ResponseWriter, r *http.Request, _ authInfo) {
	bot := r.PathValue("bot")
	if !a.requireBot(w, r, bot) {
		return
	}
	before := r.URL.Query().Get("before")
	if len(before) > 128 {
		a.problem(w, r, 400, "invalid_request", "无效的任务历史位置", nil)
		return
	}
	page, err := a.db.BotTasks(bot, before)
	if err != nil {
		a.fail(w, r, err, before)
		return
	}
	localizeTaskHistoryPage(i18n.FromRequest(r), &page)
	jsonOut(w, 200, page)
}

func (a *API) submitMessage(w http.ResponseWriter, r *http.Request, info authInfo) {
	bot := r.PathValue("bot")
	if !a.requireBot(w, r, bot) {
		return
	}
	var in struct {
		Text     string              `json:"text"`
		Key      string              `json:"client_request_id"`
		Site     string              `json:"site"`
		ImageIDs []string            `json:"image_ids"`
		FileIDs  []string            `json:"file_ids"`
		Quote    *store.MessageQuote `json:"quote,omitempty"`
		NewTask  bool                `json:"new_task"`
		Direct   bool                `json:"direct"`
	}
	l := a.limits()
	if err := decodeLimit(w, r, &in, l.ChatJSONMaxBytes); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			a.problem(w, r, 413, "file_too_large", fmt.Sprintf("消息体不能超过 %s", limits.FormatBytes(l.ChatJSONMaxBytes)), nil)
			return
		}
		a.problem(w, r, 400, "invalid_request", "消息格式无效", nil)
		return
	}
	in.Text, in.Key = strings.TrimSpace(in.Text), strings.TrimSpace(in.Key)
	if (in.Text == "" && len(in.ImageIDs) == 0 && len(in.FileIDs) == 0) || !utf8.ValidString(in.Text) || in.Key == "" || len(in.Key) > 128 || strings.ContainsRune(in.Text, 0) || len(in.ImageIDs) > l.ChatInputImageMaxCount || len(in.FileIDs) > l.ChatInputFileMaxCount {
		a.problem(w, r, 400, "invalid_request", fmt.Sprintf("请输入有效消息、请求编号及最多 %d 张图片与 %d 个附件", l.ChatInputImageMaxCount, l.ChatInputFileMaxCount), nil)
		return
	}
	quote, err := store.NormalizeMessageQuote(in.Quote)
	if err != nil {
		a.problem(w, r, 400, "invalid_request", "引用消息格式无效", nil)
		return
	}
	if in.Site != "" {
		a.problem(w, r, 400, "site_field_removed", "请把网址直接写进消息", nil)
		return
	}
	if in.NewTask && in.Direct {
		a.problem(w, r, 400, "invalid_request", "不能同时指定排队发送与直接发送", nil)
		return
	}
	modelEnabled := a.tasks.ChatEnabledForBot(bot)
	var directURL string
	if !modelEnabled && a.tasks.ChatOpenEnabled() && len(in.ImageIDs) == 0 && len(in.FileIDs) == 0 && quote == nil {
		// A standalone literal URL is explicit navigation, not natural-language dispatch.
		directURL, _ = browser.WorkspaceMessageURL(in.Text)
	}
	loc := i18n.FromRequest(r)
	var t store.Task
	if a.tasks != nil && in.Direct {
		t, err = a.tasks.SubmitDirectMessage(i18n.WithLocale(r.Context(), loc), bot, info.owner, in.Key, in.Text, in.ImageIDs, in.FileIDs, modelEnabled, directURL, quote)
	} else if a.tasks != nil && !in.NewTask {
		t, err = a.tasks.SubmitMessage(bot, info.owner, in.Key, in.Text, in.ImageIDs, in.FileIDs, modelEnabled, directURL, quote)
	} else {
		t, err = a.db.SubmitMessage(bot, info.owner, in.Key, in.Text, in.ImageIDs, in.FileIDs, modelEnabled, directURL, quote)
	}
	if errors.Is(err, store.ErrChatUnavailable) {
		a.problem(w, r, 409, "chat_disabled", "自然语言任务需要对话模型，请打开「应用设置」；未配置模型时只能发送单独的公开 HTTPS 链接", nil)
		return
	}
	if err != nil {
		a.chatError(w, r, err)
		return
	}
	if a.tasks != nil {
		a.tasks.SetTaskLocale(t.ID, loc)
	}
	localizeTask(loc, &t)
	jsonOut(w, 202, t)
}

func (a *API) sendQueuedMessageNow(w http.ResponseWriter, r *http.Request, _ authInfo) {
	bot := r.PathValue("bot")
	if !a.requireBot(w, r, bot) {
		return
	}
	taskID := strings.TrimSpace(r.PathValue("task"))
	if !validText(taskID, 64) {
		a.problem(w, r, 404, "not_found", "消息或 Bot 不存在", nil)
		return
	}
	loc := i18n.FromRequest(r)
	var t store.Task
	var err error
	if a.tasks != nil {
		t, err = a.tasks.PromoteQueuedMessage(i18n.WithLocale(r.Context(), loc), bot, taskID)
	} else {
		t, err = a.db.ClaimByID(r.Context(), taskID)
	}
	switch {
	case errors.Is(err, store.ErrChatUnavailable):
		a.problem(w, r, 409, "chat_disabled", "自然语言任务需要对话模型，请打开「应用设置」", nil)
	case errors.Is(err, sql.ErrNoRows):
		a.problem(w, r, 404, "not_found", "消息或 Bot 不存在", nil)
	case errors.Is(err, store.ErrConflict):
		a.problem(w, r, 409, "conflict", "该排队消息已开始发送或当前状态不允许立即发送", nil)
	case err != nil:
		a.fail(w, r, err, taskID)
	default:
		if a.tasks != nil {
			a.tasks.SetTaskLocale(t.ID, loc)
		}
		localizeTask(loc, &t)
		jsonOut(w, 202, t)
	}
}

func (a *API) dequeueChatMessage(w http.ResponseWriter, r *http.Request, info authInfo) {
	bot := r.PathValue("bot")
	if !a.requireBot(w, r, bot) {
		return
	}
	taskID := strings.TrimSpace(r.PathValue("task"))
	if !validText(taskID, 64) {
		a.problem(w, r, 404, "not_found", "消息或 Bot 不存在", nil)
		return
	}
	var out store.DequeuedChatMessage
	var err error
	if a.tasks != nil {
		out, err = a.tasks.DequeueChatMessage(bot, taskID, info.owner)
	} else {
		out, err = a.db.DequeueChatMessage(bot, taskID, info.owner)
	}
	switch {
	case errors.Is(err, sql.ErrNoRows):
		a.problem(w, r, 404, "not_found", "消息或 Bot 不存在", nil)
	case errors.Is(err, store.ErrConflict):
		a.problem(w, r, 409, "conflict", "该排队消息已开始发送，无法移回编辑", nil)
	case err != nil:
		a.fail(w, r, err, taskID)
	default:
		jsonOut(w, 200, out)
	}
}

func (a *API) deleteQueuedChatMessage(w http.ResponseWriter, r *http.Request, _ authInfo) {
	bot := r.PathValue("bot")
	if !a.requireBot(w, r, bot) {
		return
	}
	taskID := strings.TrimSpace(r.PathValue("task"))
	if !validText(taskID, 64) {
		a.problem(w, r, 404, "not_found", "消息或 Bot 不存在", nil)
		return
	}
	var err error
	if a.tasks != nil {
		err = a.tasks.DeleteQueuedChatMessage(bot, taskID)
	} else {
		err = a.db.DeleteQueuedChatMessage(bot, taskID)
	}
	switch {
	case errors.Is(err, sql.ErrNoRows):
		a.problem(w, r, 404, "not_found", "消息或 Bot 不存在", nil)
	case errors.Is(err, store.ErrConflict):
		a.problem(w, r, 409, "conflict", "该排队消息已开始发送，无法移除", nil)
	case err != nil:
		a.fail(w, r, err, taskID)
	default:
		w.WriteHeader(204)
	}
}

func (a *API) regenerateChatMessage(w http.ResponseWriter, r *http.Request, _ authInfo) {
	bot := r.PathValue("bot")
	if !a.requireBot(w, r, bot) {
		return
	}
	taskID := strings.TrimSpace(r.PathValue("task"))
	if !validText(taskID, 64) {
		a.problem(w, r, 404, "not_found", "消息或 Bot 不存在", nil)
		return
	}
	var t store.Task
	var err error
	if a.tasks != nil {
		t, err = a.tasks.RegenerateMessage(bot, taskID)
	} else {
		t, err = a.db.RegenerateChatTurn(bot, taskID, false, nil)
	}
	switch {
	case errors.Is(err, store.ErrChatUnavailable):
		a.problem(w, r, 409, "chat_disabled", "自然语言任务需要对话模型，请打开「应用设置」；未配置模型时只能发送单独的公开 HTTPS 链接", nil)
	case errors.Is(err, sql.ErrNoRows):
		a.problem(w, r, 404, "not_found", "消息或 Bot 不存在", nil)
	case errors.Is(err, store.ErrConflict):
		a.problem(w, r, 409, "conflict", "请等待当前 Bot 的任务结束后再重新生成，或确认原消息未被删除", nil)
	case err != nil:
		a.fail(w, r, err, taskID)
	default:
		loc := i18n.FromRequest(r)
		if a.tasks != nil {
			a.tasks.SetTaskLocale(t.ID, loc)
		}
		localizeTask(loc, &t)
		jsonOut(w, 202, t)
	}
}

func (a *API) chatError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		a.problem(w, r, 404, "not_found", "Bot 不存在", nil)
	case errors.Is(err, store.ErrTooLarge):
		a.problem(w, r, 413, "file_too_large", fmt.Sprintf("单条消息附件与图片合计不能超过 %s", limits.FormatBytes(a.limits().ChatMessageMaxTotalBytes)), nil)
	case errors.Is(err, store.ErrInvalidQuote):
		a.problem(w, r, 400, "invalid_request", "引用消息格式无效", nil)
	case errors.Is(err, store.ErrInvalidAvatar):
		a.problem(w, r, 409, "conflict", "自定义头像图片无效或已过期，请重新上传", nil)
	case errors.Is(err, store.ErrConflict):
		a.problem(w, r, 409, "conflict", "请求编号已用于另一项任务", nil)
	default:
		a.fail(w, r, err, "")
	}
}

func (a *API) requireBot(w http.ResponseWriter, r *http.Request, id string) bool {
	if !botid.Valid(id) {
		a.chatError(w, r, sql.ErrNoRows)
		return false
	}
	if err := a.db.BotExists(id); err != nil {
		a.chatError(w, r, err)
		return false
	}
	return true
}

func (a *API) submitTaskInput(w http.ResponseWriter, r *http.Request, _ authInfo) {
	id := strings.TrimSpace(r.PathValue("id"))
	if !validText(id, 64) {
		a.problem(w, r, 404, "not_found", "任务不存在", nil)
		return
	}
	var in struct {
		Version         int               `json:"version"`
		PromptID        string            `json:"prompt_id"`
		Skipped         bool              `json:"skipped"`
		SelectedOptions []string          `json:"selected_options"`
		CustomText      string            `json:"custom_text"`
		Values          map[string]string `json:"values"`
	}
	if decodeLimit(w, r, &in, a.limits().StandardJSONMaxBytes) != nil || strings.TrimSpace(in.PromptID) == "" {
		a.problem(w, r, 400, "invalid_request", "交互表单提交格式无效", nil)
		return
	}
	sub := store.UserInputSubmission{
		PromptID:        strings.TrimSpace(in.PromptID),
		Skipped:         in.Skipped,
		SelectedOptions: in.SelectedOptions,
		CustomText:      in.CustomText,
		Values:          in.Values,
	}
	var t store.Task
	var err error
	if a.tasks != nil {
		t, err = a.tasks.SubmitTaskInput(id, in.Version, sub)
	} else {
		t, _, _, err = a.db.SubmitUserInput(id, in.Version, sub)
	}
	if err != nil {
		a.fail(w, r, err, id)
		return
	}
	localizeTask(i18n.FromRequest(r), &t)
	jsonOut(w, 200, t)
}
