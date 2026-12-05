package httpapi

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"botora/internal/i18n"
	"botora/internal/limits"
	"botora/internal/store"
)

type groupFields struct {
	Name          string   `json:"name"`
	Topic         string   `json:"topic"`
	Mode          string   `json:"mode"`
	MaxRounds     int      `json:"max_rounds"`
	MemberIDs     []string `json:"member_ids"`
	AvatarImageID *string  `json:"avatar_image_id,omitempty"`
}

func (g *groupFields) normalizeAndValidate() bool {
	g.Name = strings.TrimSpace(g.Name)
	g.Topic = strings.TrimSpace(g.Topic)
	if g.Mode == "" {
		g.Mode = "discuss"
	}
	if g.Name == "" || utf8.RuneCountInString(g.Name) > 40 || strings.ContainsAny(g.Name, "\r\n\x00") {
		return false
	}
	if utf8.RuneCountInString(g.Topic) > 500 || strings.ContainsRune(g.Topic, 0) {
		return false
	}
	if g.Mode != "discuss" && g.Mode != "mention" {
		return false
	}
	if g.MaxRounds < 0 {
		return false
	}
	if g.AvatarImageID != nil {
		trimmed := strings.TrimSpace(*g.AvatarImageID)
		*g.AvatarImageID = trimmed
		if trimmed != "" && !store.ValidMediaID(trimmed) {
			return false
		}
	}
	return len(g.MemberIDs) >= 2 && len(g.MemberIDs) <= 64
}

func (a *API) groups(w http.ResponseWriter, r *http.Request, _ authInfo) {
	list, err := a.db.Groups()
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	jsonOut(w, 200, list)
}

func (a *API) reorderGroups(w http.ResponseWriter, r *http.Request, _ authInfo) {
	in, ok := a.decodeOrderRequest(w, r, store.ValidGroupID, "群聊排序列表")
	if !ok {
		return
	}
	list, err := a.db.ReorderGroups(in.IDs, in.Pinned)
	if errors.Is(err, store.ErrConflict) {
		a.problem(w, r, 409, "conflict", "部分群聊不存在或已归档，请刷新后重试", nil)
		return
	}
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	jsonOut(w, 200, list)
}

func (a *API) createGroup(w http.ResponseWriter, r *http.Request, info authInfo) {
	var in struct {
		groupFields
		Key string `json:"client_request_id"`
	}
	if a.decode(w, r, &in) != nil || !in.normalizeAndValidate() || !validText(strings.TrimSpace(in.Key), 80) {
		a.problem(w, r, 400, "invalid_request", "请填写群聊名称（1–40 字符）、至少选择 2 个 Bot 并提供请求编号", nil)
		return
	}
	var avatarID string
	if in.AvatarImageID != nil {
		avatarID = *in.AvatarImageID
	}
	g, err := a.db.CreateGroupWithOptions(store.GroupCreation{
		Key:           strings.TrimSpace(in.Key),
		Name:          in.Name,
		Topic:         in.Topic,
		Mode:          in.Mode,
		MaxRounds:     in.MaxRounds,
		MemberIDs:     in.MemberIDs,
		AvatarImageID: avatarID,
		Owner:         info.owner,
	})
	if errors.Is(err, store.ErrInvalidAvatar) {
		a.problem(w, r, 409, "conflict", "自定义头像图片无效或已过期，请重新上传", nil)
		return
	}
	if errors.Is(err, store.ErrConflict) {
		a.problem(w, r, 409, "conflict", "请求编号冲突或所选成员不可用", nil)
		return
	}
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	jsonOut(w, 201, g)
}

func (a *API) updateGroup(w http.ResponseWriter, r *http.Request, info authInfo) {
	id := r.PathValue("group")
	var in groupFields
	if a.decode(w, r, &in) != nil || !in.normalizeAndValidate() {
		a.problem(w, r, 400, "invalid_request", "请填写有效的群聊名称、协作模式及至少 2 个成员", nil)
		return
	}
	g, err := a.db.UpdateGroupWithOptions(id, store.GroupUpdate{
		Name:          in.Name,
		Topic:         in.Topic,
		Mode:          in.Mode,
		MaxRounds:     in.MaxRounds,
		MemberIDs:     in.MemberIDs,
		AvatarImageID: in.AvatarImageID,
		Owner:         info.owner,
	})
	if errors.Is(err, sql.ErrNoRows) {
		a.problem(w, r, 404, "not_found", "群聊不存在", nil)
		return
	}
	if errors.Is(err, store.ErrInvalidAvatar) {
		a.problem(w, r, 409, "conflict", "自定义头像图片无效或已过期，请重新上传", nil)
		return
	}
	if errors.Is(err, store.ErrConflict) {
		a.problem(w, r, 409, "conflict", "所选 Bot 不可用或成员列表重复", nil)
		return
	}
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	jsonOut(w, 200, g)
}

func (a *API) groupUI(w http.ResponseWriter, r *http.Request, info authInfo) {
	id := r.PathValue("group")
	var in struct {
		Pinned        *bool   `json:"pinned"`
		AvatarImageID *string `json:"avatar_image_id"`
	}
	if a.decode(w, r, &in) != nil || (in.Pinned == nil && in.AvatarImageID == nil) {
		a.problem(w, r, 400, "invalid_request", "置顶或头像选项无效", nil)
		return
	}
	if in.AvatarImageID != nil {
		trimmed := strings.TrimSpace(*in.AvatarImageID)
		*in.AvatarImageID = trimmed
		if trimmed != "" && !store.ValidMediaID(trimmed) {
			a.problem(w, r, 400, "invalid_request", "置顶或头像选项无效", nil)
			return
		}
	}
	g, err := a.db.UpdateGroupUIConfig(id, info.owner, in.Pinned, in.AvatarImageID)
	if errors.Is(err, sql.ErrNoRows) {
		a.problem(w, r, 404, "not_found", "群聊不存在", nil)
		return
	}
	if errors.Is(err, store.ErrInvalidAvatar) {
		a.problem(w, r, 409, "conflict", "自定义头像图片无效或已过期，请重新上传", nil)
		return
	}
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	jsonOut(w, 200, g)
}

func (a *API) archiveGroup(w http.ResponseWriter, r *http.Request, _ authInfo) {
	id := r.PathValue("group")
	g, err := a.db.ArchiveGroup(id, true)
	if errors.Is(err, sql.ErrNoRows) {
		a.problem(w, r, 404, "not_found", "群聊不存在", nil)
		return
	}
	if errors.Is(err, store.ErrConflict) {
		a.problem(w, r, 409, "conflict", "请先停止当前群聊讨论，再删除群聊", nil)
		return
	}
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	jsonOut(w, 200, g)
}

func (a *API) groupConversation(w http.ResponseWriter, r *http.Request, _ authInfo) {
	id := r.PathValue("group")
	var before int64
	if q := r.URL.Query().Get("before"); q != "" {
		var err error
		if before, err = strconv.ParseInt(q, 10, 64); err != nil || before < 1 {
			a.problem(w, r, 400, "invalid_request", "无效的历史消息位置", nil)
			return
		}
	}
	c, err := a.db.GroupConversation(id, before)
	if errors.Is(err, sql.ErrNoRows) {
		a.problem(w, r, 404, "not_found", "群聊不存在", nil)
		return
	}
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	localizeGroupConversation(i18n.FromRequest(r), &c)
	jsonOut(w, 200, c)
}

func (a *API) submitGroupMessage(w http.ResponseWriter, r *http.Request, info authInfo) {
	id := r.PathValue("group")
	var in struct {
		Text     string              `json:"text"`
		Key      string              `json:"client_request_id"`
		Mentions []string            `json:"mentions"`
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
			a.problem(w, r, 413, "file_too_large", fmt.Sprintf("群聊消息体不能超过 %s", limits.FormatBytes(l.ChatJSONMaxBytes)), nil)
			return
		}
		a.problem(w, r, 400, "invalid_request", "群聊消息格式无效", nil)
		return
	}
	in.Text, in.Key = strings.TrimSpace(in.Text), strings.TrimSpace(in.Key)
	if in.Key == "" || len(in.Key) > 128 || !utf8.ValidString(in.Text) || strings.ContainsRune(in.Text, 0) || len(in.ImageIDs) > l.ChatInputImageMaxCount || len(in.FileIDs) > l.ChatInputFileMaxCount {
		a.problem(w, r, 400, "invalid_request", fmt.Sprintf("请输入有效群聊消息、请求编号及最多 %d 张图片与 %d 个附件", l.ChatInputImageMaxCount, l.ChatInputFileMaxCount), nil)
		return
	}
	quote, err := store.NormalizeMessageQuote(in.Quote)
	if err != nil {
		a.problem(w, r, 400, "invalid_request", "引用消息格式无效", nil)
		return
	}
	if in.Text == "" && len(in.ImageIDs) == 0 && len(in.FileIDs) == 0 {
		a.problem(w, r, 400, "invalid_request", "请输入消息内容或附带文件", nil)
		return
	}
	if in.NewTask && in.Direct {
		a.problem(w, r, 400, "invalid_request", "不能同时指定排队发送与直接发送", nil)
		return
	}
	modelEnabled := a.tasks != nil && a.tasks.ChatEnabled()
	loc := i18n.FromRequest(r)
	var (
		run              store.GroupRun
		msg              store.GroupMessage
		supersededActive []string
	)
	if in.NewTask {
		run, msg, supersededActive, _, err = a.db.QueueGroupMessageWithMedia(id, info.owner, in.Key, in.Text, in.Mentions, in.ImageIDs, in.FileIDs, modelEnabled, quote)
	} else if in.Direct && a.tasks != nil {
		run, msg, err = a.tasks.SubmitDirectGroupMessage(i18n.WithLocale(r.Context(), loc), id, info.owner, in.Key, in.Text, in.Mentions, in.ImageIDs, in.FileIDs, modelEnabled, quote)
	} else {
		run, msg, supersededActive, err = a.db.SubmitGroupMessageWithMedia(id, info.owner, in.Key, in.Text, in.Mentions, in.ImageIDs, in.FileIDs, modelEnabled, quote)
	}
	if errors.Is(err, store.ErrChatUnavailable) {
		a.problem(w, r, 409, "chat_disabled", "群聊协作需要先配置正式对话模型，请打开「应用设置」", nil)
		return
	}
	if errors.Is(err, sql.ErrNoRows) {
		a.problem(w, r, 404, "not_found", "群聊不存在", nil)
		return
	}
	if errors.Is(err, store.ErrTooLarge) {
		a.problem(w, r, 413, "file_too_large", fmt.Sprintf("单条消息附件与图片合计不能超过 %s", limits.FormatBytes(l.ChatMessageMaxTotalBytes)), nil)
		return
	}
	if errors.Is(err, store.ErrConflict) {
		a.problem(w, r, 409, "conflict", "请求编号冲突、图片无效或群聊暂无可用成员", nil)
		return
	}
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	if a.tasks != nil {
		for _, taskID := range supersededActive {
			if t, tErr := a.db.Task(taskID); tErr == nil {
				_, _ = a.tasks.Cancel(taskID, t.Version)
			}
		}
	}
	localizeGroupMessage(loc, &msg)
	jsonOut(w, 202, map[string]any{"run": run, "message": msg})
}

func (a *API) sendQueuedGroupMessageNow(w http.ResponseWriter, r *http.Request, _ authInfo) {
	id := r.PathValue("group")
	msgID, err := strconv.ParseInt(r.PathValue("msg"), 10, 64)
	if err != nil || msgID < 1 {
		a.problem(w, r, 400, "invalid_request", "无效的消息编号", nil)
		return
	}
	loc := i18n.FromRequest(r)
	var run store.GroupRun
	var msg store.GroupMessage
	if a.tasks != nil {
		run, msg, err = a.tasks.PromoteQueuedGroupMessage(i18n.WithLocale(r.Context(), loc), id, msgID)
	} else {
		run, msg, _, err = a.db.PromoteQueuedGroupMessage(id, msgID)
	}
	if errors.Is(err, sql.ErrNoRows) {
		a.problem(w, r, 404, "not_found", "消息或群聊不存在", nil)
		return
	}
	if errors.Is(err, store.ErrConflict) {
		a.problem(w, r, 409, "conflict", "该排队消息已开始发送或群聊状态不允许", nil)
		return
	}
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	localizeGroupMessage(loc, &msg)
	jsonOut(w, 202, map[string]any{"run": run, "message": msg})
}

func (a *API) dequeueGroupMessage(w http.ResponseWriter, r *http.Request, info authInfo) {
	id := r.PathValue("group")
	msgID, err := strconv.ParseInt(r.PathValue("msg"), 10, 64)
	if err != nil || msgID < 1 {
		a.problem(w, r, 400, "invalid_request", "无效的消息编号", nil)
		return
	}
	out, err := a.db.DequeueGroupMessage(id, msgID, info.owner)
	if errors.Is(err, sql.ErrNoRows) {
		a.problem(w, r, 404, "not_found", "消息或群聊不存在", nil)
		return
	}
	if errors.Is(err, store.ErrConflict) {
		a.problem(w, r, 409, "conflict", "该排队消息已开始发送，无法移回编辑", nil)
		return
	}
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	jsonOut(w, 200, out)
}

func (a *API) deleteQueuedGroupMessage(w http.ResponseWriter, r *http.Request, _ authInfo) {
	id := r.PathValue("group")
	msgID, err := strconv.ParseInt(r.PathValue("msg"), 10, 64)
	if err != nil || msgID < 1 {
		a.problem(w, r, 400, "invalid_request", "无效的消息编号", nil)
		return
	}
	err = a.db.DeleteQueuedGroupMessage(id, msgID)
	if errors.Is(err, sql.ErrNoRows) {
		a.problem(w, r, 404, "not_found", "消息或群聊不存在", nil)
		return
	}
	if errors.Is(err, store.ErrConflict) {
		a.problem(w, r, 409, "conflict", "该排队消息已开始发送，无法移除", nil)
		return
	}
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	w.WriteHeader(204)
}

func (a *API) stopGroupRun(w http.ResponseWriter, r *http.Request, _ authInfo) {
	id := r.PathValue("group")
	var err error
	if a.tasks != nil {
		err = a.tasks.StopGroupRun(id)
	} else {
		_, err = a.db.StopGroupRun(id)
	}
	if errors.Is(err, sql.ErrNoRows) {
		a.problem(w, r, 404, "not_found", "群聊不存在", nil)
		return
	}
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	g, err := a.db.Group(id)
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	jsonOut(w, 200, g)
}

func (a *API) continueGroupRun(w http.ResponseWriter, r *http.Request, _ authInfo) {
	id := r.PathValue("group")
	modelEnabled := a.tasks != nil && a.tasks.ChatEnabled()
	run, err := a.db.ContinueGroupRun(id, modelEnabled)
	if errors.Is(err, store.ErrChatUnavailable) {
		a.problem(w, r, 409, "chat_disabled", "继续讨论需要配置正式对话模型", nil)
		return
	}
	if errors.Is(err, sql.ErrNoRows) {
		a.problem(w, r, 404, "not_found", "群聊不存在", nil)
		return
	}
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	jsonOut(w, 202, run)
}

func (a *API) deleteGroupMessage(w http.ResponseWriter, r *http.Request, _ authInfo) {
	id := r.PathValue("group")
	msgID, err := strconv.ParseInt(r.PathValue("msg"), 10, 64)
	if err != nil || msgID < 1 {
		a.problem(w, r, 400, "invalid_request", "无效的消息编号", nil)
		return
	}
	err = a.db.DeleteGroupMessage(id, msgID)
	if errors.Is(err, sql.ErrNoRows) {
		a.problem(w, r, 404, "not_found", "消息或群聊不存在", nil)
		return
	}
	if errors.Is(err, store.ErrConflict) {
		a.problem(w, r, 409, "conflict", "请先停止当前群聊讨论，再删除消息", nil)
		return
	}
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	w.WriteHeader(204)
}
