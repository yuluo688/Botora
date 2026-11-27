package httpapi

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"botora/internal/store"
)

type groupFields struct {
	Name      string   `json:"name"`
	Topic     string   `json:"topic"`
	Mode      string   `json:"mode"`
	MaxRounds int      `json:"max_rounds"`
	MemberIDs []string `json:"member_ids"`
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
	return len(g.MemberIDs) >= 2 && len(g.MemberIDs) <= 16
}

func (a *API) groups(w http.ResponseWriter, r *http.Request, _ authInfo) {
	list, err := a.db.Groups()
	if err != nil {
		a.fail(w, r, err, "")
		return
	}
	jsonOut(w, 200, list)
}

func (a *API) createGroup(w http.ResponseWriter, r *http.Request, _ authInfo) {
	var in struct {
		groupFields
		Key string `json:"client_request_id"`
	}
	if decode(w, r, &in) != nil || !in.normalizeAndValidate() || !validText(strings.TrimSpace(in.Key), 80) {
		a.problem(w, r, 400, "invalid_request", "请填写群聊名称（1–40 字符）、至少选择 2 个 Bot 并提供请求编号", nil)
		return
	}
	g, err := a.db.CreateGroup(strings.TrimSpace(in.Key), in.Name, in.Topic, in.Mode, in.MaxRounds, in.MemberIDs)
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

func (a *API) updateGroup(w http.ResponseWriter, r *http.Request, _ authInfo) {
	id := r.PathValue("group")
	var in groupFields
	if decode(w, r, &in) != nil || !in.normalizeAndValidate() {
		a.problem(w, r, 400, "invalid_request", "请填写有效的群聊名称、协作模式及至少 2 个成员", nil)
		return
	}
	g, err := a.db.UpdateGroup(id, in.Name, in.Topic, in.Mode, in.MaxRounds, in.MemberIDs)
	if errors.Is(err, sql.ErrNoRows) {
		a.problem(w, r, 404, "not_found", "群聊不存在", nil)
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

func (a *API) groupUI(w http.ResponseWriter, r *http.Request, _ authInfo) {
	id := r.PathValue("group")
	var in struct {
		Pinned *bool `json:"pinned"`
	}
	if decode(w, r, &in) != nil || in.Pinned == nil {
		a.problem(w, r, 400, "invalid_request", "置顶选项无效", nil)
		return
	}
	g, err := a.db.UpdateGroupUI(id, in.Pinned)
	if errors.Is(err, sql.ErrNoRows) {
		a.problem(w, r, 404, "not_found", "群聊不存在", nil)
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
	jsonOut(w, 200, c)
}

func (a *API) submitGroupMessage(w http.ResponseWriter, r *http.Request, info authInfo) {
	id := r.PathValue("group")
	var in struct {
		Text     string   `json:"text"`
		Key      string   `json:"client_request_id"`
		Mentions []string `json:"mentions"`
		ImageIDs []string `json:"image_ids"`
		FileIDs  []string `json:"file_ids"`
	}
	if decodeLimit(w, r, &in, 1<<20) != nil {
		a.problem(w, r, 400, "invalid_request", "群聊消息格式无效", nil)
		return
	}
	in.Text, in.Key = strings.TrimSpace(in.Text), strings.TrimSpace(in.Key)
	if in.Key == "" || len(in.Key) > 128 || !utf8.ValidString(in.Text) || strings.ContainsRune(in.Text, 0) || len(in.ImageIDs) > store.MaxChatInputImages || len(in.FileIDs) > store.MaxChatInputFiles {
		a.problem(w, r, 400, "invalid_request", "请输入有效群聊消息、请求编号及最多 4 张图片与 8 个附件", nil)
		return
	}
	if in.Text == "" && len(in.ImageIDs) == 0 && len(in.FileIDs) == 0 {
		a.problem(w, r, 400, "invalid_request", "请输入消息内容或附带文件", nil)
		return
	}
	modelEnabled := a.tasks != nil && a.tasks.ChatEnabled()
	run, msg, supersededActive, err := a.db.SubmitGroupMessageWithMedia(id, info.owner, in.Key, in.Text, in.Mentions, in.ImageIDs, in.FileIDs, modelEnabled)
	if errors.Is(err, store.ErrChatUnavailable) {
		a.problem(w, r, 409, "chat_disabled", "群聊协作需要先配置正式对话模型，请打开「应用设置」", nil)
		return
	}
	if errors.Is(err, sql.ErrNoRows) {
		a.problem(w, r, 404, "not_found", "群聊不存在", nil)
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
	jsonOut(w, 202, map[string]any{"run": run, "message": msg})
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
