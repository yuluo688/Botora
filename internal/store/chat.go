package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"
)

type ChatTurn struct {
	ID              int64               `json:"id"`
	TaskID          string              `json:"task_id"`
	TaskVersion     int                 `json:"task_version"`
	Kind            string              `json:"kind"`
	Site            string              `json:"site,omitempty"`
	Prompt          string              `json:"prompt"`
	Quote           *MessageQuote       `json:"quote,omitempty"`
	Reply           string              `json:"reply,omitempty"`
	Browse          string              `json:"browse_artifact_url,omitempty"`
	Evidence        string              `json:"browse_evidence,omitempty"`
	Screenshot      *ScreenshotInfo     `json:"screenshot,omitempty"`
	Attachment      *AttachmentInfo     `json:"attachment,omitempty"`
	Attachments     []AttachmentInfo    `json:"attachments,omitempty"`
	InputImages     []ChatImageInfo     `json:"input_images,omitempty"`
	InputFiles      []ChatInputFileInfo `json:"input_files,omitempty"`
	Exchanges       []BotExchange       `json:"exchanges,omitempty"`
	Steps           []Event             `json:"steps,omitempty"`
	WorkspaceOpened bool                `json:"workspace_opened,omitempty"`
	Progress        string              `json:"progress,omitempty"`
	State           string              `json:"state"`
	Message         string              `json:"message"`
	Notice          string              `json:"notice,omitempty"`
	Notices         []string            `json:"notices,omitempty"`
	PendingInput    *UserInputPrompt    `json:"pending_input,omitempty"`
	InputReceipt    *UserInputReceipt   `json:"input_receipt,omitempty"`
	Created         string              `json:"created_at"`
	PromptDeleted   bool                `json:"prompt_deleted,omitempty"`
	ReplyDeleted    bool                `json:"reply_deleted,omitempty"`
}

type Conversation struct {
	ID         string     `json:"id"`
	Turns      []ChatTurn `json:"turns"`
	NextBefore int64      `json:"next_before,omitempty"`
}

func (s *Store) UpdateBot(botID, name, role string, appearances ...BotAppearance) (Bot, error) {
	patch := BotConfigUpdate{Name: &name, Role: &role}
	if len(appearances) > 0 {
		patch.Appearance = &appearances[0]
	}
	return s.UpdateBotConfig(botID, patch)
}

func (s *Store) SubmitChat(botID, key, prompt, site string) (Task, error) {
	return s.submit(key, newChatTask(botID, prompt, site))
}

func (s *Store) SubmitChatOpen(botID, key, prompt, site string) (Task, error) {
	return s.submit(key, Task{BotID: botID, Goal: prompt, Kind: KindChatBrowse, Site: site, Tabs: 1})
}

var ErrChatUnavailable = errors.New("chat is unavailable for new submissions")

type DequeuedChatMessage struct {
	Text   string              `json:"text"`
	Quote  *MessageQuote       `json:"quote,omitempty"`
	Images []ChatImageInfo     `json:"images,omitempty"`
	Files  []ChatInputFileInfo `json:"files,omitempty"`
}

func (s *Store) FindChatMessageByKey(bot, key, prompt string, imageIDs, fileIDs []string, quotes ...*MessageQuote) (Task, bool, error) {
	if strings.HasPrefix(key, "internal:") {
		return Task{}, false, ErrConflict
	}
	quote, err := optionalMessageQuote(quotes)
	if err != nil {
		return Task{}, false, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, false, err
	}
	defer tx.Rollback()
	t, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE client_request_id=?`, key))
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, false, nil
	}
	if err != nil {
		return Task{}, false, err
	}
	sameImages, imgErr := s.taskInputImagesEqualTx(tx, t.ID, imageIDs)
	if imgErr != nil {
		return Task{}, false, imgErr
	}
	sameFiles, fileErr := s.taskInputFilesEqualTx(tx, t.ID, fileIDs)
	if fileErr != nil {
		return Task{}, false, fileErr
	}
	existingQuote, qErr := taskMessageQuoteTx(tx, t.ID)
	if qErr != nil {
		return Task{}, false, qErr
	}
	if t.BotID != bot || t.Goal != prompt || !t.IsChat() || !sameImages || !sameFiles || !messageQuotesEqual(existingQuote, quote) {
		return Task{}, false, ErrConflict
	}
	return t, true, nil
}

// SubmitMessage checks for a prior submission before applying today's feature
// availability. A settings change cannot reinterpret or duplicate a retry.
func (s *Store) SubmitMessage(bot, owner, key, prompt string, imageIDs, fileIDs []string, modelEnabled bool, directURL string, quotes ...*MessageQuote) (Task, error) {
	t, _, err := s.submitMessage(bot, owner, key, prompt, imageIDs, fileIDs, modelEnabled, directURL, false, quotes...)
	return t, err
}

// SubmitAndClaimDirect creates a chat message and immediately claims it as running
// when no active task holds the Bot, ahead of any queued tasks.
func (s *Store) SubmitAndClaimDirect(bot, owner, key, prompt string, imageIDs, fileIDs []string, modelEnabled bool, directURL string, quotes ...*MessageQuote) (Task, bool, error) {
	return s.submitMessage(bot, owner, key, prompt, imageIDs, fileIDs, modelEnabled, directURL, true, quotes...)
}

func (s *Store) submitMessage(bot, owner, key, prompt string, imageIDs, fileIDs []string, modelEnabled bool, directURL string, claimDirect bool, quotes ...*MessageQuote) (Task, bool, error) {
	if strings.HasPrefix(key, "internal:") {
		return Task{}, false, ErrConflict
	}
	quote, err := optionalMessageQuote(quotes)
	if err != nil {
		return Task{}, false, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, false, err
	}
	defer tx.Rollback()
	t, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE client_request_id=?`, key))
	if err == nil {
		sameImages, imgErr := s.taskInputImagesEqualTx(tx, t.ID, imageIDs)
		if imgErr != nil {
			return Task{}, false, imgErr
		}
		sameFiles, fileErr := s.taskInputFilesEqualTx(tx, t.ID, fileIDs)
		if fileErr != nil {
			return Task{}, false, fileErr
		}
		existingQuote, qErr := taskMessageQuoteTx(tx, t.ID)
		if qErr != nil {
			return Task{}, false, qErr
		}
		if t.BotID != bot || t.Goal != prompt || !t.IsChat() || !sameImages || !sameFiles || !messageQuotesEqual(existingQuote, quote) {
			return Task{}, false, ErrConflict
		}
		return t, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Task{}, false, err
	}
	wanted := Task{BotID: bot, Goal: prompt, Kind: KindChat}
	if !modelEnabled {
		if directURL == "" || len(imageIDs) > 0 || len(fileIDs) > 0 || quote != nil {
			return Task{}, false, ErrChatUnavailable
		}
		wanted.Kind, wanted.Site, wanted.Tabs = KindChatBrowse, directURL, 1
	}
	t, err = s.submitTx(tx, key, wanted)
	if err != nil {
		return t, false, err
	}
	imgBytes, err := s.bindImagesToTaskTx(tx, owner, t.ID, imageIDs)
	if err != nil {
		return Task{}, false, err
	}
	fileBytes, err := s.bindFilesToTaskTx(tx, owner, t.ID, fileIDs)
	if err != nil {
		return Task{}, false, err
	}
	if imgBytes+fileBytes > s.limits.ChatMessageMaxTotalBytes {
		return Task{}, false, ErrTooLarge
	}
	if err = saveMessageQuoteTx(tx, t.ID, quote); err != nil {
		return Task{}, false, err
	}
	if !claimDirect {
		return t, false, s.commitTaskAndEvents(tx)
	}
	var busy bool
	if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM tasks WHERE bot_id=? AND id<>? AND state IN ('running','waiting_user','pausing','manual'))`, bot, t.ID).Scan(&busy); err != nil {
		return Task{}, false, err
	}
	if busy {
		return Task{}, false, ErrConflict
	}
	t.RunID = ID()
	message := "正在思考"
	if t.Kind == KindChatBrowse {
		message = "正在准备浏览器页面"
		if t.Site == "" {
			message = "正在查找公开网页"
		}
	}
	t, err = transition(tx, t, "running", message)
	if err != nil {
		return Task{}, false, err
	}
	if err := reorderQueuedChatTurnsAfterTx(tx, bot, t.ID); err != nil {
		return Task{}, false, err
	}
	if t.Kind == KindChat {
		if err := startAssistantJournal(tx, t.ID); err != nil {
			return Task{}, false, err
		}
	}
	return t, true, s.commitTaskAndEvents(tx)
}

func loadQueuedChatTaskTx(tx *sql.Tx, bot, taskID string) (Task, error) {
	t, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE id=? AND bot_id=?`, taskID, bot))
	if err != nil {
		return Task{}, err
	}
	if !t.IsChat() || t.State != "queued" {
		return Task{}, ErrConflict
	}
	var isGroup, isInternal bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM group_task_links WHERE task_id=?), client_request_id LIKE 'internal:%' FROM tasks WHERE id=?`, taskID, taskID).Scan(&isGroup, &isInternal); err != nil {
		return Task{}, err
	}
	if isGroup || isInternal {
		return Task{}, ErrConflict
	}
	return t, nil
}

func reorderQueuedChatTurnsAfterTx(tx *sql.Tx, botID, promotedTaskID string) error {
	var promotedMsgID int64
	err := tx.QueryRow(`SELECT id FROM chat_messages WHERE task_id=? AND role='user' AND deleted=0`, promotedTaskID).Scan(&promotedMsgID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	rows, err := tx.Query(`SELECT m.id, m.conversation_id, m.task_id, m.body, m.created_at
		FROM chat_messages m
		JOIN tasks t ON t.id = m.task_id
		WHERE t.bot_id = ? AND t.state = 'queued' AND t.id <> ? AND m.role = 'user' AND m.deleted = 0 AND m.id < ?
		  AND NOT EXISTS(SELECT 1 FROM conversation_summaries cs WHERE cs.through_id = m.id)
		ORDER BY m.id ASC`, botID, promotedTaskID, promotedMsgID)
	if err != nil {
		return err
	}
	type rowItem struct {
		id     int64
		convID string
		taskID string
		body   string
		at     string
	}
	var toMove []rowItem
	for rows.Next() {
		var item rowItem
		if err := rows.Scan(&item.id, &item.convID, &item.taskID, &item.body, &item.at); err != nil {
			rows.Close()
			return err
		}
		toMove = append(toMove, item)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, item := range toMove {
		if _, err := tx.Exec(`DELETE FROM chat_messages WHERE id=?`, item.id); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO chat_messages(conversation_id,task_id,role,body,created_at) VALUES(?,?,'user',?,?)`,
			item.convID, item.taskID, item.body, item.at); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) DequeueChatMessage(bot, taskID, owner string) (DequeuedChatMessage, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return DequeuedChatMessage{}, err
	}
	defer tx.Rollback()
	t, err := loadQueuedChatTaskTx(tx, bot, taskID)
	if err != nil {
		return DequeuedChatMessage{}, err
	}
	quote, err := taskMessageQuoteTx(tx, taskID)
	if err != nil {
		return DequeuedChatMessage{}, err
	}
	imgs, err := s.reclaimTaskImagesTx(tx, owner, taskID)
	if err != nil {
		return DequeuedChatMessage{}, err
	}
	files, err := s.reclaimTaskFilesTx(tx, owner, taskID)
	if err != nil {
		return DequeuedChatMessage{}, err
	}
	if _, err := transition(tx, t, "cancelled", "已移回输入框编辑"); err != nil {
		return DequeuedChatMessage{}, err
	}
	if _, err := tx.Exec(`UPDATE chat_messages SET deleted=1 WHERE task_id=? AND role='user'`, taskID); err != nil {
		return DequeuedChatMessage{}, err
	}
	if err := s.commitTaskAndEvents(tx); err != nil {
		return DequeuedChatMessage{}, err
	}
	return DequeuedChatMessage{
		Text:   t.Goal,
		Quote:  quote,
		Images: imgs,
		Files:  files,
	}, nil
}

func (s *Store) DeleteQueuedChatMessage(bot, taskID string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	t, err := loadQueuedChatTaskTx(tx, bot, taskID)
	if err != nil {
		return err
	}
	if _, err := transition(tx, t, "cancelled", "已从队列移除"); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE chat_messages SET deleted=1 WHERE task_id=? AND role='user'`, taskID); err != nil {
		return err
	}
	return s.commitTaskAndEvents(tx)
}

// RegenerateChatTurn clears the previous assistant output and re-queues the
// existing chat turn in place without creating a duplicate user message.
func (s *Store) RegenerateChatTurn(bot, taskID string, modelEnabled bool, directURLForGoal func(string) string) (Task, error) {
	if s.TaskAdmissionPaused() {
		return Task{}, ErrUpdateInProgress
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()

	var convID string
	if err = tx.QueryRow(`SELECT c.id FROM conversations c JOIN bots b ON b.id=c.bot_id WHERE b.id=? AND b.archived=0`, bot).Scan(&convID); err != nil {
		return Task{}, err
	}
	t, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE id=? AND bot_id=?`, taskID, bot))
	if err != nil {
		return Task{}, err
	}
	if !t.IsChat() {
		return Task{}, ErrConflict
	}
	var isGroup, isWelcome bool
	if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM group_task_links WHERE task_id=?), client_request_id LIKE 'internal:welcome:%' FROM tasks WHERE id=?`, taskID, taskID).Scan(&isGroup, &isWelcome); err != nil {
		return Task{}, err
	}
	if isGroup || isWelcome {
		return Task{}, ErrConflict
	}
	var busy bool
	if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM tasks WHERE bot_id=? AND state IN ('queued','running','pausing','waiting_user','manual'))`, bot).Scan(&busy); err != nil {
		return Task{}, err
	}
	if busy {
		return Task{}, ErrConflict
	}

	var userBody string
	var userDeleted bool
	if err = tx.QueryRow(`SELECT body,deleted FROM chat_messages WHERE conversation_id=? AND task_id=? AND role='user'`, convID, taskID).Scan(&userBody, &userDeleted); err != nil {
		return Task{}, err
	}
	if userDeleted {
		return Task{}, ErrConflict
	}
	var hasImages, hasFiles bool
	if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM chat_input_images WHERE task_id=?), EXISTS(SELECT 1 FROM chat_input_files WHERE task_id=?)`, taskID, taskID).Scan(&hasImages, &hasFiles); err != nil {
		return Task{}, err
	}
	if strings.TrimSpace(userBody) == "" && !hasImages && !hasFiles {
		return Task{}, ErrConflict
	}

	wantedKind, wantedSite, wantedTabs := KindChat, "", 0
	if !modelEnabled {
		var directURL string
		if !hasImages && !hasFiles && directURLForGoal != nil {
			directURL = directURLForGoal(t.Goal)
		}
		if directURL == "" {
			return Task{}, ErrChatUnavailable
		}
		wantedKind, wantedSite, wantedTabs = KindChatBrowse, directURL, 1
	}

	obsoleteShotKeys, err := collectStorageKeysTx(tx, `SELECT storage_key FROM public_screenshots WHERE task_id=?`, taskID)
	if err != nil {
		return Task{}, err
	}
	obsoleteAttKeys, err := collectStorageKeysTx(tx, `SELECT storage_key FROM chat_attachments WHERE task_id=?`, taskID)
	if err != nil {
		return Task{}, err
	}
	obsoleteKeys := append(obsoleteShotKeys, obsoleteAttKeys...)

	for _, stmt := range []struct {
		query string
		args  []any
	}{
		{`DELETE FROM chat_messages WHERE conversation_id=? AND task_id=? AND role='assistant'`, []any{convID, taskID}},
		{`DELETE FROM browse_artifacts WHERE task_id=?`, []any{taskID}},
		{`DELETE FROM public_screenshots WHERE task_id=?`, []any{taskID}},
		{`DELETE FROM chat_attachments WHERE task_id=?`, []any{taskID}},
		{`DELETE FROM bot_exchanges WHERE parent_task_id=?`, []any{taskID}},
		{`DELETE FROM assistant_checkpoints WHERE task_id=?`, []any{taskID}},
		{`DELETE FROM tool_output_archives WHERE task_id=?`, []any{taskID}},
		{`DELETE FROM task_events WHERE task_id=? AND type<>?`, []any{taskID, messageQuoteEvent}},
		{`DELETE FROM conversation_summaries WHERE conversation_id=?`, []any{convID}},
		{`UPDATE routine_runs SET retry_at=0 WHERE task_id=?`, []any{taskID}},
	} {
		if _, err = tx.Exec(stmt.query, stmt.args...); err != nil {
			return Task{}, err
		}
	}

	t.Kind, t.Site, t.Tabs, t.Automate = wantedKind, wantedSite, wantedTabs, false
	t.RunID = ""
	t.State, t.Message, t.Updated = "queued", "排队等待中", now()
	t.Version++
	t.Notice = ""
	t.PendingInput = nil
	t.InputReceipt = nil
	if _, err = tx.Exec(`UPDATE tasks SET state=?,message=?,updated_at=?,version=?,run_id='',site=?,tabs=?,automate=?,kind=? WHERE id=?`,
		t.State, t.Message, t.Updated, t.Version, t.Site, t.Tabs, t.Automate, t.Kind, t.ID); err != nil {
		return Task{}, err
	}
	if err = event(tx, t.ID, t.State, t.Message); err != nil {
		return Task{}, err
	}
	if err = s.commitTaskAndEvents(tx); err != nil {
		return Task{}, err
	}
	s.deleteMediaKeys(obsoleteKeys...)
	return t, nil
}

func newChatTask(botID, prompt, site string) Task {
	t := Task{BotID: botID, Goal: prompt, Kind: KindChat}
	if site != "" {
		t.Site, t.Tabs, t.Automate, t.Kind = site, 1, true, KindChatBrowse
	}
	return t
}

// CompleteChat stores the assistant's reply and success together. The result
// is shown in the thread, not copied into the general task event feed.
func (s *Store) CompleteChat(id string, version int, reply string) (Task, error) {
	return s.completeChat(id, version, reply, "")
}

func saveBotWelcome(tx *sql.Tx, botID, convID, body string) error {
	body = strings.TrimSpace(body)
	if body == "" {
		return nil
	}
	if !utf8.ValidString(body) || strings.ContainsRune(body, 0) {
		return ErrConflict
	}
	key := "internal:welcome:" + botID
	ts := now()
	taskID := ID()
	if _, err := tx.Exec(`INSERT INTO tasks(id,bot_id,client_request_id,goal,kind,state,version,run_id,message,created_at,updated_at,site,tabs,automate)
		VALUES(?,?,?,?,?, 'succeeded', 1, '', '已发送首条问候消息', ?, ?, '', 0, 0)`,
		taskID, botID, key, "", KindChat, ts, ts); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO chat_messages(conversation_id,task_id,role,body,created_at) VALUES(?,?, 'user', '', ?),(?,?, 'assistant', ?, ?)`,
		convID, taskID, ts, convID, taskID, body, ts); err != nil {
		return err
	}
	return event(tx, taskID, "succeeded", "Bot 已主动向你打招呼")
}

func (s *Store) CompleteBrowse(id string, version int, reply, url string) (Task, error) {
	return s.completeChat(id, version, reply, url)
}

type BrowseReceipt struct{ URL, Evidence string }

// FinishAssistant stores the model's reply independently of verified screenshots
// and attachments. A blocked action does not erase a valid conversational reply.
func (s *Store) FinishAssistant(id string, version int, reply, blocked string, screenshot *PublicScreenshot, attachments ...*ChatAttachment) (Task, error) {
	if len(attachments) > s.limits.BotAttachmentMaxCount {
		return Task{}, ErrConflict
	}
	var total int64
	for _, file := range attachments {
		if file == nil && len(attachments) > 1 {
			return Task{}, ErrConflict
		}
		if file != nil {
			sz := file.ByteSize()
			if sz > s.limits.BotAttachmentMaxBytes {
				return Task{}, ErrTooLarge
			}
			total += sz
		}
	}
	if total > s.limits.BotTurnAttachmentTotalBytes {
		return Task{}, ErrTooLarge
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	committed := false
	var promotedKeys []string
	defer func() {
		if !committed {
			s.deleteMediaKeys(promotedKeys...)
		}
	}()

	t, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE id=?`, id))
	if err != nil {
		return t, err
	}
	if t.Kind != KindChat || t.Site != "" || t.State != "running" || t.Version != version || (blocked == "" && strings.TrimSpace(reply) == "") {
		return t, ErrConflict
	}
	if strings.TrimSpace(reply) != "" {
		if err = appendChatReply(tx, id, reply); err != nil {
			return t, err
		}
	}
	if screenshot != nil {
		if strings.TrimSpace(reply) == "" {
			return t, ErrConflict
		}
		key, shotErr := s.savePublicScreenshot(tx, id, *screenshot)
		if key != "" {
			promotedKeys = append(promotedKeys, key)
		}
		if shotErr != nil {
			return t, shotErr
		}
	}
	for i, file := range attachments {
		if file == nil {
			continue
		}
		if strings.TrimSpace(reply) == "" || blocked != "" {
			return t, ErrConflict
		}
		key, attErr := s.saveChatAttachmentAt(tx, id, i, file)
		if key != "" {
			promotedKeys = append(promotedKeys, key)
		}
		if attErr != nil {
			return t, attErr
		}
	}
	if blocked == "" {
		message := "模型已回复；没有登记操作回执"
		if screenshot != nil || len(attachments) > 0 && attachments[0] != nil {
			message = "模型已回复，已附核对结果"
		} else {
			var workspaceOpened bool
			if err = tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM task_events WHERE task_id=? AND type='browser_workspace')`, id).Scan(&workspaceOpened); err != nil {
				return t, err
			}
			if workspaceOpened {
				message = "已打开 Bot 浏览器页面"
			}
		}
		t, err = transition(tx, t, "succeeded", message)
	} else {
		t, err = transition(tx, t, "failed", blocked)
	}
	if err != nil {
		return t, err
	}
	if err = s.commitTaskAndEvents(tx); err != nil {
		return t, err
	}
	committed = true
	return t, nil
}

func (s *Store) ChatTriggerScheduled(id string) (scheduled bool, err error) {
	err = s.readDB().QueryRow(`SELECT client_request_id LIKE 'internal:routine:%' FROM tasks WHERE id=?`, id).Scan(&scheduled)
	return
}

func (s *Store) CanInterjectChat(id string) (bool, error) {
	var ok bool
	err := s.readDB().QueryRow(`SELECT kind='chat' AND (client_request_id NOT LIKE 'internal:%' OR client_request_id LIKE 'internal:routine:%' OR client_request_id LIKE 'internal:delegate:%')
		FROM tasks WHERE id=?`, id).Scan(&ok)
	return ok, err
}

func (s *Store) completeChat(id string, version int, reply, url string) (Task, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	t, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE id=?`, id))
	if err != nil {
		return t, err
	}
	if !t.IsChat() || t.State != "running" || t.Version != version {
		return t, ErrConflict
	}
	if t.IsChatOpen() && url == "" {
		return t, ErrConflict
	}
	if url != "" {
		if t.Kind != KindChatBrowse {
			return t, ErrConflict
		}
		if _, err = tx.Exec(`INSERT INTO browse_artifacts(task_id,observed_url) VALUES(?,?)`, id, url); err != nil {
			return t, err
		}
	}
	if err := appendChatReply(tx, id, reply); err != nil {
		return t, err
	}
	t, err = transition(tx, t, "succeeded", "已完成，结果见对话")
	if err != nil {
		return t, err
	}
	return t, s.commitTaskAndEvents(tx)
}

func appendChatReply(tx *sql.Tx, id, reply string) error {
	var isGroup bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM group_task_links WHERE task_id=?)`, id).Scan(&isGroup); err != nil {
		return err
	}
	var res sql.Result
	var err error
	if isGroup {
		res, err = tx.Exec(`UPDATE group_messages SET body=? WHERE task_id=? AND sender_type='bot'`, reply, id)
	} else {
		res, err = tx.Exec(`INSERT INTO chat_messages(conversation_id,task_id,role,body,created_at)
 SELECT conversation_id,task_id,'assistant',?,? FROM chat_messages WHERE task_id=? AND role='user'`, reply, now(), id)
	}
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return sql.ErrNoRows
	}
	_, err = tx.Exec(`UPDATE bot_exchanges SET reply=? WHERE delegated_task_id=?`, reply, id)
	return err
}

func (s *Store) ConversationID(botID string) (string, error) {
	var id string
	err := s.readDB().QueryRow(`SELECT c.id FROM conversations c JOIN bots b ON b.id=c.bot_id WHERE b.id=? AND b.archived=0`, botID).Scan(&id)
	return id, err
}

func (s *Store) Conversation(botID string, before int64) (Conversation, error) {
	id, err := s.ConversationID(botID)
	if err != nil {
		return Conversation{}, err
	}
	c := Conversation{ID: id}
	const pageSize = 20
	turns, _, err := s.chatTurns(c.ID, before, pageSize+1, 0, "", -1, false)
	if err != nil {
		return c, err
	}
	if len(turns) > pageSize {
		turns = turns[1:]
		c.NextBefore = turns[0].ID
	}
	c.Turns = turns
	return c, nil
}

func (s *Store) ChatReply(task string) (string, error) {
	var text string
	err := s.readDB().QueryRow(`SELECT body FROM chat_messages WHERE task_id=? AND role='assistant'`, task).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		err = s.readDB().QueryRow(`SELECT body FROM group_messages WHERE task_id=? AND sender_type='bot'`, task).Scan(&text)
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil
		}
	}
	return text, err
}

// Keep the initial replay bounded by size, not by turn count. Older turns
// remain in SQLite and can be read on demand without altering the conversation.
const chatHistoryBytes = 64 << 10
const olderHistoryBytes = 32 << 10

func (s *Store) ChatContext(t Task) (role string, turns []ChatTurn, olderBefore int64, err error) {
	return s.chatContext(t, 0, chatHistoryBytes, "")
}

// BudgetedChatContext excludes even one oversized historical turn if it
// cannot fit. The original is still available in the conversation and store.
func (s *Store) BudgetedChatContext(t Task, budget int) (string, []ChatTurn, int64, error) {
	return s.budgetedChatContext(t, budget, "")
}

// BudgetedInterjectionContext also includes earlier unanswered user messages
// from this same parent execution. It does not include unfinished assistant
// output, other active tasks, or authorized-read results.
func (s *Store) BudgetedInterjectionContext(t Task, parent string, budget int) (string, []ChatTurn, int64, error) {
	if parent == "" {
		return "", nil, 0, ErrConflict
	}
	var matches bool
	if err := s.readDB().QueryRow(`SELECT EXISTS(SELECT 1 FROM chat_interjections i JOIN tasks p ON p.id=i.parent_task_id JOIN tasks child ON child.id=i.task_id WHERE i.task_id=? AND i.parent_task_id=? AND p.bot_id=? AND child.bot_id=p.bot_id)`, t.ID, parent, t.BotID).Scan(&matches); err != nil {
		return "", nil, 0, err
	}
	if !matches {
		return "", nil, 0, ErrConflict
	}
	return s.budgetedChatContext(t, budget, parent)
}

func (s *Store) budgetedChatContext(t Task, budget int, parent string) (string, []ChatTurn, int64, error) {
	thread, id, role, err := s.chatPosition(t)
	if err != nil {
		return "", nil, 0, err
	}
	turns, before, err := s.chatTurns(thread, id, -1, max(1, budget), "", -1, true, parent)
	return role, turns, before, err
}

func (s *Store) OlderChatContext(t Task, before int64) (turns []ChatTurn, olderBefore int64, err error) {
	return s.OlderChatContextBudget(t, before, olderHistoryBytes)
}

func (s *Store) OlderChatContextBudget(t Task, before int64, budget int) (turns []ChatTurn, olderBefore int64, err error) {
	if before <= 0 {
		return nil, 0, ErrConflict
	}
	_, turns, olderBefore, err = s.chatContext(t, before, budget, "")
	return
}

func (s *Store) SearchChatContext(t Task, query string) ([]ChatTurn, error) {
	return s.SearchChatContextBudget(t, query, olderHistoryBytes)
}

func (s *Store) SearchChatContextBudget(t Task, query string, budget int) ([]ChatTurn, error) {
	if query = strings.TrimSpace(query); query == "" || len(query) > 512 {
		return nil, ErrConflict
	}
	_, turns, _, err := s.chatContext(t, 0, budget, query)
	return turns, err
}

// The cursor can move only backward from the user turn being executed, in
// that Bot's thread. Failed turns do not need an assistant row to be included.
func (s *Store) chatPosition(t Task) (thread string, id int64, role string, err error) {
	err = s.readDB().QueryRow(`SELECT u.conversation_id,u.id,b.role FROM chat_messages u JOIN conversations c ON u.conversation_id=c.id
 JOIN bots b ON c.bot_id=b.id WHERE b.id=? AND u.task_id=? AND u.role='user'`, t.BotID, t.ID).Scan(&thread, &id, &role)
	return
}

func (s *Store) chatContext(t Task, before int64, budget int, query string) (role string, turns []ChatTurn, olderBefore int64, err error) {
	thread, id, role, err := s.chatPosition(t)
	if err != nil {
		return "", nil, 0, err
	}
	if before <= 0 || before > id {
		before = id
	}
	limit := -1
	if query != "" {
		limit = 12
	}
	turns, olderBefore, err = s.chatTurns(thread, before, limit, max(1, budget), query, -1, false)
	return
}

const chatContextEligible = ` AND u.deleted=0 AND COALESCE(a.deleted,0)=0 AND ((t.state='succeeded' AND (a.id IS NOT NULL OR EXISTS(SELECT 1 FROM task_events WHERE task_id=t.id AND type='assistant_notice') OR EXISTS(SELECT 1 FROM chat_interjections i WHERE i.parent_task_id=t.id OR i.task_id=t.id))) OR t.state IN ('failed','cancelled','interrupted'))`

// A non-negative compactionAfter selects the oldest eligible segment above
// that cursor, rather than the newest (normal replay and history tools).
func (s *Store) chatTurns(thread string, before int64, limit, contextBudget int, matching string, compactionAfter int64, strict bool, interjectionParent ...string) ([]ChatTurn, int64, error) {
	ui := contextBudget == 0 && compactionAfter < 0
	query := `SELECT u.id,t.id,CASE WHEN b.observed_url<>'' THEN 'chat_browse' ELSE t.kind END,t.site,CASE WHEN u.deleted=0 THEN u.body ELSE '' END,CASE WHEN a.deleted=0 THEN a.body ELSE '' END,COALESCE(b.observed_url,''),COALESCE(b.evidence,''),t.state,t.message,u.created_at,COALESCE(p.source_url,''),COALESCE(p.width,0),COALESCE(p.height,0),
	 CASE WHEN t.state='running' THEN COALESCE((SELECT message FROM task_events WHERE task_id=t.id ORDER BY id DESC LIMIT 1),'') ELSE '' END,
	 EXISTS(SELECT 1 FROM task_events WHERE task_id=t.id AND type='browser_workspace'),
	 EXISTS(SELECT 1 FROM task_events WHERE task_id=t.id AND type='workspace_screenshot'),
	 EXISTS(SELECT 1 FROM task_events WHERE task_id=t.id AND type='host_screenshot'),COALESCE(f.name,''),COALESCE(f.size_bytes,0),
	 COALESCE((SELECT json_group_array(json_object('name',name,'size',size)) FROM (SELECT name,size_bytes AS size FROM chat_attachments WHERE task_id=t.id AND position>0 ORDER BY position)),'[]'),
	 CASE WHEN u.deleted=0 THEN (SELECT json_group_array(json_object('id',id,'name',name,'mime_type',mime_type,'size',size))
	  FROM (SELECT id,name,mime_type,size_bytes AS size FROM chat_input_files WHERE task_id=t.id ORDER BY position)) ELSE '[]' END,
	 CASE WHEN u.deleted=0 THEN (SELECT json_group_array(json_object('id',id,'name',name,'mime_type',mime_type,'size',size,'width',width,'height',height))
	  FROM (SELECT id,name,mime_type,width,height,size_bytes AS size FROM chat_input_images WHERE task_id=t.id ORDER BY position)) ELSE '[]' END,
	 u.deleted,COALESCE(a.deleted,0),COALESCE((SELECT message FROM task_events WHERE task_id=t.id AND type='assistant_notice' ORDER BY id DESC LIMIT 1),''),
	 t.version,
	 CASE WHEN ? AND t.state='waiting_user' THEN COALESCE((SELECT message FROM task_events WHERE task_id=t.id AND type='user_input_prompt' ORDER BY id DESC LIMIT 1),'') ELSE '' END,
	 CASE WHEN ? THEN COALESCE((SELECT message FROM task_events WHERE task_id=t.id AND type='user_input_reply' ORDER BY id DESC LIMIT 1),'') ELSE '' END,
	 CASE WHEN u.deleted=0 THEN COALESCE((SELECT message FROM task_events WHERE task_id=t.id AND type='message_quote' ORDER BY id DESC LIMIT 1),'') ELSE '' END
 FROM chat_messages u JOIN tasks t ON u.task_id=t.id LEFT JOIN chat_messages a ON a.task_id=t.id AND a.role='assistant'
 LEFT JOIN browse_artifacts b ON b.task_id=t.id
 LEFT JOIN public_screenshots p ON p.task_id=t.id
 LEFT JOIN chat_attachments f ON f.task_id=t.id AND f.position=0
WHERE u.conversation_id=? AND u.role='user' AND (u.deleted=0 OR (a.id IS NOT NULL AND a.deleted=0))`
	args := []any{ui, ui, thread}
	if before > 0 {
		query += ` AND u.id<?`
		args = append(args, before)
	}
	if contextBudget > 0 {
		query += ` AND u.deleted=0 AND COALESCE(a.deleted,0)=0`
		if len(interjectionParent) > 0 && interjectionParent[0] != "" {
			query += ` AND (((t.state='succeeded' AND a.id IS NOT NULL) OR t.state IN ('failed','cancelled','interrupted')) OR (t.state='running' AND EXISTS(SELECT 1 FROM chat_interjections i WHERE i.task_id=t.id AND i.parent_task_id=?)))`
			args = append(args, interjectionParent[0])
		} else {
			query += chatContextEligible
		}
	}
	if matching != "" {
		query += ` AND instr(lower(u.body || char(10) || COALESCE(a.body,'') || char(10) || t.message || char(10) || COALESCE(b.observed_url,'') || char(10) || COALESCE(b.evidence,'') || char(10) || COALESCE(p.source_url,'')), lower(?)) > 0`
		args = append(args, matching)
	}
	compact := compactionAfter >= 0
	order := ` ORDER BY u.id DESC LIMIT ?`
	if compact {
		query += ` AND u.id>?`
		args = append(args, compactionAfter)
		order = ` ORDER BY u.id ASC LIMIT ?`
	}
	rows, err := s.readDB().Query(query+order, append(args, limit)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	turns := make([]ChatTurn, 0, 24)
	var olderBefore int64
	for rows.Next() {
		var t ChatTurn
		var shot ScreenshotInfo
		var attachment AttachmentInfo
		var extraJSON, filesJSON, imagesJSON, promptJSON, receiptJSON, quoteJSON string
		if err := rows.Scan(&t.ID, &t.TaskID, &t.Kind, &t.Site, &t.Prompt, &t.Reply, &t.Browse, &t.Evidence, &t.State, &t.Message, &t.Created, &shot.URL, &shot.Width, &shot.Height, &t.Progress, &t.WorkspaceOpened, &shot.Workspace, &shot.Host, &attachment.Name, &attachment.Size, &extraJSON, &filesJSON, &imagesJSON, &t.PromptDeleted, &t.ReplyDeleted, &t.Notice, &t.TaskVersion, &promptJSON, &receiptJSON, &quoteJSON); err != nil {
			return nil, 0, err
		}
		if err := json.Unmarshal([]byte(filesJSON), &t.InputFiles); err != nil {
			return nil, 0, err
		}
		if err := json.Unmarshal([]byte(imagesJSON), &t.InputImages); err != nil {
			return nil, 0, err
		}
		if !t.PromptDeleted {
			t.Quote = parseMessageQuote(quoteJSON)
		}
		if shot.URL != "" {
			t.Screenshot = &shot
		}
		if err := applyAttachmentInfo(&t.Attachment, &t.Attachments, attachment, extraJSON); err != nil {
			return nil, 0, err
		}
		if t.ReplyDeleted {
			t.Notice = ""
			t.Browse = ""
			t.Evidence = ""
			t.Screenshot = nil
			t.Attachment = nil
			t.Attachments = nil
			t.WorkspaceOpened = false
		} else {
			t.PendingInput = parseUserInputPrompt(promptJSON)
			t.InputReceipt = parseUserInputReceipt(receiptJSON)
		}
		if contextBudget > 0 {
			// Count the text sent to the model plus overhead for the turn and
			// associated task record. Do not cut individual messages mid-turn.
			size := len(t.Prompt) + len(t.Reply) + len(t.Browse) + len(t.Evidence) + len(t.Message) + len(t.Notice) + len(shot.URL) + 256
			if t.Quote != nil {
				size += len(t.Quote.Text) + len(t.Quote.SenderName) + 32
			}
			if size > contextBudget && len(turns) > 0 {
				olderBefore = turns[len(turns)-1].ID
				break
			}
			if size > contextBudget && strict {
				olderBefore = before
				break
			}
			// A single legacy turn larger than the byte budget must not make
			// paging get stuck. Include it whole; normal replies are size-capped.
			contextBudget = max(1, contextBudget-size)
		}
		turns = append(turns, t)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	rows.Close()
	if !compact {
		slices.Reverse(turns)
	}
	if ui {
		taskIDs := make([]string, 0, len(turns))
		for i := range turns {
			if !turns[i].ReplyDeleted {
				taskIDs = append(taskIDs, turns[i].TaskID)
			}
		}
		notices, steps, exchanges, err := s.hydrateTaskChatDetails(taskIDs)
		if err != nil {
			return nil, 0, err
		}
		for i := range turns {
			if !turns[i].ReplyDeleted {
				turns[i].Exchanges = exchanges[turns[i].TaskID]
				turns[i].Notices = notices[turns[i].TaskID]
				turns[i].Steps = steps[turns[i].TaskID]
			}
		}
	}
	return turns, olderBefore, nil
}

func inPlaceholders[T comparable](vals []T) (string, []any) {
	var zero T
	seen := make(map[T]struct{}, len(vals))
	args := make([]any, 0, len(vals))
	for _, v := range vals {
		if v == zero {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		args = append(args, v)
	}
	if len(args) == 0 {
		return "", nil
	}
	return strings.Repeat(",?", len(args))[1:], args
}

func applyAttachmentInfo(target **AttachmentInfo, all *[]AttachmentInfo, att AttachmentInfo, extraJSON string) error {
	if att.Name == "" {
		return nil
	}
	*target = &att
	var extras []AttachmentInfo
	if err := json.Unmarshal([]byte(extraJSON), &extras); err != nil {
		return err
	}
	if len(extras) > 0 {
		*all = append([]AttachmentInfo{att}, extras...)
	}
	return nil
}

func (s *Store) hydrateTaskChatDetails(taskIDs []string) (map[string][]string, map[string][]Event, map[string][]BotExchange, error) {
	notices, err := s.taskNoticesBatch(taskIDs)
	if err != nil {
		return nil, nil, nil, err
	}
	steps, err := s.taskStepsBatch(taskIDs)
	if err != nil {
		return nil, nil, nil, err
	}
	exchanges, err := s.botExchangesBatch(taskIDs)
	if err != nil {
		return nil, nil, nil, err
	}
	return notices, steps, exchanges, nil
}

func (s *Store) taskNoticesBatch(taskIDs []string) (map[string][]string, error) {
	placeholders, inArgs := inPlaceholders(taskIDs)
	if placeholders == "" {
		return nil, nil
	}
	args := append([]any{assistantNoticeEvent}, inArgs...)
	rows, err := s.readDB().Query(`SELECT task_id,message FROM task_events WHERE type=? AND message<>'' AND task_id IN (`+placeholders+`) ORDER BY task_id, id ASC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string][]string)
	for rows.Next() {
		var taskID, msg string
		if err := rows.Scan(&taskID, &msg); err != nil {
			return nil, err
		}
		if cur := out[taskID]; len(cur) > 0 && cur[len(cur)-1] == msg {
			continue
		}
		out[taskID] = append(out[taskID], msg)
	}
	return out, rows.Err()
}

func (s *Store) taskStepsBatch(taskIDs []string) (map[string][]Event, error) {
	placeholders, args := inPlaceholders(taskIDs)
	if placeholders == "" {
		return nil, nil
	}
	rows, err := s.readDB().Query(`SELECT id,task_id,type,message,time FROM (
		SELECT id,task_id,type,message,time,ROW_NUMBER() OVER (PARTITION BY task_id ORDER BY id DESC) AS rn
		FROM task_events
		WHERE message<>'' AND type NOT IN ('queued','running','succeeded','user_input_prompt','user_input_reply','assistant_notice','routine_reminder','message_quote') AND task_id IN (`+placeholders+`)
	) WHERE rn<=64 ORDER BY task_id ASC, id ASC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string][]Event)
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.TaskID, &e.Type, &e.Message, &e.Time); err != nil {
			return nil, err
		}
		out[e.TaskID] = append(out[e.TaskID], e)
	}
	return out, rows.Err()
}
