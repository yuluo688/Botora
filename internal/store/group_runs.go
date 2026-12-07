package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

type GroupRun struct {
	ID               string `json:"id"`
	GroupID          string `json:"group_id"`
	TriggerMessageID int64  `json:"trigger_message_id"`
	State            string `json:"state"`
	CurrentRound     int    `json:"current_round"`
	MaxRounds        int    `json:"max_rounds"`
	BotReplyCount    int    `json:"bot_reply_count,omitempty"`
	CreatedAt        string `json:"created_at"`
	UpdatedAt        string `json:"updated_at"`
}

type GroupTaskInfo struct {
	Group   ChatGroup
	Run     GroupRun
	History []GroupMessage
	BotRole string
}

func (s *Store) startGroupRunForMessageTx(tx *sql.Tx, g ChatGroup, userMsgID int64, body string, mentions []string, quote *MessageQuote, ts string) (GroupRun, error) {
	targets := mergeTargets(mentions, body, g.Members)
	pinSingle := len(targets) == 1
	if len(targets) == 0 {
		for _, m := range g.Members {
			targets = append(targets, m.ID)
		}
	}

	nextBot := targets[0]
	rest := targets[1:]
	pendingJSON, _ := json.Marshal(rest)
	run := GroupRun{
		ID:               ID(),
		GroupID:          g.ID,
		TriggerMessageID: userMsgID,
		State:            "running",
		CurrentRound:     1,
		MaxRounds:        g.MaxRounds,
		CreatedAt:        ts,
		UpdatedAt:        ts,
	}
	if _, err := tx.Exec(`INSERT INTO group_runs(id,group_id,trigger_message_id,state,current_round,max_rounds,pin_single_bot,pending_bots,last_bot_id,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		run.ID, g.ID, userMsgID, run.State, run.CurrentRound, run.MaxRounds, pinSingle, string(pendingJSON), nextBot, ts, ts); err != nil {
		return GroupRun{}, err
	}

	promptGoal := body
	if strings.TrimSpace(promptGoal) == "" {
		promptGoal = "请结合群聊中的图片与讨论内容回复。"
	}
	firstTask, err := s.dispatchGroupBotTx(tx, g.ID, run.ID, 1, 1, nextBot, promptGoal)
	if err != nil {
		return GroupRun{}, err
	}
	if err := saveMessageQuoteTx(tx, firstTask.ID, quote); err != nil {
		return GroupRun{}, err
	}
	return run, nil
}

func emitGroupRunChangedTx(tx *sql.Tx, groupID string) error {
	var taskID string
	err := tx.QueryRow(`SELECT task_id FROM group_task_links WHERE group_id=? ORDER BY group_message_id DESC LIMIT 1`, groupID).Scan(&taskID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return event(tx, taskID, "group_run_changed", "")
}

func (s *Store) dispatchGroupBotTx(tx *sql.Tx, groupID, runID string, round, seq int, botID, goal string) (Task, error) {
	key := fmt.Sprintf("internal:group:%s:%d:%d:%s", runID, round, seq, botID)
	t, err := s.submitTaskCoreTx(tx, key, newChatTask(botID, goal, ""), false)
	if err != nil {
		return Task{}, err
	}
	res, err := tx.Exec(`INSERT INTO group_messages(group_id,sender_type,sender_bot_id,task_id,group_run_id,round,body,state,status_text,created_at) VALUES(?,?,?,?,?,?,?,'queued','等待轮次执行',?)`,
		groupID, "bot", botID, t.ID, runID, round, "", t.Created)
	if err != nil {
		return Task{}, err
	}
	msgID, err := res.LastInsertId()
	if err != nil {
		return Task{}, err
	}
	if _, err := tx.Exec(`INSERT INTO group_task_links(task_id,group_id,group_run_id,group_message_id) VALUES(?,?,?,?)`,
		t.ID, groupID, runID, msgID); err != nil {
		return Task{}, err
	}
	return t, nil
}

func stopGroupRunsTx(tx *sql.Tx, groupID string) ([]string, error) {
	ts := now()
	if _, err := tx.Exec(`UPDATE group_runs SET state='stopped',pending_bots='[]',updated_at=? WHERE group_id=? AND state='running'`, ts, groupID); err != nil {
		return nil, err
	}
	// Cancel queued tasks tied to stopped runs directly in DB.
	rows, err := tx.Query(`SELECT t.id,t.version FROM group_task_links l JOIN tasks t ON t.id=l.task_id WHERE l.group_id=? AND t.state IN ('queued','running','waiting_user','manual','pausing')`, groupID)
	if err != nil {
		return nil, err
	}
	var queued []string
	var activeIDs []string
	for rows.Next() {
		var id string
		var ver int
		if err := rows.Scan(&id, &ver); err != nil {
			rows.Close()
			return nil, err
		}
		queued = append(queued, id)
	}
	rows.Close()
	for _, id := range queued {
		t, err := scan(tx.QueryRow(`SELECT `+columns+` FROM tasks WHERE id=?`, id))
		if err != nil {
			continue
		}
		if t.State == "queued" {
			if _, err := transition(tx, t, "cancelled", "群聊讨论已停止"); err != nil {
				return nil, err
			}
		} else if t.State == "running" || t.State == "waiting_user" || t.State == "manual" || t.State == "pausing" {
			activeIDs = append(activeIDs, t.ID)
		}
	}
	return activeIDs, nil
}

func (s *Store) StopGroupRun(groupID string) ([]string, error) {
	if !ValidGroupID(groupID) {
		return nil, sql.ErrNoRows
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var exists int
	if err := tx.QueryRow(`SELECT 1 FROM chat_groups WHERE id=? AND archived=0`, groupID).Scan(&exists); err != nil {
		return nil, err
	}
	activeIDs, err := stopGroupRunsTx(tx, groupID)
	if err != nil {
		return nil, err
	}
	if err := s.commitTaskAndEvents(tx); err != nil {
		return nil, err
	}
	return activeIDs, nil
}

func (s *Store) ContinueGroupRun(groupID string, modelEnabled bool) (GroupRun, error) {
	if !modelEnabled {
		return GroupRun{}, ErrChatUnavailable
	}
	if !ValidGroupID(groupID) {
		return GroupRun{}, sql.ErrNoRows
	}
	tx, err := s.db.Begin()
	if err != nil {
		return GroupRun{}, err
	}
	defer tx.Rollback()

	g, err := s.loadGroupTx(tx, groupID)
	if err != nil || g.Archived || len(g.Members) == 0 {
		if err == nil {
			err = ErrConflict
		}
		return GroupRun{}, err
	}
	if g.ActiveRun != nil {
		return *g.ActiveRun, nil
	}

	var lastMsgID int64
	var lastBotID string
	err = tx.QueryRow(`SELECT id,COALESCE(sender_bot_id,'') FROM group_messages WHERE group_id=? AND deleted=0 ORDER BY id DESC LIMIT 1`, groupID).
		Scan(&lastMsgID, &lastBotID)
	if err != nil {
		return GroupRun{}, ErrConflict
	}

	order := make([]string, 0, len(g.Members))
	start := 0
	for i, m := range g.Members {
		if m.ID == lastBotID {
			start = (i + 1) % len(g.Members)
			break
		}
	}
	for i := 0; i < len(g.Members); i++ {
		order = append(order, g.Members[(start+i)%len(g.Members)].ID)
	}
	nextBot := order[0]
	pendingJSON, _ := json.Marshal(order[1:])
	ts := now()
	run := GroupRun{
		ID:               ID(),
		GroupID:          groupID,
		TriggerMessageID: lastMsgID,
		State:            "running",
		CurrentRound:     1,
		MaxRounds:        1,
		CreatedAt:        ts,
		UpdatedAt:        ts,
	}
	if _, err := tx.Exec(`INSERT INTO group_runs(id,group_id,trigger_message_id,state,current_round,max_rounds,pin_single_bot,pending_bots,last_bot_id,created_at,updated_at) VALUES(?,?,?,?,?,?,0,?,?,?,?)`,
		run.ID, groupID, lastMsgID, run.State, run.CurrentRound, run.MaxRounds, string(pendingJSON), nextBot, ts, ts); err != nil {
		return GroupRun{}, err
	}
	if _, err := s.dispatchGroupBotTx(tx, groupID, run.ID, 1, 1, nextBot, "请基于以上群聊讨论继续深入或补充你的观点。"); err != nil {
		return GroupRun{}, err
	}
	if err := s.commitTaskAndEvents(tx); err != nil {
		return GroupRun{}, err
	}
	return run, nil
}

func (s *Store) AdvanceGroupRun(taskID string, endRequested bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var groupID, runID string
	var msgID int64
	err = tx.QueryRow(`SELECT l.group_id,l.group_run_id,l.group_message_id FROM group_task_links l WHERE l.task_id=?
		AND NOT EXISTS (SELECT 1 FROM group_task_links newer WHERE newer.group_run_id=l.group_run_id AND newer.group_message_id>l.group_message_id)`, taskID).
		Scan(&groupID, &runID, &msgID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}

	var runState, pendingRaw, lastBot string
	var currentRound, maxRounds int
	var pinSingle bool
	err = tx.QueryRow(`SELECT state,current_round,max_rounds,pin_single_bot,pending_bots,last_bot_id FROM group_runs WHERE id=?`, runID).
		Scan(&runState, &currentRound, &maxRounds, &pinSingle, &pendingRaw, &lastBot)
	if err != nil || runState != "running" {
		return err
	}

	var taskState, senderBotID, replyBody string
	if err := tx.QueryRow(`SELECT t.state,m.sender_bot_id,m.body FROM tasks t JOIN group_messages m ON m.id=? WHERE t.id=?`, msgID, taskID).
		Scan(&taskState, &senderBotID, &replyBody); err != nil {
		return err
	}
	if taskState == "queued" || taskState == "running" || taskState == "waiting_user" || taskState == "manual" || taskState == "pausing" {
		return nil
	}

	ts := now()
	closeRun := func(state string) error {
		if _, err := tx.Exec(`UPDATE group_runs SET state=?,pending_bots='[]',updated_at=? WHERE id=?`, state, ts, runID); err != nil {
			return err
		}
		if state == "completed" {
			var nextQueuedID int64
			err := tx.QueryRow(`SELECT id FROM group_messages WHERE group_id=? AND sender_type='user' AND state='queued' AND deleted=0 ORDER BY id ASC LIMIT 1`, groupID).Scan(&nextQueuedID)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			if err == nil {
				gFresh, gErr := s.loadGroupTx(tx, groupID)
				if gErr == nil && !gFresh.Archived && len(gFresh.Members) > 0 {
					if _, _, pErr := s.promoteQueuedGroupMessageTx(tx, gFresh, nextQueuedID, ts); pErr != nil {
						return pErr
					}
					if err := event(tx, taskID, "group_run_changed", ""); err != nil {
						return err
					}
					return s.commitTaskAndEvents(tx)
				}
			}
		}
		if err := event(tx, taskID, "group_run_changed", ""); err != nil {
			return err
		}
		return s.commitEvents(tx)
	}
	if taskState == "cancelled" || taskState == "interrupted" {
		return closeRun("stopped")
	}

	g, err := s.loadGroupTx(tx, groupID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err != nil || g.Archived || len(g.Members) == 0 {
		return closeRun("completed")
	}

	var pending []string
	_ = json.Unmarshal([]byte(pendingRaw), &pending)

	// Filter pending to active members.
	activeSet := make(map[string]bool, len(g.Members))
	for _, m := range g.Members {
		activeSet[m.ID] = true
	}
	filteredPending := make([]string, 0, len(pending))
	for _, id := range pending {
		if activeSet[id] {
			filteredPending = append(filteredPending, id)
		}
	}
	pending = filteredPending

	if endRequested {
		return closeRun("completed")
	}
	var totalTurns int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM group_messages WHERE group_run_id=? AND sender_type='bot'`, runID).Scan(&totalTurns); err != nil {
		return err
	}

	// Detect explicit @Bot mentions in this bot's reply (excluding self) and
	// prioritize them to respond next in the group chat.
	if taskState == "succeeded" && strings.TrimSpace(replyBody) != "" && (maxRounds == 0 || totalTurns < maxRounds*len(g.Members)) {
		mentioned := parseMentionsFromText(replyBody, g.Members)
		wasEmpty := len(pending) == 0
		prioritized := make([]string, 0, len(mentioned))
		for _, target := range mentioned {
			if target != senderBotID && !slices.Contains(prioritized, target) {
				prioritized = append(prioritized, target)
			}
		}
		if len(prioritized) > 0 {
			rest := make([]string, 0, len(pending))
			for _, id := range pending {
				if !slices.Contains(prioritized, id) {
					rest = append(rest, id)
				}
			}
			pending = append(prioritized, rest...)
			if pinSingle {
				pinSingle = false
			}
			if wasEmpty && (maxRounds == 0 || currentRound < maxRounds) {
				currentRound++
			}
		}
	}

	var nextBot string
	if len(pending) > 0 {
		nextBot = pending[0]
		pending = pending[1:]
	} else if g.Mode == "discuss" && !pinSingle && (maxRounds == 0 || currentRound < maxRounds) && taskState == "succeeded" {
		currentRound++
		start := 0
		for i, m := range g.Members {
			if m.ID == senderBotID {
				start = (i + 1) % len(g.Members)
				break
			}
		}
		roundList := make([]string, 0, len(g.Members))
		for i := 0; i < len(g.Members); i++ {
			roundList = append(roundList, g.Members[(start+i)%len(g.Members)].ID)
		}
		nextBot = roundList[0]
		pending = roundList[1:]
	}

	if nextBot == "" {
		return closeRun("completed")
	}

	nextPendingJSON, _ := json.Marshal(pending)
	if _, err := tx.Exec(`UPDATE group_runs SET current_round=?,pin_single_bot=?,pending_bots=?,last_bot_id=?,updated_at=? WHERE id=?`,
		currentRound, pinSingle, string(nextPendingJSON), nextBot, ts, runID); err != nil {
		return err
	}
	goal := "请查看群聊中成员的最新消息并继续你的回复或协作。"
	if _, err := s.dispatchGroupBotTx(tx, groupID, runID, currentRound, totalTurns+1, nextBot, goal); err != nil {
		return err
	}
	return s.commitTaskAndEvents(tx)
}

func (s *Store) GroupRunFirstTask(runID string) (Task, error) {
	return scan(s.readDB().QueryRow(`SELECT `+columns+` FROM tasks WHERE id=(SELECT task_id FROM group_task_links WHERE group_run_id=? ORDER BY group_message_id ASC LIMIT 1)`, runID))
}

func (s *Store) IsGroupTask(taskID string) (bool, error) {
	var ok bool
	err := s.readDB().QueryRow(`SELECT EXISTS(SELECT 1 FROM group_task_links WHERE task_id=?)`, taskID).Scan(&ok)
	return ok, err
}

// GroupRunForTask reads run metadata even after the run has finished.
func (s *Store) GroupRunForTask(taskID string) (GroupRun, int64, error) {
	var run GroupRun
	var messageID int64
	err := s.readDB().QueryRow(`SELECT r.id,l.group_id,r.trigger_message_id,r.state,r.current_round,r.max_rounds,r.created_at,r.updated_at,l.group_message_id
		FROM group_task_links l JOIN group_runs r ON r.id=l.group_run_id WHERE l.task_id=?`, taskID).
		Scan(&run.ID, &run.GroupID, &run.TriggerMessageID, &run.State, &run.CurrentRound, &run.MaxRounds, &run.CreatedAt, &run.UpdatedAt, &messageID)
	return run, messageID, err
}

func (s *Store) GroupTaskContext(t Task, budget int) (GroupTaskInfo, error) {
	var info GroupTaskInfo
	run, msgID, err := s.GroupRunForTask(t.ID)
	if err != nil {
		return info, err
	}
	g, err := s.Group(run.GroupID)
	if err != nil {
		return info, err
	}
	info.Group, info.Run = g, run
	for _, m := range g.Members {
		if m.ID == t.BotID {
			info.BotRole = m.Role
			break
		}
	}
	if info.BotRole == "" {
		if b, err := s.Bot(t.BotID); err == nil {
			info.BotRole = b.Role
		}
	}
	queryLimit := max(60, len(g.Members)*2)
	all, err := s.queryGroupMessages(run.GroupID, msgID, queryLimit)
	if err != nil {
		return info, err
	}
	kept := make([]GroupMessage, 0, len(all))
	used := 0
	for i := len(all) - 1; i >= 0; i-- {
		m := all[i]
		if m.SenderType == "bot" && m.State != "succeeded" && m.Body == "" {
			continue
		}
		sz := len(m.Body) + len(m.Browse) + len(m.Evidence) + 128
		if m.Quote != nil {
			sz += len(m.Quote.Text) + len(m.Quote.SenderName) + 32
		}
		if used+sz > budget && len(kept) > 0 {
			break
		}
		used += sz
		kept = append(kept, m)
	}
	slices.Reverse(kept)
	info.History = kept
	return info, nil
}
