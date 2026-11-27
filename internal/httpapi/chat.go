package httpapi

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"bothub/internal/botid"
	"bothub/internal/browser"
	"bothub/internal/sites"
	"bothub/internal/skill"
	"bothub/internal/store"
)

type botFields struct {
	Name            string               `json:"name"`
	Role            string               `json:"role"`
	Appearance      *store.BotAppearance `json:"appearance,omitempty"`
	ModelProviderID *string              `json:"model_provider_id,omitempty"`
	ModelID         *string              `json:"model_id,omitempty"`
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
	if in.HostControl != nil {
		hc := strings.TrimSpace(*in.HostControl)
		*in.HostControl = hc
		if !store.ValidHostControl(hc) {
			return false
		}
	}
	return validIDList(in.MCPServers, false) && validIDList(in.Skills, true)
}

func (a *API) createBot(w http.ResponseWriter, r *http.Request, _ authInfo) {
	var in struct {
		botFields
		Key string `json:"client_request_id"`
	}
	if decode(w, r, &in) != nil || !in.valid() || !validText(strings.TrimSpace(in.Key), 80) {
		a.problem(w, r, 400, "invalid_request", "请填写 Bot 名称（1–40 字符）、分工（最多 500 字符）和请求编号", nil)
		return
	}
	key := strings.TrimSpace(in.Key)
	if in.Appearance != nil && !in.Appearance.Valid() {
		a.problem(w, r, 400, "invalid_request", "头像选项无效", nil)
		return
	}
	if existing, savedRole, savedApp, found, err := a.db.FindBotRequest(key); err != nil {
		a.fail(w, r, err, "")
		return
	} else if found {
		if existing.Name != in.Name || savedRole != in.Role || existing.Archived ||
			(in.Appearance != nil && !in.Appearance.Normalized().Equal(savedApp)) {
			a.problem(w, r, 409, "conflict", "请求编号已用于另一次新建 Bot", nil)
			return
		}
		jsonOut(w, 201, existing)
		return
	}

	appearance := store.RandomBotAppearance()
	if in.Appearance != nil {
		appearance = in.Appearance.Normalized()
	}
	var providerID, modelID string
	if in.ModelProviderID != nil && in.ModelID != nil {
		providerID, modelID = *in.ModelProviderID, *in.ModelID
	}
	effectiveRole, welcome := in.Role, ""
	if a.tasks != nil {
		effectiveRole, welcome = a.tasks.PrepareBotProfile(r.Context(), in.Name, in.Role, providerID, modelID)
	} else {
		if effectiveRole == "" {
			effectiveRole = store.GenerateDefaultRole(in.Name)
		}
		welcome = store.DefaultBotWelcome(in.Name, effectiveRole)
	}

	b, created, err := a.db.CreateBotWithRequest(key, in.Name, in.Role, effectiveRole, appearance)
	if errors.Is(err, store.ErrConflict) {
		a.problem(w, r, 409, "conflict", "请求编号已用于另一次新建 Bot", nil)
		return
	}
	if err != nil {
		a.chatError(w, r, err)
		return
	}
	if created {
		if in.ModelProviderID != nil && *in.ModelProviderID != "" {
			if updated, uErr := a.db.UpdateBotModel(b.ID, *in.ModelProviderID, *in.ModelID); uErr == nil {
				b = updated
			}
		}
		if in.MCPServers != nil || in.Skills != nil {
			if updated, uErr := a.db.UpdateBotExtensions(b.ID, in.MCPServers, in.Skills); uErr == nil {
				b = updated
			}
		}
		if in.HostControl != nil {
			if updated, uErr := a.db.UpdateBotHostControl(b.ID, *in.HostControl); uErr == nil {
				b = updated
			}
		}
		_ = a.db.SaveBotWelcome(b.ID, welcome)
	}
	jsonOut(w, 201, b)
}

func (a *API) updateBot(w http.ResponseWriter, r *http.Request, _ authInfo) {
	var in botFields
	if decode(w, r, &in) != nil {
		a.problem(w, r, 400, "invalid_request", "Bot 设置格式无效", nil)
		return
	}
	if !in.valid() {
		a.problem(w, r, 400, "invalid_request", "Bot 名称需为 1–40 个字符，分工不超过 500 个字符", nil)
		return
	}
	var appearance []store.BotAppearance
	if in.Appearance != nil {
		if !in.Appearance.Valid() {
			a.problem(w, r, 400, "invalid_request", "头像选项无效", nil)
			return
		}
		appearance = append(appearance, *in.Appearance)
	}
	b, err := a.db.UpdateBot(r.PathValue("bot"), in.Name, in.Role, appearance...)
	if err != nil {
		a.chatError(w, r, err)
		return
	}
	if in.ModelProviderID != nil && in.ModelID != nil {
		b, err = a.db.UpdateBotModel(b.ID, *in.ModelProviderID, *in.ModelID)
		if err != nil {
			a.chatError(w, r, err)
			return
		}
	}
	if in.MCPServers != nil || in.Skills != nil {
		b, err = a.db.UpdateBotExtensions(b.ID, in.MCPServers, in.Skills)
		if err != nil {
			a.chatError(w, r, err)
			return
		}
	}
	if in.HostControl != nil {
		b, err = a.db.UpdateBotHostControl(b.ID, *in.HostControl)
		if err != nil {
			a.chatError(w, r, err)
			return
		}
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
	jsonOut(w, 200, page)
}

func (a *API) submitMessage(w http.ResponseWriter, r *http.Request, info authInfo) {
	bot := r.PathValue("bot")
	if !a.requireBot(w, r, bot) {
		return
	}
	var in struct {
		Text     string   `json:"text"`
		Key      string   `json:"client_request_id"`
		Site     string   `json:"site"`
		ImageIDs []string `json:"image_ids"`
		FileIDs  []string `json:"file_ids"`
		NewTask  bool     `json:"new_task"`
	}
	if decodeLimit(w, r, &in, 1<<20) != nil {
		a.problem(w, r, 400, "invalid_request", "消息格式无效", nil)
		return
	}
	in.Text, in.Key = strings.TrimSpace(in.Text), strings.TrimSpace(in.Key)
	if (in.Text == "" && len(in.ImageIDs) == 0 && len(in.FileIDs) == 0) || !utf8.ValidString(in.Text) || in.Key == "" || len(in.Key) > 128 || strings.ContainsRune(in.Text, 0) || len(in.ImageIDs) > store.MaxChatInputImages || len(in.FileIDs) > store.MaxChatInputFiles {
		a.problem(w, r, 400, "invalid_request", "请输入有效消息、请求编号及最多 4 张图片与 8 个附件", nil)
		return
	}
	if in.Site != "" {
		a.problem(w, r, 400, "site_field_removed", "请把网址直接写进消息", nil)
		return
	}
	modelEnabled := a.tasks.ChatEnabledForBot(bot)
	var directURL string
	if !modelEnabled && a.tasks.ChatOpenEnabled() && len(in.ImageIDs) == 0 && len(in.FileIDs) == 0 {
		// A standalone literal URL is explicit navigation, not natural-language dispatch.
		if a.tasks.WorkspaceBrowsingEnabled() {
			directURL, _ = browser.WorkspaceMessageURL(in.Text)
		} else if site, ok := sites.PublicWeb(in.Text); ok && !sites.IsAccessPage("", site.URL) {
			directURL = site.URL
		}
	}
	var t store.Task
	var err error
	if a.tasks != nil && !in.NewTask {
		t, err = a.tasks.SubmitMessageWithMedia(bot, info.owner, in.Key, in.Text, in.ImageIDs, in.FileIDs, modelEnabled, directURL)
	} else {
		t, err = a.db.SubmitMessageWithMedia(bot, info.owner, in.Key, in.Text, in.ImageIDs, in.FileIDs, modelEnabled, directURL)
	}
	if errors.Is(err, store.ErrChatUnavailable) {
		a.problem(w, r, 409, "chat_disabled", "自然语言任务需要对话模型，请打开「应用设置」；未配置模型时只能发送单独的公开 HTTPS 链接", nil)
		return
	}
	if err != nil {
		a.chatError(w, r, err)
		return
	}
	jsonOut(w, 202, t)
}

func (a *API) chatError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, sql.ErrNoRows):
		a.problem(w, r, 404, "not_found", "Bot 不存在", nil)
	case errors.Is(err, store.ErrConflict):
		a.problem(w, r, 409, "conflict", "请求编号已用于另一项任务", nil)
	case errors.Is(err, store.ErrQueueFull), errors.Is(err, store.ErrBotLimit):
		a.problem(w, r, 409, "capacity", err.Error(), nil)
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
	if decodeLimit(w, r, &in, 32<<10) != nil || strings.TrimSpace(in.PromptID) == "" {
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
	jsonOut(w, 200, t)
}
