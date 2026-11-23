package httpapi

import (
	"bothub/internal/store"
	"errors"
	"net/http"
)

func (a *API) botUI(w http.ResponseWriter, r *http.Request, _ authInfo) {
	if !a.requireBot(w, r, r.PathValue("bot")) {
		return
	}
	var in struct {
		Appearance *store.BotAppearance `json:"appearance"`
		Pinned     *bool                `json:"pinned"`
	}
	if decode(w, r, &in) != nil || (in.Appearance == nil && in.Pinned == nil) || (in.Appearance != nil && !in.Appearance.Valid()) {
		a.problem(w, r, 400, "invalid_request", "外观或置顶选项无效", nil)
		return
	}
	b, err := a.db.UpdateBotUI(r.PathValue("bot"), in.Appearance, in.Pinned)
	if err != nil {
		a.chatError(w, r, err)
		return
	}
	jsonOut(w, 200, b)
}
func (a *API) archiveBot(w http.ResponseWriter, r *http.Request, info authInfo) {
	bot := r.PathValue("bot")
	if !a.requireBot(w, r, bot) {
		return
	}
	workspace, err := a.tasks.Workspace(bot, info.owner)
	if err != nil {
		a.chatError(w, r, err)
		return
	}
	if workspace.Release || workspace.SavedState == "manual" || workspace.SavedState == "opening" || workspace.SavedState == "closing" {
		a.problem(w, r, 409, "conflict", "请先交还浏览器，再删除 Bot", nil)
		return
	}
	var b store.Bot
	if a.tasks == nil {
		b, err = a.db.ArchiveBot(bot, true)
	} else {
		b, err = a.tasks.ArchiveBot(bot)
	}
	if errors.Is(err, store.ErrConflict) {
		a.problem(w, r, 409, "conflict", "Bot 正在工作或等待人工处理，请先结束任务并交还浏览器", nil)
		return
	}
	if err != nil {
		a.chatError(w, r, err)
		return
	}
	jsonOut(w, 200, b)
}
func (a *API) restoreBot(w http.ResponseWriter, r *http.Request, _ authInfo) {
	b, err := a.db.ArchiveBot(r.PathValue("bot"), false)
	if err != nil {
		a.chatError(w, r, err)
		return
	}
	jsonOut(w, 200, b)
}
func (a *API) archivedBots(w http.ResponseWriter, r *http.Request, _ authInfo) {
	list, err := a.db.ArchivedBots()
	if err != nil {
		a.chatError(w, r, err)
		return
	}
	jsonOut(w, 200, list)
}
func (a *API) deleteChatMessage(w http.ResponseWriter, r *http.Request, _ authInfo) {
	if !a.requireBot(w, r, r.PathValue("bot")) {
		return
	}
	if err := a.db.DeleteChatMessage(r.PathValue("bot"), r.PathValue("task"), r.PathValue("role")); err != nil {
		if errors.Is(err, store.ErrConflict) {
			a.problem(w, r, 409, "conflict", "请等待当前 Bot 的任务结束后再删除消息", nil)
			return
		}
		a.chatError(w, r, err)
		return
	}
	w.WriteHeader(204)
}
