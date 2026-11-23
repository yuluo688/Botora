package httpapi

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"bothub/internal/botid"
	"bothub/internal/sites"
	"bothub/internal/store"
)

type botFields struct {
	Name       string               `json:"name"`
	Role       string               `json:"role"`
	Appearance *store.BotAppearance `json:"appearance,omitempty"`
}

func (in *botFields) valid() bool {
	in.Name, in.Role = strings.TrimSpace(in.Name), strings.TrimSpace(in.Role)
	return in.Name != "" && utf8.RuneCountInString(in.Name) <= 40 && utf8.RuneCountInString(in.Role) <= 500 && !strings.ContainsAny(in.Name, "\r\n\x00") && !strings.ContainsRune(in.Role, 0)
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
	appearance := store.DefaultBotAppearance()
	if in.Appearance != nil {
		if !in.Appearance.Valid() {
			a.problem(w, r, 400, "invalid_request", "头像选项无效", nil)
			return
		}
		appearance = *in.Appearance
	}
	b, err := a.db.CreateBot(strings.TrimSpace(in.Key), in.Name, in.Role, appearance)
	if errors.Is(err, store.ErrConflict) {
		a.problem(w, r, 409, "conflict", "请求编号已用于另一次新建 Bot", nil)
		return
	}
	if err != nil {
		a.chatError(w, r, err)
		return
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

func (a *API) submitMessage(w http.ResponseWriter, r *http.Request, _ authInfo) {
	bot := r.PathValue("bot")
	if !a.requireBot(w, r, bot) {
		return
	}
	var in struct {
		Text string `json:"text"`
		Key  string `json:"client_request_id"`
		Site string `json:"site"`
	}
	if decode(w, r, &in) != nil {
		a.problem(w, r, 400, "invalid_request", "消息格式无效", nil)
		return
	}
	in.Text, in.Key = strings.TrimSpace(in.Text), strings.TrimSpace(in.Key)
	if in.Text == "" || utf8.RuneCountInString(in.Text) > 1000 || in.Key == "" || len(in.Key) > 128 || strings.ContainsRune(in.Text, 0) {
		a.problem(w, r, 400, "invalid_request", "请输入不超过 1000 个字符的消息及有效请求编号", nil)
		return
	}
	if in.Site != "" {
		a.problem(w, r, 400, "site_field_removed", "请把公开网址直接写进消息，不再使用 site 字段", nil)
		return
	}
	modelEnabled := a.tasks.ChatEnabled()
	var directURL string
	if !modelEnabled && a.tasks.ChatOpenEnabled() {
		// A standalone literal URL is explicit navigation, not natural-language dispatch.
		if site, ok := sites.PublicWeb(in.Text); ok && !sites.IsAccessPage("", site.URL) {
			directURL = site.URL
		}
	}
	var t store.Task
	var err error
	if a.tasks != nil {
		t, err = a.tasks.SubmitMessage(bot, in.Key, in.Text, modelEnabled, directURL)
	} else {
		t, err = a.db.SubmitMessage(bot, in.Key, in.Text, modelEnabled, directURL)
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
