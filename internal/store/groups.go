package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"botora/internal/botid"
)

type ChatGroup struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Topic         string    `json:"topic"`
	Mode          string    `json:"mode"`
	MaxRounds     int       `json:"max_rounds"`
	AvatarImageID string    `json:"avatar_image_id,omitempty"`
	Pinned        bool      `json:"pinned"`
	Archived      bool      `json:"archived,omitempty"`
	MemberIDs     []string  `json:"member_ids"`
	Members       []Bot     `json:"members,omitempty"`
	Preview       string    `json:"preview,omitempty"`
	LastMessage   string    `json:"last_message_at,omitempty"`
	ActiveRun     *GroupRun `json:"active_run,omitempty"`
	LastRun       *GroupRun `json:"last_run,omitempty"`
}

const groupAvatarPrefix = "group_avatar_v1:"

func groupAvatarKey(groupID string) string {
	return groupAvatarPrefix + groupID
}

func ValidGroupID(id string) bool {
	if len(id) < 2 || len(id) > 12 || !strings.HasPrefix(id, "g") {
		return false
	}
	n, err := strconv.Atoi(id[1:])
	return err == nil && n > 0 && id == fmt.Sprintf("g%d", n)
}

func validGroupFields(name, topic, mode string, maxRounds int, memberIDs []string) error {
	name = strings.TrimSpace(name)
	topic = strings.TrimSpace(topic)
	if name == "" || utf8.RuneCountInString(name) > 40 || strings.ContainsAny(name, "\r\n\x00") {
		return ErrConflict
	}
	if utf8.RuneCountInString(topic) > 500 || strings.ContainsRune(topic, 0) {
		return ErrConflict
	}
	if mode != "discuss" && mode != "mention" {
		return ErrConflict
	}
	if maxRounds < 0 {
		return ErrConflict
	}
	if len(memberIDs) < 2 || len(memberIDs) > 64 {
		return ErrConflict
	}
	seen := make(map[string]bool, len(memberIDs))
	for _, id := range memberIDs {
		if !botid.Valid(id) || seen[id] {
			return ErrConflict
		}
		seen[id] = true
	}
	return nil
}

type GroupCreation struct {
	Key           string
	Name          string
	Topic         string
	Mode          string
	MaxRounds     int
	MemberIDs     []string
	AvatarImageID string
	Owner         string
}

type GroupUpdate struct {
	Name          string
	Topic         string
	Mode          string
	MaxRounds     int
	MemberIDs     []string
	AvatarImageID *string
	Owner         string
}

func setGroupAvatarTx(tx *sql.Tx, owner, groupID, nextID string) ([]string, error) {
	nextID = strings.TrimSpace(nextID)
	if nextID != "" && !ValidMediaID(nextID) {
		return nil, ErrInvalidAvatar
	}
	var prevID string
	err := tx.QueryRow(`SELECT value FROM settings WHERE key=?`, groupAvatarKey(groupID)).Scan(&prevID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}
	prevID = strings.TrimSpace(prevID)
	staleKeys, err := syncAvatarImageTx(tx, owner, "avatar:group:"+groupID, prevID, nextID)
	if err != nil {
		return nil, err
	}
	if nextID == "" {
		if _, err := tx.Exec(`DELETE FROM settings WHERE key=?`, groupAvatarKey(groupID)); err != nil {
			return nil, err
		}
	} else {
		if _, err := tx.Exec(`INSERT OR REPLACE INTO settings(key,value) VALUES(?,?)`, groupAvatarKey(groupID), nextID); err != nil {
			return nil, err
		}
	}
	return staleKeys, nil
}

func (s *Store) CreateGroup(key, name, topic, mode string, maxRounds int, memberIDs []string) (ChatGroup, error) {
	return s.CreateGroupWithOptions(GroupCreation{
		Key:       key,
		Name:      name,
		Topic:     topic,
		Mode:      mode,
		MaxRounds: maxRounds,
		MemberIDs: memberIDs,
	})
}

func (s *Store) CreateGroupWithOptions(opt GroupCreation) (ChatGroup, error) {
	name := strings.TrimSpace(opt.Name)
	topic := strings.TrimSpace(opt.Topic)
	mode := opt.Mode
	if mode == "" {
		mode = "discuss"
	}
	avatarID := strings.TrimSpace(opt.AvatarImageID)
	if avatarID != "" && !ValidMediaID(avatarID) {
		return ChatGroup{}, ErrInvalidAvatar
	}
	if err := validGroupFields(name, topic, mode, opt.MaxRounds, opt.MemberIDs); err != nil {
		return ChatGroup{}, err
	}
	membersJSONBytes, _ := json.Marshal(opt.MemberIDs)
	membersJSON := string(membersJSONBytes)

	tx, err := s.db.Begin()
	if err != nil {
		return ChatGroup{}, err
	}
	defer tx.Rollback()

	var existingID, savedName, savedTopic, savedMembers string
	err = tx.QueryRow(`SELECT group_id,name,topic,members FROM group_requests WHERE request_id=?`, opt.Key).
		Scan(&existingID, &savedName, &savedTopic, &savedMembers)
	if err == nil {
		if savedName != name || savedTopic != topic || savedMembers != membersJSON {
			return ChatGroup{}, ErrConflict
		}
		g, loadErr := s.loadGroupTx(tx, existingID)
		if loadErr != nil {
			return ChatGroup{}, loadErr
		}
		if g.AvatarImageID != avatarID {
			return ChatGroup{}, ErrConflict
		}
		return g, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return ChatGroup{}, err
	}

	for _, id := range opt.MemberIDs {
		var ok int
		if err := tx.QueryRow(`SELECT 1 FROM bots WHERE id=? AND archived=0`, id).Scan(&ok); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ChatGroup{}, ErrConflict
			}
			return ChatGroup{}, err
		}
	}

	var last int
	if err := tx.QueryRow(`SELECT COALESCE(MAX(CAST(substr(id,2) AS INTEGER)),0) FROM chat_groups`).Scan(&last); err != nil {
		return ChatGroup{}, err
	}
	groupID := fmt.Sprintf("g%d", last+1)
	ts := now()
	if _, err := tx.Exec(`INSERT INTO chat_groups(id,name,topic,mode,max_rounds,pinned,archived,created_at,updated_at) VALUES(?,?,?,?,?,0,0,?,?)`,
		groupID, name, topic, mode, opt.MaxRounds, ts, ts); err != nil {
		return ChatGroup{}, err
	}
	for i, botID := range opt.MemberIDs {
		if _, err := tx.Exec(`INSERT INTO group_members(group_id,bot_id,position,joined_at) VALUES(?,?,?,?)`, groupID, botID, i, ts); err != nil {
			return ChatGroup{}, err
		}
	}
	if avatarID != "" {
		if _, err := setGroupAvatarTx(tx, opt.Owner, groupID, avatarID); err != nil {
			return ChatGroup{}, err
		}
	}
	if _, err := tx.Exec(`INSERT INTO group_requests(group_id,request_id,name,topic,members) VALUES(?,?,?,?,?)`,
		groupID, opt.Key, name, topic, membersJSON); err != nil {
		return ChatGroup{}, err
	}
	g, err := s.loadGroupTx(tx, groupID)
	if err != nil {
		return ChatGroup{}, err
	}
	if err := s.commitEvents(tx); err != nil {
		return ChatGroup{}, err
	}
	return g, nil
}

func (s *Store) UpdateGroup(id, name, topic, mode string, maxRounds int, memberIDs []string) (ChatGroup, error) {
	return s.UpdateGroupWithOptions(id, GroupUpdate{
		Name:      name,
		Topic:     topic,
		Mode:      mode,
		MaxRounds: maxRounds,
		MemberIDs: memberIDs,
	})
}

func (s *Store) UpdateGroupWithOptions(id string, opt GroupUpdate) (ChatGroup, error) {
	if !ValidGroupID(id) {
		return ChatGroup{}, sql.ErrNoRows
	}
	name := strings.TrimSpace(opt.Name)
	topic := strings.TrimSpace(opt.Topic)
	if err := validGroupFields(name, topic, opt.Mode, opt.MaxRounds, opt.MemberIDs); err != nil {
		return ChatGroup{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return ChatGroup{}, err
	}
	defer tx.Rollback()
	var exists int
	if err := tx.QueryRow(`SELECT 1 FROM chat_groups WHERE id=? AND archived=0`, id).Scan(&exists); err != nil {
		return ChatGroup{}, err
	}
	for _, botID := range opt.MemberIDs {
		var ok int
		if err := tx.QueryRow(`SELECT 1 FROM bots WHERE id=? AND archived=0`, botID).Scan(&ok); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ChatGroup{}, ErrConflict
			}
			return ChatGroup{}, err
		}
	}
	ts := now()
	if _, err := tx.Exec(`UPDATE chat_groups SET name=?,topic=?,mode=?,max_rounds=?,updated_at=? WHERE id=?`,
		name, topic, opt.Mode, opt.MaxRounds, ts, id); err != nil {
		return ChatGroup{}, err
	}
	if _, err := tx.Exec(`DELETE FROM group_members WHERE group_id=?`, id); err != nil {
		return ChatGroup{}, err
	}
	for i, botID := range opt.MemberIDs {
		if _, err := tx.Exec(`INSERT INTO group_members(group_id,bot_id,position,joined_at) VALUES(?,?,?,?)`, id, botID, i, ts); err != nil {
			return ChatGroup{}, err
		}
	}
	var staleKeys []string
	if opt.AvatarImageID != nil {
		staleKeys, err = setGroupAvatarTx(tx, opt.Owner, id, *opt.AvatarImageID)
		if err != nil {
			return ChatGroup{}, err
		}
	}
	g, err := s.loadGroupTx(tx, id)
	if err != nil {
		return ChatGroup{}, err
	}
	if err := s.commitEvents(tx); err != nil {
		return ChatGroup{}, err
	}
	s.deleteMediaKeys(staleKeys...)
	return g, nil
}

func (s *Store) UpdateGroupUI(id string, pinned *bool) (ChatGroup, error) {
	return s.UpdateGroupUIConfig(id, "", pinned, nil)
}

func (s *Store) UpdateGroupUIConfig(id, owner string, pinned *bool, avatarImageID *string) (ChatGroup, error) {
	if !ValidGroupID(id) {
		return ChatGroup{}, sql.ErrNoRows
	}
	if pinned == nil && avatarImageID == nil {
		return s.Group(id)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return ChatGroup{}, err
	}
	defer tx.Rollback()
	var prevPinned bool
	if err := tx.QueryRow(`SELECT pinned FROM chat_groups WHERE id=? AND archived=0`, id).Scan(&prevPinned); err != nil {
		return ChatGroup{}, err
	}
	if pinned != nil && *pinned != prevPinned {
		if _, err := tx.Exec(`UPDATE chat_groups SET pinned=? WHERE id=? AND archived=0`, *pinned, id); err != nil {
			return ChatGroup{}, err
		}
		if err := syncPinnedPosition(tx, groupOrderSpec, id, *pinned); err != nil {
			return ChatGroup{}, err
		}
	}
	var staleKeys []string
	if avatarImageID != nil {
		staleKeys, err = setGroupAvatarTx(tx, owner, id, *avatarImageID)
		if err != nil {
			return ChatGroup{}, err
		}
	}
	g, err := s.loadGroupTx(tx, id)
	if err != nil {
		return ChatGroup{}, err
	}
	if err := s.commitEvents(tx); err != nil {
		return ChatGroup{}, err
	}
	s.deleteMediaKeys(staleKeys...)
	return g, nil
}

func (s *Store) ArchiveGroup(id string, archived bool) (ChatGroup, error) {
	if !ValidGroupID(id) {
		return ChatGroup{}, sql.ErrNoRows
	}
	tx, err := s.db.Begin()
	if err != nil {
		return ChatGroup{}, err
	}
	defer tx.Rollback()
	var exists int
	if err := tx.QueryRow(`SELECT 1 FROM chat_groups WHERE id=?`, id).Scan(&exists); err != nil {
		return ChatGroup{}, err
	}
	if archived {
		var busy bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM group_runs WHERE group_id=? AND state='running')`, id).Scan(&busy); err != nil {
			return ChatGroup{}, err
		}
		if busy {
			return ChatGroup{}, ErrConflict
		}
	}
	if _, err := tx.Exec(`UPDATE chat_groups SET archived=?,pinned=CASE WHEN ? THEN 0 ELSE pinned END WHERE id=?`, archived, archived, id); err != nil {
		return ChatGroup{}, err
	}
	g, err := s.loadGroupTx(tx, id)
	if err != nil {
		return ChatGroup{}, err
	}
	if err := s.commitEvents(tx); err != nil {
		return ChatGroup{}, err
	}
	return g, nil
}

func (s *Store) Groups() ([]ChatGroup, error) {
	rows, err := s.readDB().Query(`SELECT id FROM chat_groups WHERE archived=0 ORDER BY pinned DESC,length(id),id`)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	out := make([]ChatGroup, 0, len(ids))
	for _, id := range ids {
		g, err := s.Group(id)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	savedOrder, err := loadOrderList(s.readDB(), groupOrderKey)
	if err != nil {
		return nil, err
	}
	applyCustomOrder(out, savedOrder, func(g ChatGroup) string { return g.ID }, func(g ChatGroup) bool { return g.Pinned })
	return out, nil
}

func (s *Store) Group(id string) (ChatGroup, error) {
	if !ValidGroupID(id) {
		return ChatGroup{}, sql.ErrNoRows
	}
	tx, err := s.readDB().Begin()
	if err != nil {
		return ChatGroup{}, err
	}
	defer tx.Rollback()
	return s.loadGroupTx(tx, id)
}

func (s *Store) loadGroupTx(q interface {
	QueryRow(string, ...any) *sql.Row
	Query(string, ...any) (*sql.Rows, error)
}, id string) (ChatGroup, error) {
	var g ChatGroup
	err := q.QueryRow(`SELECT id,name,topic,mode,max_rounds,pinned,archived FROM chat_groups WHERE id=?`, id).
		Scan(&g.ID, &g.Name, &g.Topic, &g.Mode, &g.MaxRounds, &g.Pinned, &g.Archived)
	if err != nil {
		return ChatGroup{}, err
	}
	var avatarID string
	if err := q.QueryRow(`SELECT value FROM settings WHERE key=?`, groupAvatarKey(id)).Scan(&avatarID); err == nil && ValidMediaID(avatarID) {
		g.AvatarImageID = avatarID
	}
	mRows, err := q.Query(`SELECT b.id,b.name,b.role,b.appearance,b.model_provider_id,b.model_id,b.reasoning_effort,b.pinned,b.archived
		FROM group_members m JOIN bots b ON b.id=m.bot_id
		WHERE m.group_id=? AND b.archived=0
		ORDER BY m.position ASC, length(b.id), b.id`, id)
	if err != nil {
		return ChatGroup{}, err
	}
	g.MemberIDs = make([]string, 0)
	g.Members = make([]Bot, 0)
	for mRows.Next() {
		var b Bot
		var app string
		if err := mRows.Scan(&b.ID, &b.Name, &b.Role, &app, &b.ModelProviderID, &b.ModelID, &b.ReasoningEffort, &b.Pinned, &b.Archived); err != nil {
			mRows.Close()
			return ChatGroup{}, err
		}
		b.Appearance = parseAppearance(app)
		g.MemberIDs = append(g.MemberIDs, b.ID)
		g.Members = append(g.Members, b)
	}
	if err := mRows.Err(); err != nil {
		mRows.Close()
		return ChatGroup{}, err
	}
	mRows.Close()

	var preview, lastAt string
	err = q.QueryRow(`SELECT substr(body,1,100),created_at FROM group_messages WHERE group_id=? AND deleted=0 AND state<>'queued' AND body<>'' ORDER BY id DESC LIMIT 1`, id).
		Scan(&preview, &lastAt)
	if err == nil {
		g.Preview = preview
		g.LastMessage = lastAt
	}

	var run GroupRun
	err = q.QueryRow(`SELECT id,group_id,trigger_message_id,state,current_round,max_rounds,created_at,updated_at FROM group_runs WHERE group_id=? AND state='running' ORDER BY rowid DESC LIMIT 1`, id).
		Scan(&run.ID, &run.GroupID, &run.TriggerMessageID, &run.State, &run.CurrentRound, &run.MaxRounds, &run.CreatedAt, &run.UpdatedAt)
	if err == nil {
		_ = q.QueryRow(`SELECT COUNT(*) FROM group_messages WHERE group_run_id=? AND sender_type='bot' AND deleted=0`, run.ID).Scan(&run.BotReplyCount)
		g.ActiveRun = &run
		runCopy := run
		g.LastRun = &runCopy
	} else {
		var lastRun GroupRun
		err = q.QueryRow(`SELECT id,group_id,trigger_message_id,state,current_round,max_rounds,created_at,updated_at FROM group_runs WHERE group_id=? ORDER BY rowid DESC LIMIT 1`, id).
			Scan(&lastRun.ID, &lastRun.GroupID, &lastRun.TriggerMessageID, &lastRun.State, &lastRun.CurrentRound, &lastRun.MaxRounds, &lastRun.CreatedAt, &lastRun.UpdatedAt)
		if err == nil {
			_ = q.QueryRow(`SELECT COUNT(*) FROM group_messages WHERE group_run_id=? AND sender_type='bot' AND deleted=0`, lastRun.ID).Scan(&lastRun.BotReplyCount)
			g.LastRun = &lastRun
		}
	}
	return g, nil
}
