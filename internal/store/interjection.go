package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

// SubmitInterjection persists a separate chat turn without changing the parent task.
// The returned boolean is true only for a newly claimed interjection.
func (s *Store) SubmitInterjection(bot, key, text, parent string, quotes ...*MessageQuote) (Task, bool, error) {
	t, _, created, err := s.submitInterjection(bot, key, text, parent, 0, quotes...)
	return t, created, err
}

// SubmitResumingInterjection atomically records the new message and resumes a
// waiting task. The caller must first exclude actual or pending human control.
// A retried request never resumes the parent a second time.
func (s *Store) SubmitResumingInterjection(bot, key, text string, parent Task, quotes ...*MessageQuote) (Task, Task, bool, error) {
	if parent.Version < 1 {
		return Task{}, Task{}, false, ErrConflict
	}
	return s.submitInterjection(bot, key, text, parent.ID, parent.Version, quotes...)
}

func (s *Store) submitInterjection(bot, key, text, parent string, resumeVersion int, quotes ...*MessageQuote) (Task, Task, bool, error) {
	if strings.HasPrefix(key, "internal:") {
		return Task{}, Task{}, false, ErrConflict
	}
	quote, err := optionalMessageQuote(quotes)
	if err != nil {
		return Task{}, Task{}, false, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, Task{}, false, err
	}
	defer tx.Rollback()
	existing, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE client_request_id=?`, key))
	if err == nil {
		existingQuote, qErr := taskMessageQuoteTx(tx, existing.ID)
		if qErr != nil {
			return Task{}, Task{}, false, qErr
		}
		if existing.BotID != bot || existing.Goal != text || existing.Kind != KindChat || !messageQuotesEqual(existingQuote, quote) {
			return Task{}, Task{}, false, ErrConflict
		}
		return existing, Task{}, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Task{}, Task{}, false, err
	}
	parentTask, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE id=? AND bot_id=? AND kind='chat'`, parent, bot))
	if err != nil {
		return Task{}, Task{}, false, err
	}
	if parentTask.State != "manual" && parentTask.State != "waiting_user" && parentTask.State != "running" {
		return Task{}, Task{}, false, ErrConflict
	}
	if resumeVersion > 0 && (parentTask.State != "waiting_user" || parentTask.Version != resumeVersion) {
		return Task{}, Task{}, false, ErrConflict
	}
	t, err := s.submitTx(tx, key, newChatTask(bot, text, ""))
	if err != nil {
		return Task{}, Task{}, false, err
	}
	if err = saveMessageQuoteTx(tx, t.ID, quote); err != nil {
		return Task{}, Task{}, false, err
	}
	if _, err = tx.Exec(`INSERT INTO chat_interjections(task_id,parent_task_id) VALUES(?,?)`, t.ID, parent); err != nil {
		return Task{}, Task{}, false, err
	}
	t.RunID = ID()
	t, err = transition(tx, t, "running", "正在回应插话")
	if err != nil {
		return Task{}, Task{}, false, err
	}
	if resumeVersion > 0 {
		parentTask, err = transition(tx, parentTask, "running", "已收到补充消息，正在重新观察页面并继续")
		if err != nil {
			return Task{}, Task{}, false, err
		}
	}
	if err := s.commitEvents(tx); err != nil {
		return Task{}, Task{}, false, err
	}
	return t, parentTask, true, nil
}

func (s *Store) InterjectionItems(parent string) ([]InterjectionItem, error) {
	rows, err := s.db.Query(`SELECT t.goal, COALESCE((SELECT message FROM task_events WHERE task_id=t.id AND type=? ORDER BY id DESC LIMIT 1),'')
		FROM chat_interjections i JOIN tasks t ON t.id=i.task_id
		WHERE i.parent_task_id=? AND t.state NOT IN ('cancelled','interrupted')
		ORDER BY t.created_at,t.rowid`, messageQuoteEvent, parent)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var result []InterjectionItem
	for rows.Next() {
		var prompt, quoteRaw string
		if err := rows.Scan(&prompt, &quoteRaw); err != nil {
			return nil, err
		}
		result = append(result, InterjectionItem{
			Prompt: prompt,
			Quote:  parseMessageQuote(quoteRaw),
		})
	}
	return result, rows.Err()
}

func (s *Store) InterjectionPrompts(parent string) ([]string, error) {
	items, err := s.InterjectionItems(parent)
	if err != nil {
		return nil, err
	}
	result := make([]string, len(items))
	for i, item := range items {
		result[i] = item.Prompt
	}
	return result, nil
}

// IsInternalTask reports whether task id was created internally (e.g. routine or delegation).
func (s *Store) IsInternalTask(id string) (bool, error) {
	var internal bool
	err := s.db.QueryRow(`SELECT client_request_id LIKE 'internal:%' FROM tasks WHERE id=?`, id).Scan(&internal)
	return internal, err
}

func (s *Store) findExistingChatTurnTx(tx *sql.Tx, bot, key, text string, imageIDs, fileIDs []string, quote *MessageQuote) (Task, bool, error) {
	existing, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE client_request_id=?`, key))
	if err == nil {
		sameImages, imgErr := s.taskInputImagesEqualTx(tx, existing.ID, imageIDs)
		if imgErr != nil {
			return Task{}, false, imgErr
		}
		sameFiles, fileErr := s.taskInputFilesEqualTx(tx, existing.ID, fileIDs)
		if fileErr != nil {
			return Task{}, false, fileErr
		}
		existingQuote, qErr := taskMessageQuoteTx(tx, existing.ID)
		if qErr != nil {
			return Task{}, false, qErr
		}
		if existing.BotID != bot || existing.Goal != text || existing.Kind != KindChat || !sameImages || !sameFiles || !messageQuotesEqual(existingQuote, quote) {
			return Task{}, false, ErrConflict
		}
		return existing, true, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, false, nil
	}
	return Task{}, false, err
}

func resolveSteerRootTx(tx *sql.Tx, id, bot, candidate string) (string, error) {
	rootID := candidate
	if rootID == "" {
		if err := tx.QueryRow(`SELECT parent_task_id FROM chat_interjections WHERE task_id=?`, id).Scan(&rootID); err != nil {
			if !errors.Is(err, sql.ErrNoRows) {
				return "", err
			}
			rootID = id
		}
	}
	var rootValid bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM tasks WHERE id=? AND bot_id=? AND kind='chat')`, rootID, bot).Scan(&rootValid); err != nil {
		return "", err
	}
	if !rootValid {
		return "", ErrConflict
	}
	return rootID, nil
}

func queuedSteersTx(tx *sql.Tx, bot, rootID string) ([]Task, error) {
	rows, err := tx.Query(`SELECT `+columns+` FROM tasks
		WHERE bot_id=? AND state='queued' AND id IN (SELECT task_id FROM chat_interjections WHERE parent_task_id=?)
		ORDER BY created_at ASC, rowid ASC`, bot, rootID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var queued []Task
	for rows.Next() {
		q, err := scan(rows)
		if err != nil {
			return nil, err
		}
		queued = append(queued, q)
	}
	return queued, rows.Err()
}

func supersedePendingInputTx(tx *sql.Tx, parent Task) (*UserInputReceipt, error) {
	if parent.PendingInput == nil {
		return nil, nil
	}
	if parent.PendingInput.Confirmation {
		return nil, ErrConflict
	}
	checkpoint, resume, err := loadAssistantCheckpoint(tx, parent.ID)
	if err != nil {
		return nil, err
	}
	if checkpoint.ApprovalHash != "" {
		return nil, ErrConflict
	}
	receipt := UserInputReceipt{
		PromptID:   parent.PendingInput.PromptID,
		Title:      parent.PendingInput.Title,
		CustomText: "已改由后续消息继续",
	}
	encodedReceipt, err := json.Marshal(receipt)
	if err != nil {
		return nil, err
	}
	if err := event(tx, parent.ID, userInputPromptEvent, ""); err != nil {
		return nil, err
	}
	if err := event(tx, parent.ID, userInputReplyEvent, string(encodedReceipt)); err != nil {
		return nil, err
	}
	if checkpoint.PromptID != "" {
		checkpoint.PromptID = ""
		if err := saveAssistantCheckpoint(tx, parent.ID, checkpoint, resume); err != nil {
			return nil, err
		}
	}
	return &receipt, nil
}

func migrateAssistantCheckpointTx(tx *sql.Tx, fromID, toID string, forceResume bool) error {
	checkpoint, resume, err := loadAssistantCheckpoint(tx, fromID)
	if err != nil {
		return err
	}
	if !checkpoint.JournalStarted && len(checkpoint.Receipts) == 0 && len(checkpoint.Actions) == 0 && checkpoint.ApprovalHash == "" && !checkpoint.AwaitBrowser && checkpoint.PromptID == "" {
		return nil
	}
	checkpoint.AwaitBrowser = false
	checkpoint.PromptID = ""
	if forceResume {
		resume = true
	}
	return saveAssistantCheckpoint(tx, toID, checkpoint, resume)
}

// SubmitRecordedInterjection records a follow-up turn for an internal active
// task (such as a routine or delegation) without disturbing the parent task ID
// or launching a separate reply model.
func (s *Store) SubmitRecordedInterjection(bot, key, text string, parent Task, resumeWaiting bool, statusMessage string, quotes ...*MessageQuote) (Task, Task, bool, error) {
	if strings.HasPrefix(key, "internal:") {
		return Task{}, Task{}, false, ErrConflict
	}
	quote, err := optionalMessageQuote(quotes)
	if err != nil {
		return Task{}, Task{}, false, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, Task{}, false, err
	}
	defer tx.Rollback()
	if existing, found, err := s.findExistingChatTurnTx(tx, bot, key, text, nil, nil, quote); err != nil || found {
		return existing, Task{}, false, err
	}
	parentTask, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE id=? AND bot_id=? AND kind='chat'`, parent.ID, bot))
	if err != nil {
		return Task{}, Task{}, false, err
	}
	if parentTask.State != "manual" && parentTask.State != "waiting_user" && parentTask.State != "running" {
		return Task{}, Task{}, false, ErrConflict
	}
	if resumeWaiting && (parentTask.State != "waiting_user" || parentTask.Version != parent.Version) {
		return Task{}, Task{}, false, ErrConflict
	}
	var supersededReceipt *UserInputReceipt
	if resumeWaiting {
		supersededReceipt, err = supersedePendingInputTx(tx, parentTask)
		if err != nil {
			return Task{}, Task{}, false, err
		}
	}
	t, err := s.submitTx(tx, key, newChatTask(bot, text, ""))
	if err != nil {
		return Task{}, Task{}, false, err
	}
	if err = saveMessageQuoteTx(tx, t.ID, quote); err != nil {
		return Task{}, Task{}, false, err
	}
	if _, err = tx.Exec(`INSERT INTO chat_interjections(task_id,parent_task_id) VALUES(?,?)`, t.ID, parent.ID); err != nil {
		return Task{}, Task{}, false, err
	}
	t, err = transition(tx, t, "succeeded", statusMessage)
	if err != nil {
		return Task{}, Task{}, false, err
	}
	if resumeWaiting {
		parentTask, err = transition(tx, parentTask, "running", "已收到补充消息，正在重新观察页面并继续")
		if err != nil {
			return Task{}, Task{}, false, err
		}
		if supersededReceipt != nil {
			parentTask.PendingInput = nil
			parentTask.InputReceipt = supersededReceipt
		}
	}
	if err := s.commitEvents(tx); err != nil {
		return Task{}, Task{}, false, err
	}
	return t, parentTask, true, nil
}

// SubmitActiveSteer atomically settles the active user chat turn and promotes
// the new follow-up message to become the active running turn for the same run.
func (s *Store) SubmitActiveSteer(bot, key, text string, active Task, rootID string, quotes ...*MessageQuote) (Task, Task, bool, error) {
	return s.SubmitActiveSteerWithMedia(bot, "", key, text, active, rootID, nil, nil, quotes...)
}

// SubmitActiveSteerWithMedia settles the active turn and promotes a new direct
// follow-up message (with optional images and files) to the running turn.
func (s *Store) SubmitActiveSteerWithMedia(bot, owner, key, text string, active Task, rootID string, imageIDs, fileIDs []string, quotes ...*MessageQuote) (Task, Task, bool, error) {
	if strings.HasPrefix(key, "internal:") {
		return Task{}, Task{}, false, ErrConflict
	}
	quote, err := optionalMessageQuote(quotes)
	if err != nil {
		return Task{}, Task{}, false, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, Task{}, false, err
	}
	defer tx.Rollback()
	if existing, found, err := s.findExistingChatTurnTx(tx, bot, key, text, imageIDs, fileIDs, quote); err != nil || found {
		return existing, Task{}, false, err
	}
	parentTask, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE id=? AND bot_id=? AND kind='chat'`, active.ID, bot))
	if err != nil {
		return Task{}, Task{}, false, err
	}
	if parentTask.Version != active.Version || parentTask.State != active.State || (parentTask.State != "running" && parentTask.State != "waiting_user") {
		return Task{}, Task{}, false, ErrConflict
	}
	var supersededReceipt *UserInputReceipt
	if parentTask.State == "waiting_user" {
		supersededReceipt, err = supersedePendingInputTx(tx, parentTask)
		if err != nil {
			return Task{}, Task{}, false, err
		}
	}
	resolvedRoot, err := resolveSteerRootTx(tx, parentTask.ID, bot, rootID)
	if err != nil {
		return Task{}, Task{}, false, err
	}
	t, err := s.submitTx(tx, key, newChatTask(bot, text, ""))
	if err != nil {
		return Task{}, Task{}, false, err
	}
	imgBytes, err := s.bindImagesToTaskTx(tx, owner, t.ID, imageIDs)
	if err != nil {
		return Task{}, Task{}, false, err
	}
	fileBytes, err := s.bindFilesToTaskTx(tx, owner, t.ID, fileIDs)
	if err != nil {
		return Task{}, Task{}, false, err
	}
	if imgBytes+fileBytes > s.limits.ChatMessageMaxTotalBytes {
		return Task{}, Task{}, false, ErrTooLarge
	}
	if err = saveMessageQuoteTx(tx, t.ID, quote); err != nil {
		return Task{}, Task{}, false, err
	}
	if _, err = tx.Exec(`INSERT INTO chat_interjections(task_id,parent_task_id) VALUES(?,?)`, t.ID, resolvedRoot); err != nil {
		return Task{}, Task{}, false, err
	}
	t.RunID = parentTask.RunID
	runMsg := "正在根据补充要求继续"
	if parentTask.State == "waiting_user" {
		runMsg = "已收到补充消息，正在重新观察页面并继续"
	}
	t, err = transition(tx, t, "running", runMsg)
	if err != nil {
		return Task{}, Task{}, false, err
	}
	if err = migrateAssistantCheckpointTx(tx, parentTask.ID, t.ID, false); err != nil {
		return Task{}, Task{}, false, err
	}
	parentTask, err = transition(tx, parentTask, "succeeded", "已根据后续消息继续")
	if err != nil {
		return Task{}, Task{}, false, err
	}
	if err = reorderQueuedChatTurnsAfterTx(tx, bot, t.ID); err != nil {
		return Task{}, Task{}, false, err
	}
	if supersededReceipt != nil {
		parentTask.PendingInput = nil
		parentTask.InputReceipt = supersededReceipt
	}
	if err := s.commitEvents(tx); err != nil {
		return Task{}, Task{}, false, err
	}
	return t, parentTask, true, nil
}

// PromoteQueuedToActiveSteer promotes an already queued standalone chat task onto
// the active running or non-approval waiting run immediately.
func (s *Store) PromoteQueuedToActiveSteer(bot, taskID string, active Task, rootID string) (Task, Task, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, Task{}, err
	}
	defer tx.Rollback()
	t, err := loadQueuedChatTaskTx(tx, bot, taskID)
	if err != nil {
		return Task{}, Task{}, err
	}
	if t.Kind != KindChat {
		return Task{}, Task{}, ErrConflict
	}
	parentTask, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE id=? AND bot_id=? AND kind='chat'`, active.ID, bot))
	if err != nil {
		return Task{}, Task{}, err
	}
	if parentTask.Version != active.Version || parentTask.State != active.State || (parentTask.State != "running" && parentTask.State != "waiting_user") {
		return Task{}, Task{}, ErrConflict
	}
	var supersededReceipt *UserInputReceipt
	if parentTask.State == "waiting_user" {
		supersededReceipt, err = supersedePendingInputTx(tx, parentTask)
		if err != nil {
			return Task{}, Task{}, err
		}
	}
	resolvedRoot, err := resolveSteerRootTx(tx, parentTask.ID, bot, rootID)
	if err != nil {
		return Task{}, Task{}, err
	}
	if _, err = tx.Exec(`INSERT OR IGNORE INTO chat_interjections(task_id,parent_task_id) VALUES(?,?)`, t.ID, resolvedRoot); err != nil {
		return Task{}, Task{}, err
	}
	t.RunID = parentTask.RunID
	runMsg := "正在根据补充要求继续"
	if parentTask.State == "waiting_user" {
		runMsg = "已收到补充消息，正在重新观察页面并继续"
	}
	t, err = transition(tx, t, "running", runMsg)
	if err != nil {
		return Task{}, Task{}, err
	}
	if err = migrateAssistantCheckpointTx(tx, parentTask.ID, t.ID, false); err != nil {
		return Task{}, Task{}, err
	}
	parentTask, err = transition(tx, parentTask, "succeeded", "已根据后续消息继续")
	if err != nil {
		return Task{}, Task{}, err
	}
	if err = reorderQueuedChatTurnsAfterTx(tx, bot, t.ID); err != nil {
		return Task{}, Task{}, err
	}
	if supersededReceipt != nil {
		parentTask.PendingInput = nil
		parentTask.InputReceipt = supersededReceipt
	}
	if err := s.commitEvents(tx); err != nil {
		return Task{}, Task{}, err
	}
	return t, parentTask, nil
}

// SubmitPersistedWaitingSteer resumes a bot whose chat task remained paused in
// waiting_user on a non-approval input card across a service restart.
func (s *Store) SubmitPersistedWaitingSteer(bot, key, text string, quotes ...*MessageQuote) (submitted Task, resumedID, supersededTitle string, handled, created bool, err error) {
	return s.SubmitPersistedWaitingSteerWithMedia(bot, "", key, text, nil, nil, quotes...)
}

// SubmitPersistedWaitingSteerWithMedia resumes a persisted waiting_user task
// with optional attached images and files.
func (s *Store) SubmitPersistedWaitingSteerWithMedia(bot, owner, key, text string, imageIDs, fileIDs []string, quotes ...*MessageQuote) (submitted Task, resumedID, supersededTitle string, handled, created bool, err error) {
	if strings.HasPrefix(key, "internal:") {
		return Task{}, "", "", false, false, ErrConflict
	}
	quote, err := optionalMessageQuote(quotes)
	if err != nil {
		return Task{}, "", "", false, false, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, "", "", false, false, err
	}
	defer tx.Rollback()
	if existing, found, err := s.findExistingChatTurnTx(tx, bot, key, text, imageIDs, fileIDs, quote); err != nil || found {
		return existing, "", "", found, false, err
	}
	parentTask, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks
		WHERE bot_id=? AND state='waiting_user' AND kind='chat'
		AND (client_request_id NOT LIKE 'internal:%' OR client_request_id LIKE 'internal:routine:%' OR client_request_id LIKE 'internal:delegate:%')
		ORDER BY updated_at DESC, rowid DESC LIMIT 1`, bot))
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, "", "", false, false, nil
	}
	if err != nil {
		return Task{}, "", "", false, false, err
	}
	if parentTask.PendingInput == nil || parentTask.PendingInput.Confirmation {
		return Task{}, "", "", false, false, nil
	}
	supersededReceipt, err := supersedePendingInputTx(tx, parentTask)
	if errors.Is(err, ErrConflict) {
		return Task{}, "", "", false, false, nil
	}
	if err != nil {
		return Task{}, "", "", false, false, err
	}
	if supersededReceipt != nil {
		supersededTitle = supersededReceipt.Title
	}
	var internal bool
	if err := tx.QueryRow(`SELECT client_request_id LIKE 'internal:%' FROM tasks WHERE id=?`, parentTask.ID).Scan(&internal); err != nil {
		return Task{}, "", "", false, false, err
	}
	if internal && len(imageIDs) == 0 && len(fileIDs) == 0 {
		t, err := s.submitTx(tx, key, newChatTask(bot, text, ""))
		if err != nil {
			return Task{}, "", "", false, false, err
		}
		if err = saveMessageQuoteTx(tx, t.ID, quote); err != nil {
			return Task{}, "", "", false, false, err
		}
		if _, err = tx.Exec(`INSERT INTO chat_interjections(task_id,parent_task_id) VALUES(?,?)`, t.ID, parentTask.ID); err != nil {
			return Task{}, "", "", false, false, err
		}
		t, err = transition(tx, t, "succeeded", "已补充到当前执行的任务")
		if err != nil {
			return Task{}, "", "", false, false, err
		}
		checkpoint, _, err := loadAssistantCheckpoint(tx, parentTask.ID)
		if err != nil {
			return Task{}, "", "", false, false, err
		}
		checkpoint.PromptID = ""
		if err := saveAssistantCheckpoint(tx, parentTask.ID, checkpoint, true); err != nil {
			return Task{}, "", "", false, false, err
		}
		parentTask.RunID = ""
		if _, err := transition(tx, parentTask, "queued", "已收到补充消息，排队继续"); err != nil {
			return Task{}, "", "", false, false, err
		}
		if err := s.commitTaskAndEvents(tx); err != nil {
			return Task{}, "", "", false, false, err
		}
		return t, parentTask.ID, supersededTitle, true, true, nil
	}
	if internal {
		if _, err := transition(tx, parentTask, "cancelled", "已由新消息直接打断"); err != nil {
			return Task{}, "", "", false, false, err
		}
	}
	t, err := s.submitTx(tx, key, newChatTask(bot, text, ""))
	if err != nil {
		return Task{}, "", "", false, false, err
	}
	imgBytes, err := s.bindImagesToTaskTx(tx, owner, t.ID, imageIDs)
	if err != nil {
		return Task{}, "", "", false, false, err
	}
	fileBytes, err := s.bindFilesToTaskTx(tx, owner, t.ID, fileIDs)
	if err != nil {
		return Task{}, "", "", false, false, err
	}
	if imgBytes+fileBytes > s.limits.ChatMessageMaxTotalBytes {
		return Task{}, "", "", false, false, ErrTooLarge
	}
	if err = saveMessageQuoteTx(tx, t.ID, quote); err != nil {
		return Task{}, "", "", false, false, err
	}
	if !internal {
		if err := migrateAssistantCheckpointTx(tx, parentTask.ID, t.ID, true); err != nil {
			return Task{}, "", "", false, false, err
		}
		if _, err := transition(tx, parentTask, "succeeded", "已根据后续消息继续"); err != nil {
			return Task{}, "", "", false, false, err
		}
	}
	if err := s.commitTaskAndEvents(tx); err != nil {
		return Task{}, "", "", false, false, err
	}
	return t, t.ID, supersededTitle, true, true, nil
}

// CancelPersistedWaitingTasks cancels any persisted non-running paused tasks
// (e.g. confirmation cards after restart) for bot so a direct message can run.
func (s *Store) CancelPersistedWaitingTasks(bot, message string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT `+columns+` FROM tasks WHERE bot_id=? AND state IN ('waiting_user','manual','pausing')`, bot)
	if err != nil {
		return err
	}
	var list []Task
	for rows.Next() {
		t, err := scan(rows)
		if err != nil {
			rows.Close()
			return err
		}
		list = append(list, t)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, t := range list {
		if _, err := transition(tx, t, "cancelled", message); err != nil {
			return err
		}
		if err := cancelPendingSteersTx(tx, bot, t.ID, "cancelled", message); err != nil {
			return err
		}
	}
	return s.commitTaskAndEvents(tx)
}

// SubmitQueuedSteer records a follow-up message while human control holds the
// browser. It stays queued until handback promotes it onto the active run.
func (s *Store) SubmitQueuedSteer(bot, key, text string, active Task, rootID string, quotes ...*MessageQuote) (Task, bool, error) {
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
	if existing, found, err := s.findExistingChatTurnTx(tx, bot, key, text, nil, nil, quote); err != nil || found {
		return existing, false, err
	}
	parentTask, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE id=? AND bot_id=? AND kind='chat'`, active.ID, bot))
	if err != nil {
		return Task{}, false, err
	}
	if parentTask.Version != active.Version || (parentTask.State != "manual" && parentTask.State != "waiting_user" && parentTask.State != "pausing") {
		return Task{}, false, ErrConflict
	}
	resolvedRoot, err := resolveSteerRootTx(tx, parentTask.ID, bot, rootID)
	if err != nil {
		return Task{}, false, err
	}
	t, err := s.submitTx(tx, key, newChatTask(bot, text, ""))
	if err != nil {
		return Task{}, false, err
	}
	if err = saveMessageQuoteTx(tx, t.ID, quote); err != nil {
		return Task{}, false, err
	}
	const waitMsg = "等待交还控制权后继续"
	if _, err = tx.Exec(`UPDATE tasks SET message=? WHERE id=?`, waitMsg, t.ID); err != nil {
		return Task{}, false, err
	}
	if _, err = tx.Exec(`UPDATE task_events SET message=? WHERE task_id=? AND type='queued'`, waitMsg, t.ID); err != nil {
		return Task{}, false, err
	}
	t.Message = waitMsg
	if _, err = tx.Exec(`INSERT INTO chat_interjections(task_id,parent_task_id) VALUES(?,?)`, t.ID, resolvedRoot); err != nil {
		return Task{}, false, err
	}
	if err := s.commitEvents(tx); err != nil {
		return Task{}, false, err
	}
	return t, true, nil
}

// PromotePendingSteers promotes the newest queued steer turn linked to rootID
// into the running task slot after manual control returns to the Bot.
func (s *Store) PromotePendingSteers(active Task, rootID string) (Task, bool, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Task{}, false, err
	}
	defer tx.Rollback()
	resolvedRoot, err := resolveSteerRootTx(tx, active.ID, active.BotID, rootID)
	if err != nil {
		return Task{}, false, err
	}
	queued, err := queuedSteersTx(tx, active.BotID, resolvedRoot)
	if err != nil || len(queued) == 0 {
		return Task{}, false, err
	}
	parentTask, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE id=? AND bot_id=? AND kind='chat'`, active.ID, active.BotID))
	if err != nil {
		return Task{}, false, err
	}
	if parentTask.Version != active.Version || parentTask.State != "running" {
		return Task{}, false, ErrConflict
	}
	for _, older := range queued[:len(queued)-1] {
		if _, err := transition(tx, older, "succeeded", "已合并到后续消息继续处理"); err != nil {
			return Task{}, false, err
		}
	}
	latest := queued[len(queued)-1]
	latest.RunID = parentTask.RunID
	latest, err = transition(tx, latest, "running", "已交还控制权，正在处理补充要求")
	if err != nil {
		return Task{}, false, err
	}
	if err = migrateAssistantCheckpointTx(tx, parentTask.ID, latest.ID, false); err != nil {
		return Task{}, false, err
	}
	if _, err := transition(tx, parentTask, "succeeded", "已根据后续消息继续"); err != nil {
		return Task{}, false, err
	}
	if err = reorderQueuedChatTurnsAfterTx(tx, active.BotID, latest.ID); err != nil {
		return Task{}, false, err
	}
	if err := s.commitEvents(tx); err != nil {
		return Task{}, false, err
	}
	return latest, true, nil
}

// CancelPendingSteers transitions any still-queued steer turns linked to rootID
// when the active run stops or loses its browser session.
func (s *Store) CancelPendingSteers(bot, rootID, state, message string) error {
	if rootID == "" || (state != "cancelled" && state != "interrupted") {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := cancelPendingSteersTx(tx, bot, rootID, state, message); err != nil {
		return err
	}
	return s.commitTaskAndEvents(tx)
}

func cancelPendingSteersTx(tx *sql.Tx, bot, taskOrRootID, state, message string) error {
	resolvedRoot, err := resolveSteerRootTx(tx, taskOrRootID, bot, "")
	if err != nil {
		if errors.Is(err, ErrConflict) || errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	}
	queued, err := queuedSteersTx(tx, bot, resolvedRoot)
	if err != nil {
		return err
	}
	for _, q := range queued {
		if _, err := transition(tx, q, state, message); err != nil {
			return err
		}
	}
	return nil
}

// SubmitIdleInterjection answers without starting a second browser session.
func (s *Store) SubmitIdleInterjection(bot, key, text string, quotes ...*MessageQuote) (Task, bool, error) {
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
	existing, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE client_request_id=?`, key))
	if err == nil {
		existingQuote, qErr := taskMessageQuoteTx(tx, existing.ID)
		if qErr != nil {
			return Task{}, false, qErr
		}
		if existing.BotID != bot || existing.Goal != text || existing.Kind != KindChat || !messageQuotesEqual(existingQuote, quote) {
			return Task{}, false, ErrConflict
		}
		return existing, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Task{}, false, err
	}
	t, err := s.submitTx(tx, key, newChatTask(bot, text, ""))
	if err != nil {
		return Task{}, false, err
	}
	if err = saveMessageQuoteTx(tx, t.ID, quote); err != nil {
		return Task{}, false, err
	}
	t.RunID = ID()
	t, err = transition(tx, t, "running", "正在回应插话；浏览器由人工控制")
	if err != nil {
		return Task{}, false, err
	}
	return t, true, s.commitEvents(tx)
}
