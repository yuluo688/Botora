package store

import (
	"database/sql"
	"errors"
	"slices"
	"strings"
	"unicode/utf8"
)

type GroupMessage struct {
	ID           int64               `json:"id"`
	GroupID      string              `json:"group_id"`
	SenderType   string              `json:"sender_type"`
	SenderBotID  string              `json:"sender_bot_id,omitempty"`
	TaskID       string              `json:"task_id,omitempty"`
	GroupRunID   string              `json:"group_run_id,omitempty"`
	Round        int                 `json:"round,omitempty"`
	Body         string              `json:"body"`
	Quote        *MessageQuote       `json:"quote,omitempty"`
	State        string              `json:"state"`
	StatusText   string              `json:"status_text,omitempty"`
	Progress     string              `json:"progress,omitempty"`
	Notice       string              `json:"notice,omitempty"`
	Notices      []string            `json:"notices,omitempty"`
	Steps        []Event             `json:"steps,omitempty"`
	InputImages  []ChatImageInfo     `json:"input_images,omitempty"`
	InputFiles   []ChatInputFileInfo `json:"input_files,omitempty"`
	Screenshot   *ScreenshotInfo     `json:"screenshot,omitempty"`
	Attachment   *AttachmentInfo     `json:"attachment,omitempty"`
	Attachments  []AttachmentInfo    `json:"attachments,omitempty"`
	Browse       string              `json:"browse_artifact_url,omitempty"`
	Evidence     string              `json:"browse_evidence,omitempty"`
	Exchanges    []BotExchange       `json:"exchanges,omitempty"`
	PendingInput *UserInputPrompt    `json:"pending_input,omitempty"`
	InputReceipt *UserInputReceipt   `json:"input_receipt,omitempty"`
	CreatedAt    string              `json:"created_at"`
	Deleted      bool                `json:"deleted,omitempty"`
}

type GroupConversation struct {
	ID         string         `json:"id"`
	Group      ChatGroup      `json:"group"`
	Messages   []GroupMessage `json:"messages"`
	NextBefore int64          `json:"next_before,omitempty"`
}

func (s *Store) GroupConversation(groupID string, before int64) (GroupConversation, error) {
	g, err := s.Group(groupID)
	if err != nil || g.Archived {
		if err == nil {
			err = sql.ErrNoRows
		}
		return GroupConversation{}, err
	}
	const pageSize = 30
	msgs, err := s.queryGroupMessages(groupID, before, pageSize+1)
	if err != nil {
		return GroupConversation{}, err
	}
	var nextBefore int64
	if len(msgs) > pageSize {
		msgs = msgs[1:]
		nextBefore = msgs[0].ID
	}
	return GroupConversation{
		ID:         groupID,
		Group:      g,
		Messages:   msgs,
		NextBefore: nextBefore,
	}, nil
}

func (s *Store) queryGroupMessages(groupID string, before int64, limit int) ([]GroupMessage, error) {
	query := `SELECT m.id,m.group_id,m.sender_type,COALESCE(m.sender_bot_id,''),COALESCE(m.task_id,''),COALESCE(m.group_run_id,''),m.round,m.body,m.state,m.status_text,m.created_at,
		COALESCE(b.observed_url,''),COALESCE(b.evidence,''),
		COALESCE(p.source_url,''),COALESCE(p.width,0),COALESCE(p.height,0),
		EXISTS(SELECT 1 FROM task_events WHERE task_id=m.task_id AND type='workspace_screenshot'),
		EXISTS(SELECT 1 FROM task_events WHERE task_id=m.task_id AND type='host_screenshot'),
		COALESCE(f.name,''),COALESCE(f.size_bytes,0),
		COALESCE((SELECT json_group_array(json_object('name',name,'size',size)) FROM (SELECT name,size_bytes AS size FROM chat_attachments WHERE task_id=m.task_id AND position>0 ORDER BY position)),'[]'),
		CASE WHEN m.state IN ('running','waiting_user','manual','pausing') AND m.task_id IS NOT NULL THEN COALESCE((SELECT message FROM task_events WHERE task_id=m.task_id ORDER BY id DESC LIMIT 1),'') ELSE '' END,
		CASE WHEN m.task_id IS NOT NULL THEN COALESCE((SELECT message FROM task_events WHERE task_id=m.task_id AND type='assistant_notice' ORDER BY id DESC LIMIT 1),'') ELSE '' END
	FROM group_messages m
	LEFT JOIN browse_artifacts b ON b.task_id=m.task_id
	LEFT JOIN public_screenshots p ON p.task_id=m.task_id
	LEFT JOIN chat_attachments f ON f.task_id=m.task_id AND f.position=0
	WHERE m.group_id=? AND m.deleted=0`
	args := []any{groupID}
	if before > 0 {
		query += ` AND m.id<?`
		args = append(args, before)
	}
	query += ` ORDER BY m.id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.readDB().Query(query, args...)
	if err != nil {
		return nil, err
	}
	var out []GroupMessage
	for rows.Next() {
		var m GroupMessage
		var shot ScreenshotInfo
		var attachment AttachmentInfo
		var extraJSON string
		if err := rows.Scan(&m.ID, &m.GroupID, &m.SenderType, &m.SenderBotID, &m.TaskID, &m.GroupRunID, &m.Round, &m.Body, &m.State, &m.StatusText, &m.CreatedAt,
			&m.Browse, &m.Evidence,
			&shot.URL, &shot.Width, &shot.Height, &shot.Workspace, &shot.Host,
			&attachment.Name, &attachment.Size, &extraJSON,
			&m.Progress, &m.Notice); err != nil {
			rows.Close()
			return nil, err
		}
		if shot.URL != "" {
			m.Screenshot = &shot
		}
		if err := applyAttachmentInfo(&m.Attachment, &m.Attachments, attachment, extraJSON); err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, m)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	slices.Reverse(out)

	msgIDs := make([]int64, len(out))
	userMsgIDs := make([]int64, 0, len(out))
	taskIDs := make([]string, 0, len(out))
	for i := range out {
		msgIDs[i] = out[i].ID
		if out[i].SenderType == "user" {
			userMsgIDs = append(userMsgIDs, out[i].ID)
		}
		if out[i].TaskID != "" {
			taskIDs = append(taskIDs, out[i].TaskID)
		}
	}
	images, err := s.groupMessageImageInfosBatch(msgIDs)
	if err != nil {
		return nil, err
	}
	files, err := s.groupMessageFileInfosBatch(msgIDs)
	if err != nil {
		return nil, err
	}
	quotes, err := s.groupMessageQuotesBatch(userMsgIDs)
	if err != nil {
		return nil, err
	}
	notices, steps, exchanges, err := s.hydrateTaskChatDetails(taskIDs)
	if err != nil {
		return nil, err
	}
	prompts, receipts, err := s.latestTaskInputEventsBatch(taskIDs)
	if err != nil {
		return nil, err
	}
	for i := range out {
		out[i].InputImages = images[out[i].ID]
		out[i].InputFiles = files[out[i].ID]
		if out[i].SenderType == "user" {
			out[i].Quote = quotes[out[i].ID]
			if out[i].Quote == nil && out[i].State == "queued" {
				if meta, mErr := loadGroupQueueMeta(s.readDB(), out[i].ID); mErr == nil {
					out[i].Quote = meta.Quote
				}
			}
		}
		if tid := out[i].TaskID; tid != "" {
			out[i].Notices = notices[tid]
			out[i].Steps = steps[tid]
			if out[i].State == "waiting_user" {
				out[i].PendingInput = prompts[tid]
			}
			out[i].InputReceipt = receipts[tid]
			out[i].Exchanges = exchanges[tid]
		}
	}
	return out, nil
}

func parseMentionsFromText(body string, members []Bot) []string {
	var out []string
	// Restrict word-boundary checks to ASCII identifier chars so email-like
	// tokens (name@bot) and partial ASCII handles (@bot1) stay excluded while
	// natural Chinese phrasing (e.g. 请@研究助手帮我) still matches.
	isASCIIWord := func(r rune) bool {
		return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_'
	}
	body = strings.ToLower(body)
	for start := 0; start < len(body); {
		at := strings.IndexByte(body[start:], '@')
		if at < 0 {
			break
		}
		at += start
		start = at + 1
		prev, _ := utf8.DecodeLastRuneInString(body[:at])
		if at > 0 && isASCIIWord(prev) {
			continue
		}
		var best Bot
		bestLen := 0
		for _, member := range members {
			name := strings.ToLower(member.Name)
			if len(name) <= bestLen || !strings.HasPrefix(body[start:], name) {
				continue
			}
			next, _ := utf8.DecodeRuneInString(body[start+len(name):])
			if !isASCIIWord(next) {
				best, bestLen = member, len(name)
			}
		}
		if bestLen != 0 {
			start += bestLen
			if !slices.Contains(out, best.ID) {
				out = append(out, best.ID)
			}
		}
	}
	return out
}

func mergeTargets(explicit []string, text string, members []Bot) []string {
	memberSet := make(map[string]bool, len(members))
	for _, m := range members {
		memberSet[m.ID] = true
	}
	var targets []string
	for _, id := range explicit {
		if memberSet[id] && !slices.Contains(targets, id) {
			targets = append(targets, id)
		}
	}
	if len(targets) == 0 {
		return parseMentionsFromText(text, members)
	}
	return targets
}

func (s *Store) SubmitGroupMessage(groupID, owner, key, body string, mentions []string, imageIDs []string, modelEnabled bool) (GroupRun, GroupMessage, []string, error) {
	return s.SubmitGroupMessageWithMedia(groupID, owner, key, body, mentions, imageIDs, nil, modelEnabled)
}

func (s *Store) SubmitGroupMessageWithMedia(groupID, owner, key, body string, mentions []string, imageIDs, fileIDs []string, modelEnabled bool, quotes ...*MessageQuote) (GroupRun, GroupMessage, []string, error) {
	run, msg, active, _, err := s.submitGroupMessage(groupID, owner, key, body, mentions, imageIDs, fileIDs, modelEnabled, false, quotes...)
	return run, msg, active, err
}

// QueueGroupMessageWithMedia appends a user message to the group's queue when a
// discussion (or prior queued message) is already active, or starts it right away if idle.
func (s *Store) QueueGroupMessageWithMedia(groupID, owner, key, body string, mentions []string, imageIDs, fileIDs []string, modelEnabled bool, quotes ...*MessageQuote) (GroupRun, GroupMessage, []string, bool, error) {
	return s.submitGroupMessage(groupID, owner, key, body, mentions, imageIDs, fileIDs, modelEnabled, true, quotes...)
}

func (s *Store) submitGroupMessage(groupID, owner, key, body string, mentions []string, imageIDs, fileIDs []string, modelEnabled, queueWhenBusy bool, quotes ...*MessageQuote) (GroupRun, GroupMessage, []string, bool, error) {
	if !modelEnabled {
		return GroupRun{}, GroupMessage{}, nil, false, ErrChatUnavailable
	}
	if !ValidGroupID(groupID) {
		return GroupRun{}, GroupMessage{}, nil, false, sql.ErrNoRows
	}
	if strings.HasPrefix(key, "internal:") {
		return GroupRun{}, GroupMessage{}, nil, false, ErrConflict
	}
	quote, err := optionalMessageQuote(quotes)
	if err != nil {
		return GroupRun{}, GroupMessage{}, nil, false, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return GroupRun{}, GroupMessage{}, nil, false, err
	}
	defer tx.Rollback()

	var existingID int64
	var existingGroupID, existingBody, existingState, existingCreatedAt string
	err = tx.QueryRow(`SELECT id,group_id,body,state,created_at FROM group_messages WHERE client_request_id=?`, key).
		Scan(&existingID, &existingGroupID, &existingBody, &existingState, &existingCreatedAt)
	if err == nil {
		sameImages, imgErr := s.groupMessageImagesEqualTx(tx, existingID, imageIDs)
		if imgErr != nil {
			return GroupRun{}, GroupMessage{}, nil, false, imgErr
		}
		sameFiles, fileErr := s.groupMessageFilesEqualTx(tx, existingID, fileIDs)
		if fileErr != nil {
			return GroupRun{}, GroupMessage{}, nil, false, fileErr
		}
		existingQuote, qErr := groupMessageQuoteTx(tx, existingID)
		if qErr != nil {
			return GroupRun{}, GroupMessage{}, nil, false, qErr
		}
		if existingQuote == nil && existingState == "queued" {
			if meta, mErr := loadGroupQueueMeta(tx, existingID); mErr == nil {
				existingQuote = meta.Quote
			}
		}
		if existingGroupID != groupID || existingBody != body || !sameImages || !sameFiles || !messageQuotesEqual(existingQuote, quote) {
			return GroupRun{}, GroupMessage{}, nil, false, ErrConflict
		}
		var run GroupRun
		_ = tx.QueryRow(`SELECT id,group_id,trigger_message_id,state,current_round,max_rounds,created_at,updated_at FROM group_runs WHERE trigger_message_id=?`, existingID).
			Scan(&run.ID, &run.GroupID, &run.TriggerMessageID, &run.State, &run.CurrentRound, &run.MaxRounds, &run.CreatedAt, &run.UpdatedAt)
		return run, GroupMessage{ID: existingID, GroupID: groupID, SenderType: "user", Body: existingBody, Quote: existingQuote, State: existingState, CreatedAt: existingCreatedAt}, nil, existingState == "queued", nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return GroupRun{}, GroupMessage{}, nil, false, err
	}

	g, err := s.loadGroupTx(tx, groupID)
	if err != nil {
		return GroupRun{}, GroupMessage{}, nil, false, err
	}
	if g.Archived || len(g.Members) == 0 {
		return GroupRun{}, GroupMessage{}, nil, false, ErrConflict
	}

	if queueWhenBusy {
		var hasQueued bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM group_messages WHERE group_id=? AND sender_type='user' AND state='queued' AND deleted=0)`, groupID).Scan(&hasQueued); err != nil {
			return GroupRun{}, GroupMessage{}, nil, false, err
		}
		if g.ActiveRun != nil || hasQueued {
			ts := now()
			res, err := tx.Exec(`INSERT INTO group_messages(group_id,client_request_id,sender_type,body,state,status_text,created_at) VALUES(?,?,'user',?,'queued','排队等待中',?)`,
				groupID, key, body, ts)
			if err != nil {
				return GroupRun{}, GroupMessage{}, nil, false, err
			}
			userMsgID, err := res.LastInsertId()
			if err != nil {
				return GroupRun{}, GroupMessage{}, nil, false, err
			}
			imgBytes, err := s.bindImagesToGroupMessageTx(tx, owner, userMsgID, imageIDs)
			if err != nil {
				return GroupRun{}, GroupMessage{}, nil, false, err
			}
			fileBytes, err := s.bindFilesToGroupMessageTx(tx, owner, userMsgID, fileIDs)
			if err != nil {
				return GroupRun{}, GroupMessage{}, nil, false, err
			}
			if imgBytes+fileBytes > s.limits.ChatMessageMaxTotalBytes {
				return GroupRun{}, GroupMessage{}, nil, false, ErrTooLarge
			}
			if err := saveGroupQueueMetaTx(tx, userMsgID, mentions, quote); err != nil {
				return GroupRun{}, GroupMessage{}, nil, false, err
			}
			if err := emitGroupRunChangedTx(tx, groupID); err != nil {
				return GroupRun{}, GroupMessage{}, nil, false, err
			}
			if err := s.commitEvents(tx); err != nil {
				return GroupRun{}, GroupMessage{}, nil, false, err
			}
			var activeRun GroupRun
			if g.ActiveRun != nil {
				activeRun = *g.ActiveRun
			}
			return activeRun, GroupMessage{ID: userMsgID, GroupID: groupID, SenderType: "user", Body: body, Quote: quote, State: "queued", StatusText: "排队等待中", CreatedAt: ts}, nil, true, nil
		}
	}

	// Supersede any existing running group runs and cancel queued tasks from them.
	supersededActive, err := stopGroupRunsTx(tx, groupID)
	if err != nil {
		return GroupRun{}, GroupMessage{}, nil, false, err
	}

	ts := now()
	res, err := tx.Exec(`INSERT INTO group_messages(group_id,client_request_id,sender_type,body,state,status_text,created_at) VALUES(?,?,'user',?,'succeeded','',?)`,
		groupID, key, body, ts)
	if err != nil {
		return GroupRun{}, GroupMessage{}, nil, false, err
	}
	userMsgID, err := res.LastInsertId()
	if err != nil {
		return GroupRun{}, GroupMessage{}, nil, false, err
	}
	imgBytes, err := s.bindImagesToGroupMessageTx(tx, owner, userMsgID, imageIDs)
	if err != nil {
		return GroupRun{}, GroupMessage{}, nil, false, err
	}
	fileBytes, err := s.bindFilesToGroupMessageTx(tx, owner, userMsgID, fileIDs)
	if err != nil {
		return GroupRun{}, GroupMessage{}, nil, false, err
	}
	if imgBytes+fileBytes > s.limits.ChatMessageMaxTotalBytes {
		return GroupRun{}, GroupMessage{}, nil, false, ErrTooLarge
	}

	run, err := s.startGroupRunForMessageTx(tx, g, userMsgID, body, mentions, quote, ts)
	if err != nil {
		return GroupRun{}, GroupMessage{}, nil, false, err
	}
	if err := s.commitTaskAndEvents(tx); err != nil {
		return GroupRun{}, GroupMessage{}, nil, false, err
	}
	return run, GroupMessage{ID: userMsgID, GroupID: groupID, SenderType: "user", Body: body, Quote: quote, State: "succeeded", CreatedAt: ts}, supersededActive, false, nil
}

func (s *Store) DeleteGroupMessage(groupID string, msgID int64) error {
	if !ValidGroupID(groupID) {
		return sql.ErrNoRows
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var busy bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM group_runs WHERE group_id=? AND state='running')`, groupID).Scan(&busy); err != nil {
		return err
	}
	if busy {
		return ErrConflict
	}
	res, err := tx.Exec(`UPDATE group_messages SET deleted=1 WHERE id=? AND group_id=?`, msgID, groupID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return sql.ErrNoRows
	}
	return s.commitEvents(tx)
}
