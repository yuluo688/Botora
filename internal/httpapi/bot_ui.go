package httpapi

import (
	"botora/internal/botid"
	"botora/internal/store"
	"errors"
	"net/http"
	"strings"
)

type orderRequest struct {
	IDs    []string        `json:"ids"`
	Pinned map[string]bool `json:"pinned"`
}

func (a *API) decodeOrderRequest(w http.ResponseWriter, r *http.Request, validID func(string) bool, label string) (orderRequest, bool) {
	var in orderRequest
	if a.decode(w, r, &in) != nil || len(in.IDs) == 0 {
		a.problem(w, r, 400, "invalid_request", label+"无效", nil)
		return orderRequest{}, false
	}
	seen := make(map[string]bool, len(in.IDs))
	for _, id := range in.IDs {
		if !validID(id) || seen[id] {
			a.problem(w, r, 400, "invalid_request", label+"无效", nil)
			return orderRequest{}, false
		}
		seen[id] = true
	}
	for id := range in.Pinned {
		if !seen[id] {
			a.problem(w, r, 400, "invalid_request", label+"无效", nil)
			return orderRequest{}, false
		}
	}
	return in, true
}

func (a *API) reorderBots(w http.ResponseWriter, r *http.Request, _ authInfo) {
	in, ok := a.decodeOrderRequest(w, r, botid.Valid, "Bot 排序列表")
	if !ok {
		return
	}
	list, err := a.db.ReorderBots(in.IDs, in.Pinned)
	if errors.Is(err, store.ErrConflict) {
		a.problem(w, r, 409, "conflict", "部分 Bot 不存在或已归档，请刷新后重试", nil)
		return
	}
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	jsonOut(w, 200, list)
}

func (a *API) botUI(w http.ResponseWriter, r *http.Request, info authInfo) {
	if !a.requireBot(w, r, r.PathValue("bot")) {
		return
	}
	var in struct {
		Appearance      *store.BotAppearance `json:"appearance"`
		Pinned          *bool                `json:"pinned"`
		ModelProviderID *string              `json:"model_provider_id"`
		ModelID         *string              `json:"model_id"`
		ReasoningEffort *string              `json:"reasoning_effort"`
	}
	if a.decode(w, r, &in) != nil {
		a.problem(w, r, 400, "invalid_request", "外观、模型、思考程度或置顶选项无效", nil)
		return
	}
	if in.Appearance != nil {
		in.Appearance.ImageID = strings.TrimSpace(in.Appearance.ImageID)
	}
	if (in.Appearance == nil && in.Pinned == nil && in.ModelProviderID == nil && in.ModelID == nil && in.ReasoningEffort == nil) || (in.Appearance != nil && !in.Appearance.Valid()) {
		a.problem(w, r, 400, "invalid_request", "外观、模型、思考程度或置顶选项无效", nil)
		return
	}
	if in.ReasoningEffort != nil {
		effort := strings.TrimSpace(*in.ReasoningEffort)
		if !store.ValidReasoningEffort(effort) {
			a.problem(w, r, 400, "invalid_request", "思考程度选项无效", nil)
			return
		}
		*in.ReasoningEffort = effort
	}
	if in.ModelProviderID != nil || in.ModelID != nil {
		if in.ModelProviderID == nil || in.ModelID == nil {
			a.problem(w, r, 400, "invalid_request", "提供商 ID 与模型 ID 须成对设置", nil)
			return
		}
		p, m := strings.TrimSpace(*in.ModelProviderID), strings.TrimSpace(*in.ModelID)
		if (p == "") != (m == "") || (p != "" && (!validText(p, 128) || !validText(m, 256))) {
			a.problem(w, r, 400, "invalid_request", "模型标识格式无效", nil)
			return
		}
		*in.ModelProviderID, *in.ModelID = p, m
	}
	b, err := a.db.UpdateBotConfig(r.PathValue("bot"), store.BotConfigUpdate{
		Appearance:      in.Appearance,
		Pinned:          in.Pinned,
		ModelProviderID: in.ModelProviderID,
		ModelID:         in.ModelID,
		ReasoningEffort: in.ReasoningEffort,
		Owner:           info.owner,
	})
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
