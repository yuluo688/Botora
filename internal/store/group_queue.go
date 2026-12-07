package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
)

type DequeuedGroupMessage struct {
	Text     string              `json:"text"`
	Mentions []string            `json:"mentions,omitempty"`
	Quote    *MessageQuote       `json:"quote,omitempty"`
	Images   []ChatImageInfo     `json:"images,omitempty"`
	Files    []ChatInputFileInfo `json:"files,omitempty"`
}

type groupQueueMeta struct {
	Mentions []string      `json:"mentions,omitempty"`
	Quote    *MessageQuote `json:"quote,omitempty"`
}

const groupQueueMetaPrefix = "group_queue_meta:"

func groupQueueMetaKey(msgID int64) string {
	return groupQueueMetaPrefix + strconv.FormatInt(msgID, 10)
}

func saveGroupQueueMetaTx(tx *sql.Tx, msgID int64, mentions []string, quote *MessageQuote) error {
	if len(mentions) == 0 && quote == nil {
		return nil
	}
	raw, err := json.Marshal(groupQueueMeta{Mentions: mentions, Quote: quote})
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT OR REPLACE INTO settings(key,value) VALUES(?,?)`, groupQueueMetaKey(msgID), string(raw))
	return err
}

func loadGroupQueueMeta(q interface{ QueryRow(string, ...any) *sql.Row }, msgID int64) (groupQueueMeta, error) {
	var raw string
	err := q.QueryRow(`SELECT value FROM settings WHERE key=?`, groupQueueMetaKey(msgID)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return groupQueueMeta{}, nil
	}
	if err != nil {
		return groupQueueMeta{}, err
	}
	var meta groupQueueMeta
	if err := json.Unmarshal([]byte(raw), &meta); err != nil {
		return groupQueueMeta{}, nil
	}
	if meta.Quote != nil {
		normalized, qErr := NormalizeMessageQuote(meta.Quote)
		if qErr != nil {
			meta.Quote = nil
		} else {
			meta.Quote = normalized
		}
	}
	return meta, nil
}

func deleteGroupQueueMetaTx(tx *sql.Tx, msgID int64) error {
	_, err := tx.Exec(`DELETE FROM settings WHERE key=?`, groupQueueMetaKey(msgID))
	return err
}

func reappendGroupMessageTx(tx *sql.Tx, msgID int64, newState, newStatus, newCreatedAt string) (int64, string, groupQueueMeta, error) {
	var groupID string
	var reqKey sql.NullString
	var body, createdAt string
	if err := tx.QueryRow(`SELECT group_id,client_request_id,body,created_at FROM group_messages WHERE id=?`, msgID).
		Scan(&groupID, &reqKey, &body, &createdAt); err != nil {
		return 0, "", groupQueueMeta{}, err
	}
	meta, err := loadGroupQueueMeta(tx, msgID)
	if err != nil {
		return 0, "", groupQueueMeta{}, err
	}
	if err := deleteGroupQueueMetaTx(tx, msgID); err != nil {
		return 0, "", groupQueueMeta{}, err
	}
	if newCreatedAt == "" {
		newCreatedAt = createdAt
	}
	if _, err := tx.Exec(`UPDATE group_messages SET client_request_id=NULL WHERE id=?`, msgID); err != nil {
		return 0, "", groupQueueMeta{}, err
	}
	res, err := tx.Exec(`INSERT INTO group_messages(group_id,client_request_id,sender_type,body,state,status_text,created_at) VALUES(?,?,'user',?,?,?,?)`,
		groupID, reqKey, body, newState, newStatus, newCreatedAt)
	if err != nil {
		return 0, "", groupQueueMeta{}, err
	}
	newID, err := res.LastInsertId()
	if err != nil {
		return 0, "", groupQueueMeta{}, err
	}
	if _, err := tx.Exec(`UPDATE group_message_images SET group_message_id=? WHERE group_message_id=?`, newID, msgID); err != nil {
		return 0, "", groupQueueMeta{}, err
	}
	if _, err := tx.Exec(`UPDATE group_message_files SET group_message_id=? WHERE group_message_id=?`, newID, msgID); err != nil {
		return 0, "", groupQueueMeta{}, err
	}
	if _, err := tx.Exec(`DELETE FROM group_messages WHERE id=?`, msgID); err != nil {
		return 0, "", groupQueueMeta{}, err
	}
	if newState == "queued" {
		if err := saveGroupQueueMetaTx(tx, newID, meta.Mentions, meta.Quote); err != nil {
			return 0, "", groupQueueMeta{}, err
		}
	}
	return newID, body, meta, nil
}

func reorderQueuedGroupMessagesAfterTx(tx *sql.Tx, groupID string, promotedID int64) error {
	rows, err := tx.Query(`SELECT id FROM group_messages
		WHERE group_id=? AND sender_type='user' AND state='queued' AND deleted=0 AND id < ?
		ORDER BY id ASC`, groupID, promotedID)
	if err != nil {
		return err
	}
	var oldIDs []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		oldIDs = append(oldIDs, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()
	for _, oldID := range oldIDs {
		if _, _, _, err := reappendGroupMessageTx(tx, oldID, "queued", "排队等待中", ""); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) promoteQueuedGroupMessageTx(tx *sql.Tx, g ChatGroup, msgID int64, ts string) (GroupRun, GroupMessage, error) {
	newID, body, meta, err := reappendGroupMessageTx(tx, msgID, "succeeded", "", ts)
	if err != nil {
		return GroupRun{}, GroupMessage{}, err
	}
	if err := reorderQueuedGroupMessagesAfterTx(tx, g.ID, newID); err != nil {
		return GroupRun{}, GroupMessage{}, err
	}
	run, err := s.startGroupRunForMessageTx(tx, g, newID, body, meta.Mentions, meta.Quote, ts)
	if err != nil {
		return GroupRun{}, GroupMessage{}, err
	}
	return run, GroupMessage{
		ID:         newID,
		GroupID:    g.ID,
		SenderType: "user",
		Body:       body,
		Quote:      meta.Quote,
		State:      "succeeded",
		CreatedAt:  ts,
	}, nil
}

func (s *Store) PromoteQueuedGroupMessage(groupID string, msgID int64) (GroupRun, GroupMessage, []string, error) {
	if !ValidGroupID(groupID) {
		return GroupRun{}, GroupMessage{}, nil, sql.ErrNoRows
	}
	tx, err := s.db.Begin()
	if err != nil {
		return GroupRun{}, GroupMessage{}, nil, err
	}
	defer tx.Rollback()

	g, err := s.loadGroupTx(tx, groupID)
	if err != nil {
		return GroupRun{}, GroupMessage{}, nil, err
	}
	if g.Archived || len(g.Members) == 0 {
		return GroupRun{}, GroupMessage{}, nil, ErrConflict
	}
	var state string
	err = tx.QueryRow(`SELECT state FROM group_messages WHERE id=? AND group_id=? AND sender_type='user' AND deleted=0`, msgID, groupID).Scan(&state)
	if err != nil {
		return GroupRun{}, GroupMessage{}, nil, err
	}
	if state != "queued" {
		return GroupRun{}, GroupMessage{}, nil, ErrConflict
	}

	supersededActive, err := stopGroupRunsTx(tx, groupID)
	if err != nil {
		return GroupRun{}, GroupMessage{}, nil, err
	}
	ts := now()
	run, msg, err := s.promoteQueuedGroupMessageTx(tx, g, msgID, ts)
	if err != nil {
		return GroupRun{}, GroupMessage{}, nil, err
	}
	if err := s.commitTaskAndEvents(tx); err != nil {
		return GroupRun{}, GroupMessage{}, nil, err
	}
	return run, msg, supersededActive, nil
}

func (s *Store) DequeueGroupMessage(groupID string, msgID int64, owner string) (DequeuedGroupMessage, error) {
	if !ValidGroupID(groupID) {
		return DequeuedGroupMessage{}, sql.ErrNoRows
	}
	tx, err := s.db.Begin()
	if err != nil {
		return DequeuedGroupMessage{}, err
	}
	defer tx.Rollback()

	var body, state string
	err = tx.QueryRow(`SELECT body,state FROM group_messages WHERE id=? AND group_id=? AND sender_type='user' AND deleted=0`, msgID, groupID).Scan(&body, &state)
	if err != nil {
		return DequeuedGroupMessage{}, err
	}
	if state != "queued" {
		return DequeuedGroupMessage{}, ErrConflict
	}
	meta, err := loadGroupQueueMeta(tx, msgID)
	if err != nil {
		return DequeuedGroupMessage{}, err
	}
	if err := deleteGroupQueueMetaTx(tx, msgID); err != nil {
		return DequeuedGroupMessage{}, err
	}
	imgs, err := s.reclaimGroupMessageImagesTx(tx, owner, msgID)
	if err != nil {
		return DequeuedGroupMessage{}, err
	}
	files, err := s.reclaimGroupMessageFilesTx(tx, owner, msgID)
	if err != nil {
		return DequeuedGroupMessage{}, err
	}
	if _, err := tx.Exec(`UPDATE group_messages SET deleted=1, state='cancelled', client_request_id=NULL WHERE id=?`, msgID); err != nil {
		return DequeuedGroupMessage{}, err
	}
	if err := emitGroupRunChangedTx(tx, groupID); err != nil {
		return DequeuedGroupMessage{}, err
	}
	if err := s.commitEvents(tx); err != nil {
		return DequeuedGroupMessage{}, err
	}
	return DequeuedGroupMessage{
		Text:     body,
		Mentions: meta.Mentions,
		Quote:    meta.Quote,
		Images:   imgs,
		Files:    files,
	}, nil
}

func (s *Store) DeleteQueuedGroupMessage(groupID string, msgID int64) error {
	if !ValidGroupID(groupID) {
		return sql.ErrNoRows
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var state string
	err = tx.QueryRow(`SELECT state FROM group_messages WHERE id=? AND group_id=? AND sender_type='user' AND deleted=0`, msgID, groupID).Scan(&state)
	if err != nil {
		return err
	}
	if state != "queued" {
		return ErrConflict
	}
	if err := deleteGroupQueueMetaTx(tx, msgID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE group_messages SET deleted=1, state='cancelled', client_request_id=NULL WHERE id=?`, msgID); err != nil {
		return err
	}
	if err := emitGroupRunChangedTx(tx, groupID); err != nil {
		return err
	}
	return s.commitEvents(tx)
}
